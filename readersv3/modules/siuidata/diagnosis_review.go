package siuidata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type diagnosisLink struct {
	ICD10          string  `json:"icd10"`
	CIM10          string  `json:"cim10"`
	Confidence     float64 `json:"confidence"`
	Relation       string  `json:"relation"`
	Status         string  `json:"status"`
	Rationale      string  `json:"rationale"`
	Revision       int64   `json:"revision"`
	Source         string  `json:"source"`
	Model          string  `json:"model"`
	ICDFingerprint string  `json:"icdFingerprint"`
	CIMFingerprint string  `json:"cimFingerprint"`
}

var errDiagnosisConflict = errors.New("mapping changed; reload before reviewing")

func decodeDiagnosisJSON(w http.ResponseWriter, r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return e
	}
	if d.Decode(new(any)) != io.EOF {
		return fmt.Errorf("one JSON object required")
	}
	return nil
}
func (m *Module) diagnosisAdminHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !m.internalBrowser(r) {
		failure(w, 403, "local administrator browser session required")
		return
	}
	if r.Method != "GET" {
		u, e := url.Parse(r.Header.Get("Origin"))
		if !m.requestHTTPS(r) || r.Header.Get("X-SIUI-Internal") != "1" || (r.Header.Get("Origin") != "" && (e != nil || u.Host != r.Host || u.Scheme != "https")) {
			failure(w, 403, "HTTPS same-origin internal request required")
			return
		}
	}
	if r.URL.Path == "/siui-data-diagnoses" && r.Method == "GET" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, diagnosisPage)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	db, e := m.database(ctx)
	if e != nil {
		failure(w, 503, "database unavailable")
		return
	}
	actor, _, _ := m.guard.SessionIdentity(r)
	switch r.URL.Path {
	case "/siui-data-diagnoses/import":
		diagnosisImportHTTP(ctx, w, r, db, actor)
	case "/siui-data-diagnoses/review":
		if r.Method != "PUT" && r.Method != "DELETE" {
			failure(w, 405, "PUT or DELETE required")
			return
		}
		var link diagnosisLink
		if e = decodeDiagnosisJSON(w, r, &link); e != nil {
			failure(w, 400, "invalid mapping JSON")
			return
		}
		if r.Method == "DELETE" {
			link.Status = "rejected"
		}
		if link.Status != "confirmed" && link.Status != "rejected" {
			failure(w, 400, "human review requires confirmed or rejected status")
			return
		}
		link.Source = "manual"
		link.Model = ""
		link.ICDFingerprint = ""
		link.CIMFingerprint = ""
		changed, e := saveDiagnosisLink(ctx, db, link, actor, true)
		if errors.Is(e, errDiagnosisConflict) {
			failure(w, 409, e.Error())
			return
		}
		if e != nil {
			failure(w, 400, e.Error())
			return
		}
		output(w, 200, map[string]any{"changed": changed})
	case "/siui-data-diagnoses/audit":
		if r.Method != "GET" {
			failure(w, 405, "GET required")
			return
		}
		diagnosisJSONRows(ctx, w, db, `SELECT to_jsonb(a) FROM siui_data_diagnosis_audit a WHERE icd10=$1 AND ($2='' OR cim10=$2) ORDER BY id DESC LIMIT 200`, []any{r.URL.Query().Get("icd10"), r.URL.Query().Get("cim10")}, 0, nil)
	case "/siui-data-diagnoses/jobs":
		if r.Method == "GET" {
			diagnosisJSONRows(ctx, w, db, `SELECT to_jsonb(j) FROM siui_data_diagnosis_jobs j ORDER BY created_at DESC LIMIT 20`, nil, 0, nil)
			return
		}
		if r.Method == "DELETE" {
			_, e = db.Exec(ctx, `UPDATE siui_data_diagnosis_jobs SET cancel_requested=true WHERE id::text=$1 AND status='running'`, r.URL.Query().Get("id"))
			if e != nil {
				failure(w, 400, "invalid job")
				return
			}
			output(w, 200, map[string]any{})
			return
		}
		if r.Method != "POST" {
			failure(w, 405, "GET, POST or DELETE required")
			return
		}
		m.startDiagnosisJob(w, r, db, actor)
	default:
		failure(w, 404, "route not found")
	}
}
func saveDiagnosisLink(ctx context.Context, db *pgxpool.Pool, l diagnosisLink, actor string, human bool) (bool, error) {
	if l.ICD10 == "" || l.CIM10 == "" || len(l.ICD10) > 128 || len(l.CIM10) > 128 || !validDiagnosisRelation(l.Relation) || l.Confidence < 0 || l.Confidence > 1 || strings.TrimSpace(l.Rationale) == "" || strings.ContainsRune(l.Rationale, 0) || len(l.Rationale) > 4000 {
		return false, fmt.Errorf("valid codes, relation, confidence 0..1 and rationale required")
	}
	tx, e := db.Begin(ctx)
	if e != nil {
		return false, e
	}
	defer tx.Rollback(context.Background())
	// Share the publication lock so source labels cannot change mid-review.
	if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(1936288117,100)`); e != nil {
		return false, e
	}
	var ih, ch string
	if e = tx.QueryRow(ctx, `SELECT fingerprint FROM siui_data_diagnosis_nodes WHERE kind='ICD10' AND code=$1`, l.ICD10).Scan(&ih); e != nil && !(e == pgx.ErrNoRows && human && l.Status == "rejected" && l.Revision > 0) {
		return false, fmt.Errorf("ICD10 code is not current")
	}
	if e = tx.QueryRow(ctx, `SELECT fingerprint FROM siui_data_diagnosis_nodes WHERE kind='Cim10' AND code=$1`, l.CIM10).Scan(&ch); e != nil && !(e == pgx.ErrNoRows && human && l.Status == "rejected" && l.Revision > 0) {
		return false, fmt.Errorf("CIM10 code is not current")
	}
	if !human && (ih != l.ICDFingerprint || ch != l.CIMFingerprint) {
		return false, fmt.Errorf("catalogue changed during processing")
	}
	// Pair-scoped serialization also handles two first-time insertions.
	if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,731))`, l.ICD10+"/"+l.CIM10); e != nil {
		return false, e
	}
	var old []byte
	var rev int64
	var status, source string
	e = tx.QueryRow(ctx, `SELECT to_jsonb(l),revision,status,source FROM siui_data_diagnosis_links l WHERE icd10=$1 AND cim10=$2 FOR UPDATE`, l.ICD10, l.CIM10).Scan(&old, &rev, &status, &source)
	if e != nil && e != pgx.ErrNoRows {
		return false, e
	}
	if human && rev != l.Revision {
		return false, errDiagnosisConflict
	}
	if !human && (status == "confirmed" || status == "rejected" || (source == "ai" && l.Source == "lexical")) {
		return false, nil
	}
	if !human {
		l.Status = "suggested"
	}
	var after []byte
	e = tx.QueryRow(ctx, `INSERT INTO siui_data_diagnosis_links(icd10,cim10,confidence,relation,status,source,rationale,model,prompt_version,icd_fingerprint,cim_fingerprint,revision,actor)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,'diagnosis-v1',$9,$10,$11,$12)
 ON CONFLICT(icd10,cim10) DO UPDATE SET confidence=excluded.confidence,relation=excluded.relation,status=excluded.status,source=excluded.source,rationale=excluded.rationale,model=excluded.model,prompt_version=excluded.prompt_version,icd_fingerprint=excluded.icd_fingerprint,cim_fingerprint=excluded.cim_fingerprint,revision=excluded.revision,actor=excluded.actor,updated_at=now()
 RETURNING to_jsonb(siui_data_diagnosis_links)`, l.ICD10, l.CIM10, l.Confidence, l.Relation, l.Status, l.Source, l.Rationale, l.Model, ih, ch, rev+1, actor).Scan(&after)
	if e != nil {
		return false, e
	}
	if _, e = tx.Exec(ctx, `INSERT INTO siui_data_diagnosis_audit(icd10,cim10,actor,before_value,after_value) VALUES($1,$2,$3,$4,$5)`, l.ICD10, l.CIM10, actor, json.RawMessage(old), json.RawMessage(after)); e != nil {
		return false, e
	}
	return true, tx.Commit(ctx)
}
