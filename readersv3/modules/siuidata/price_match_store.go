package siuidata

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const priceMatchSchema = `
CREATE TABLE IF NOT EXISTS siui_data_price_jobs (
 id text PRIMARY KEY, owner text NOT NULL, filename text NOT NULL,
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL DEFAULT now(),
 version bigint NOT NULL DEFAULT 1, document jsonb NOT NULL,
 original bytea NOT NULL, sheet text NOT NULL, headers jsonb NOT NULL
);
CREATE INDEX IF NOT EXISTS siui_data_price_jobs_owner ON siui_data_price_jobs(owner,created_at DESC);
CREATE TABLE IF NOT EXISTS siui_data_price_cache (
 owner text NOT NULL, cache_key text NOT NULL, proposal jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(owner,cache_key)
);
INSERT INTO siui_data_schema_version VALUES(15) ON CONFLICT DO NOTHING;
`

// Caller holds j.mu. The original workbook is written only once.
// A version guard prevents a stale browser/server from overwriting newer results.
func (m *Module) savePriceJob(j *priceMatchJob) error {
	if !j.persistent {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, e := m.database(ctx)
	if e != nil {
		return e
	}
	raw, e := json.Marshal(j)
	if e != nil {
		return e
	}
	if j.savedVersion == 0 {
		headers, _ := json.Marshal(j.headers)
		_, e = db.Exec(ctx, `INSERT INTO siui_data_price_jobs(id,owner,filename,created_at,document,original,sheet,headers) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, j.ID, j.owner, j.Filename, j.created, raw, j.original, j.sheet, headers)
		if e == nil {
			j.savedVersion = 1
		}
		return e
	}
	tag, e := db.Exec(ctx, `UPDATE siui_data_price_jobs SET document=$3,version=version+1,updated_at=now() WHERE id=$1 AND owner=$2 AND version=$4`, j.ID, j.owner, raw, j.savedVersion)
	if e == nil && tag.RowsAffected() != 1 {
		return errors.New("procesul a fost modificat de altă instanță; reîncărcați procesul salvat")
	}
	if e == nil {
		j.savedVersion++
	}
	return e
}

// A session advisory lock prevents two servers from processing the same job.
func (m *Module) lockPriceJob(ctx context.Context, id string) (func(), error) {
	db, e := m.database(ctx)
	if e != nil {
		return nil, e
	}
	// The processing lease must not consume a pool slot for the whole run.
	conn, e := pgx.ConnectConfig(ctx, db.Config().ConnConfig.Copy())
	if e != nil {
		return nil, e
	}
	closeConn := func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = conn.Close(cleanup)
	}
	var locked bool
	e = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended('price-job:' || $1,0))`, id).Scan(&locked)
	if e != nil || !locked {
		closeConn()
		return nil, errors.New("procesul este activ într-o altă instanță")
	}
	return closeConn, nil
}

func (m *Module) loadPriceJob(ctx context.Context, id, owner string) (*priceMatchJob, error) {
	db, e := m.database(ctx)
	if e != nil {
		return nil, e
	}
	j := &priceMatchJob{owner: owner, persistent: true}
	var raw, headers []byte
	e = db.QueryRow(ctx, `SELECT document,original,sheet,headers,created_at,version FROM siui_data_price_jobs WHERE id=$1 AND owner=$2`, id, owner).Scan(&raw, &j.original, &j.sheet, &headers, &j.created, &j.savedVersion)
	if e != nil {
		return nil, e
	}
	if e = json.Unmarshal(raw, j); e != nil {
		return nil, e
	}
	if e = json.Unmarshal(headers, &j.headers); e != nil {
		return nil, e
	}
	if j.State == "running" {
		unlock, err := m.lockPriceJob(ctx, id)
		if err != nil {
			return nil, err
		}
		defer unlock()
		j.State = "cancelled"
		j.Error = "Proces întrerupt. Puteți relua doar rândurile neprocesate."
		j.Revision++
		if e = m.savePriceJob(j); e != nil {
			return nil, e
		}
	}
	return j, nil
}

type priceJobSummary struct {
	ID        string    `json:"id"`
	Filename  string    `json:"filename"`
	State     string    `json:"state"`
	Created   time.Time `json:"created"`
	Processed int       `json:"processed"`
	Total     int       `json:"total"`
}

func (m *Module) listPriceJobs(ctx context.Context, owner string, offset int) ([]priceJobSummary, error) {
	db, e := m.database(ctx)
	if e != nil {
		return nil, e
	}
	rows, e := db.Query(ctx, `SELECT id,filename,document->>'state',created_at,(document->>'processed')::int,jsonb_array_length(document->'rows') FROM siui_data_price_jobs WHERE owner=$1 ORDER BY created_at DESC,id LIMIT 51 OFFSET $2`, owner, offset)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	result := []priceJobSummary{}
	for rows.Next() {
		var item priceJobSummary
		if e = rows.Scan(&item.ID, &item.Filename, &item.State, &item.Created, &item.Processed, &item.Total); e != nil {
			return nil, e
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// Keep this version in sync with changes to the matching prompt/schema.
const pricePromptVersion = "service-price-match-v1"

func priceCacheKey(j *priceMatchJob, cfg settings, name string, c priceContext, candidates []priceService) string {
	data, _ := json.Marshal([]any{pricePromptVersion, j.Snapshot, j.AsOf, cfg.AIModel, cfg.AIReasoningEffort, priceNorm(name), c.Specialty, c.Package, c.IncludeConsults, candidates})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
func (m *Module) cachedPriceProposal(ctx context.Context, j *priceMatchJob, cfg settings, name string, c priceContext, candidates []priceService) (priceProposal, int64, bool, error) {
	if !j.persistent {
		p, n, e := m.priceAI.ProposePrice(ctx, cfg, name, c.Specialty, candidates)
		return p, n, false, e
	}
	key := priceCacheKey(j, cfg, name, c, candidates)
	db, e := m.database(ctx)
	if e != nil {
		return priceProposal{}, 0, false, e
	}
	// Hold a transaction lock across the request to deduplicate concurrent jobs.
	tx, e := db.Begin(ctx)
	if e != nil {
		return priceProposal{}, 0, false, e
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,1))`, j.owner+":"+key); e != nil {
		return priceProposal{}, 0, false, e
	}
	var raw []byte
	e = tx.QueryRow(ctx, `SELECT proposal FROM siui_data_price_cache WHERE owner=$1 AND cache_key=$2`, j.owner, key).Scan(&raw)
	if e == nil {
		var p priceProposal
		e = json.Unmarshal(raw, &p)
		return p, 0, true, e
	}
	if !errors.Is(e, pgx.ErrNoRows) {
		return priceProposal{}, 0, false, e
	}
	if diagnosisAPIKey(cfg) == "" {
		return priceProposal{}, 0, false, errors.New("configurați cheia OpenAI în Setup SIUI Data pentru rândurile fără rezultat salvat")
	}
	p, tokens, e := m.priceAI.ProposePrice(ctx, cfg, name, c.Specialty, candidates)
	if e != nil {
		return p, tokens, false, e
	}
	raw, e = json.Marshal(p)
	if e != nil {
		return p, tokens, false, e
	}
	// Once a valid answer arrives, persist it even if Stop was just requested.
	saveCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, e = tx.Exec(saveCtx, `INSERT INTO siui_data_price_cache(owner,cache_key,proposal) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, j.owner, key, raw); e == nil {
		e = tx.Commit(saveCtx)
	}
	if e != nil {
		return p, tokens, false, errors.New("răspunsul AI nu a putut fi salvat în baza de date; procesarea s-a oprit")
	}
	return p, tokens, false, nil
}
