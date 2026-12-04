package siuidata

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"os"
	"sync"
	"time"
)

type diagnosisNode struct {
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	Parent      string  `json:"parent"`
	Fingerprint string  `json:"-"`
	Similarity  float64 `json:"similarity"`
}
type diagnosisJobRequest struct {
	Mode  string   `json:"mode"`
	Codes []string `json:"codes"`
	Limit int      `json:"limit"`
	Force bool     `json:"force"`
}

func (m *Module) startDiagnosisJob(w http.ResponseWriter, r *http.Request, db *pgxpool.Pool, actor string) {
	var req diagnosisJobRequest
	if e := decodeDiagnosisJSON(w, r, &req); e != nil {
		failure(w, 400, "invalid job JSON")
		return
	}
	if req.Mode != "lexical" && req.Mode != "ai" {
		failure(w, 400, "mode must be lexical or ai")
		return
	}
	if req.Limit == 0 {
		req.Limit = 50
	}
	if req.Limit < 1 || req.Limit > 2000 || len(req.Codes) > 2000 {
		failure(w, 400, "limit must be 1..2000")
		return
	}
	m.cfgMu.RLock()
	cfg := m.cfg
	m.cfgMu.RUnlock()
	if req.Mode == "ai" && diagnosisAPIKey(cfg) == "" {
		failure(w, 409, "configure the AI API key in Setup before processing")
		return
	}
	if req.Codes == nil {
		req.Codes = []string{}
	}
	// Keep this connection for the entire job: a PostgreSQL session lock prevents
	// overlapping jobs across application instances and is released on crashes.
	conn, e := db.Acquire(r.Context())
	if e != nil {
		failure(w, 503, "database busy")
		return
	}
	var locked bool
	e = conn.QueryRow(r.Context(), `SELECT pg_try_advisory_lock(1936288117,420)`).Scan(&locked)
	if e != nil || !locked {
		conn.Release()
		failure(w, 409, "a diagnosis job is already running")
		return
	}
	release := func() {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		conn.Exec(ctx, `SELECT pg_advisory_unlock(1936288117,420)`)
		conn.Release()
	}
	// Having acquired the exclusive worker lock proves older running jobs died.
	conn.Exec(r.Context(), `UPDATE siui_data_diagnosis_jobs SET status='interrupted',error='Worker stopped; start again to resume unprocessed codes',updated_at=now() WHERE status='running'`)
	var targetSignature string
	if e = conn.QueryRow(r.Context(), `SELECT md5(COALESCE(string_agg(code||':'||fingerprint,'|' ORDER BY code),'')) FROM siui_data_diagnosis_nodes WHERE kind='Cim10'`).Scan(&targetSignature); e != nil {
		release()
		failure(w, 503, "cannot read candidate signature")
		return
	}
	rows, e := conn.Query(r.Context(), `SELECT n.code,n.name,n.parent_code,n.fingerprint FROM siui_data_diagnosis_nodes n WHERE n.kind='ICD10' AND (cardinality($1::text[])=0 OR n.code=ANY($1)) AND ($2::boolean OR NOT EXISTS(SELECT 1 FROM siui_data_diagnosis_assessments a WHERE a.icd10=n.code AND a.fingerprint=n.fingerprint AND a.mode=$3 AND a.status<>'failed' AND a.target_signature=$5 AND a.model=$6)) ORDER BY n.code LIMIT $4`, req.Codes, req.Force, req.Mode, req.Limit, targetSignature, cfg.AIModel)
	if e != nil {
		release()
		failure(w, 503, "cannot select diagnoses")
		return
	}
	nodes := []diagnosisNode{}
	for rows.Next() {
		var n diagnosisNode
		e = rows.Scan(&n.Code, &n.Name, &n.Parent, &n.Fingerprint)
		if e != nil {
			break
		}
		nodes = append(nodes, n)
	}
	rows.Close()
	if e != nil || rows.Err() != nil {
		release()
		failure(w, 503, "cannot select diagnoses")
		return
	}
	if len(nodes) == 0 {
		release()
		output(w, 200, map[string]any{"status": "unchanged", "total": 0})
		return
	}
	m.workMu.Lock()
	if m.closing {
		m.workMu.Unlock()
		release()
		failure(w, 503, "server stopping")
		return
	}
	m.running++
	m.workWG.Add(1)
	m.workMu.Unlock()
	id := uuid.NewString()
	_, e = conn.Exec(r.Context(), `INSERT INTO siui_data_diagnosis_jobs(id,mode,status,actor,total) VALUES($1,$2,'running',$3,$4)`, id, req.Mode, actor, len(nodes))
	if e != nil {
		m.finishWork()
		release()
		failure(w, 503, "cannot create job")
		return
	}
	go func() {
		defer m.finishWork()
		defer release()
		m.runDiagnosisJob(db, cfg, id, req.Mode, actor, targetSignature, nodes)
	}()
	output(w, 202, map[string]any{"id": id, "total": len(nodes), "status": "running"})
}
func diagnosisAPIKey(cfg settings) string {
	if cfg.AIAPIKey != "" {
		return cfg.AIAPIKey
	}
	return os.Getenv("WISEMED_SIUI_AI_API_KEY")
}
func diagnosisCandidates(ctx context.Context, db *pgxpool.Pool, n diagnosisNode, limit int) ([]diagnosisNode, error) {
	rows, e := db.Query(ctx, `SELECT c.code,c.name,COALESCE(p.name,''),c.fingerprint,similarity(c.normalized,siui_data_drug_fold($1))::float8 FROM (SELECT * FROM siui_data_diagnosis_nodes WHERE kind='Cim10' ORDER BY normalized <-> siui_data_drug_fold($1) LIMIT $2) c LEFT JOIN siui_data_diagnosis_nodes p ON p.kind='Cim10' AND p.code=c.parent_code ORDER BY c.normalized <-> siui_data_drug_fold($1),c.code`, n.Name, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	result := []diagnosisNode{}
	for rows.Next() {
		var c diagnosisNode
		if e = rows.Scan(&c.Code, &c.Name, &c.Parent, &c.Fingerprint, &c.Similarity); e != nil {
			return nil, e
		}
		result = append(result, c)
	}
	return result, rows.Err()
}
func (m *Module) runDiagnosisJob(db *pgxpool.Pool, cfg settings, id, mode, actor, targetSignature string, nodes []diagnosisNode) {
	ctx, cancel := context.WithTimeout(m.workCtx, 24*time.Hour)
	defer cancel()
	final := "completed"
	jobError := ""
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if ctx.Err() != nil {
			final = "interrupted"
			jobError = "Worker interrupted; start again to resume"
		}
		db.Exec(c, `UPDATE siui_data_diagnosis_jobs SET status=$2,error=$3,updated_at=now() WHERE id=$1`, id, final, jobError)
	}()
	workers := 1
	if mode == "ai" {
		workers = max(1, min(cfg.AIWorkers, 8))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	next := 0
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				if final != "completed" || next >= len(nodes) || ctx.Err() != nil {
					mu.Unlock()
					return
				}
				n := nodes[next]
				next++
				mu.Unlock()
				state, message := m.processDiagnosisNode(ctx, db, cfg, id, mode, actor, targetSignature, n)
				if state != "" {
					mu.Lock()
					if final == "completed" || state == "failed" {
						final = state
						jobError = message
					}
					mu.Unlock()
					return
				}
			}
		}()
	}
	wg.Wait()
}
func (m *Module) processDiagnosisNode(ctx context.Context, db *pgxpool.Pool, cfg settings, id, mode, actor, targetSignature string, n diagnosisNode) (string, string) {

	var stop bool
	if e := db.QueryRow(ctx, `SELECT cancel_requested FROM siui_data_diagnosis_jobs WHERE id=$1`, id).Scan(&stop); e != nil {
		return "failed", "Cannot read processing state"
	}
	if stop {
		return "cancelled", ""
	}
	itemCtx, itemCancel := context.WithTimeout(ctx, 150*time.Second)
	candidates, e := diagnosisCandidates(itemCtx, db, n, 80)
	links := []diagnosisLink{}
	note := "No sufficiently similar label found. Not proof of absence of a correspondence."
	inputTokens, outputTokens := int64(0), int64(0)
	if e == nil && mode == "lexical" {
		for _, c := range candidates {
			if len(links) >= 5 {
				break
			}
			if c.Similarity < 0.45 {
				continue
			}
			score := min(.65, c.Similarity*.65)
			relation := "related"
			reason := fmt.Sprintf("Similaritate lexicală %.3f; nu reprezintă echivalență clinică. Necesită verificare umană.", c.Similarity)
			if normalizeText(n.Name) == normalizeText(c.Name) {
				score = .95
				relation = "equivalent"
				reason = "Denumiri identice după normalizarea diacriticelor și majusculelor; de confirmat domeniul și convențiile de codificare."
			}
			links = append(links, diagnosisLink{ICD10: n.Code, CIM10: c.Code, Confidence: score, Relation: relation, Rationale: reason, Source: "lexical", ICDFingerprint: n.Fingerprint, CIMFingerprint: c.Fingerprint})
		}
		if len(links) > 0 {
			note = "Lexical candidates only; coverage is not clinically validated."
		}
	} else if e == nil {
		if m.diagnosisAI != nil {
			links, note, inputTokens, outputTokens, e = m.diagnosisAI.Propose(itemCtx, cfg, n, candidates)
		} else {
			links, note, inputTokens, outputTokens, e = proposeDiagnosisAI(itemCtx, cfg, n, candidates)
		}
	}
	proposed := 0
	for _, l := range links {
		if e != nil {
			break
		}
		var changed bool
		changed, e = saveDiagnosisLink(itemCtx, db, l, actor, false)
		if changed {
			proposed++
		}
	}
	state := "proposed"
	if len(links) == 0 {
		state = "unmapped"
	}
	fail := 0
	if e != nil {
		state = "failed"
		note = "Processing failed: " + e.Error()
		fail = 1
	}
	// Use a fresh bounded context to persist a timeout/failure without losing it.
	itemCancel()
	saveCtx, saveCancel := context.WithTimeout(ctx, 10*time.Second)
	_, saveErr := db.Exec(saveCtx, `INSERT INTO siui_data_diagnosis_assessments(icd10,fingerprint,mode,status,note,job_id,target_signature,model) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(icd10,mode) DO UPDATE SET target_signature=excluded.target_signature,model=excluded.model, fingerprint=excluded.fingerprint,mode=excluded.mode,status=excluded.status,note=excluded.note,job_id=excluded.job_id,updated_at=now()`, n.Code, n.Fingerprint, mode, state, note, id, targetSignature, cfg.AIModel)
	if saveErr == nil {
		_, saveErr = db.Exec(saveCtx, `UPDATE siui_data_diagnosis_jobs SET processed=processed+1,proposed=proposed+$2,failed=failed+$3,input_tokens=input_tokens+$4,output_tokens=output_tokens+$5,updated_at=now() WHERE id=$1`, id, proposed, fail, inputTokens, outputTokens)
	}
	saveCancel()
	if saveErr != nil {
		return "failed", "Cannot persist progress"
	}
	if mode == "ai" && e != nil && !errors.Is(e, errDiagnosisAIOutput) {
		return "failed", "AI processing stopped at first error; check key/model/quota, then resume"
	}
	return "", ""
}
