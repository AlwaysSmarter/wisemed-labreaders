package siuidata

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wisemed-labreaders/readersv3/core/module"
)

var regexpLawProgramNumber = regexp.MustCompile(`^P[0-9]+(?:\.[0-9]+)*$`)

const lawRoute = "legislation/hg-720-2008"

// One current snapshot owns every legislative relation, rule and source page.
// A transaction replaces this snapshot in full; CNAS and protocols are untouched.
const legislationSchema = `CREATE TABLE IF NOT EXISTS siui_data_legislation (
 law text PRIMARY KEY, consolidated_date date NOT NULL, sha256 text NOT NULL,
 document jsonb NOT NULL, pdf bytea NOT NULL, imported_by text NOT NULL,
 imported_at timestamptz NOT NULL DEFAULT now()
); INSERT INTO siui_data_schema_version VALUES(14) ON CONFLICT DO NOTHING;`

//go:embed legislation.html
var legislationPage string

func (m *Module) registerLegislation() {
	m.rt.Handle("/siui-data-legislation", m.guard.RequireSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			failure(w, 405, "GET required")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprint(w, legislationPage)
	})))
	m.rt.AddMenu(module.MenuEntry{ID: "siui-data-legislation", Group: "core", Label: "Legislație medicamente", Path: "/siui-data-legislation", Order: 7})
}
func readLawPDF(ctx context.Context, pdf []byte) (*lawDocument, error) {
	if len(pdf) < 5 || string(pdf[:5]) != "%PDF-" {
		return nil, errors.New("application/pdf required")
	}
	dir, err := os.MkdirTemp("", "siui-law-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "source.pdf")
	if err = os.WriteFile(path, pdf, 0600); err != nil {
		return nil, err
	}
	var text strings.Builder
	cmd := exec.CommandContext(ctx, "pdftotext", "-layout", "-enc", "UTF-8", path, "-")
	cmd.Stdout = &limitedProtocolWriter{&text, 16 << 20}
	if err = cmd.Run(); err != nil {
		return nil, fmt.Errorf("PDF extraction failed (Poppler pdftotext required): %w", err)
	}
	d, err := parseLaw(text.String())
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(pdf)
	d.Source.SHA256 = hex.EncodeToString(hash[:])
	return d, nil
}
func replaceLaw(ctx context.Context, db *pgxpool.Pool, d *lawDocument, pdf []byte, actor string) error {
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	// Serialize imports even before the first snapshot exists. Never expose the
	// interval between deletion and insertion, and reject a stale replacement.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7202008)`); err != nil {
		return err
	}
	var old string
	err = tx.QueryRow(ctx, `SELECT consolidated_date::text FROM siui_data_legislation WHERE law=$1`, d.Source.Law).Scan(&old)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if old > d.Source.ConsolidatedDate {
		return fmt.Errorf("older consolidation %s cannot replace %s", d.Source.ConsolidatedDate, old)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM siui_data_legislation WHERE law=$1`, d.Source.Law); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO siui_data_legislation(law,consolidated_date,sha256,document,pdf,imported_by) VALUES($1,$2,$3,$4,$5,$6)`, d.Source.Law, d.Source.ConsolidatedDate, d.Source.SHA256, data, pdf, actor); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (m *Module) legislationHTTP(w http.ResponseWriter, r *http.Request, route string) {
	action := strings.TrimPrefix(route, lawRoute)
	w.Header().Set("Cache-Control", "no-store")
	if action == "/import" {
		m.lawImportHTTP(w, r)
		return
	}
	switch action {
	case "", "/source", "/document", "/pdf", "/medicines", "/programs", "/disease-groups", "/sublists", "/rules":
	default:
		failure(w, 404, "unknown legislation endpoint")
		return
	}
	if r.Method != "GET" {
		failure(w, 405, "GET required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	db, err := m.database(ctx)
	if err != nil {
		failure(w, 503, "database unavailable")
		return
	}
	var data []byte
	field := "document"
	if action == "/pdf" {
		field = "pdf"
	}
	err = db.QueryRow(ctx, `SELECT `+field+` FROM siui_data_legislation WHERE law='HG 720/2008'`).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		failure(w, 404, "HG 720/2008 has not been imported")
		return
	}
	if err != nil {
		failure(w, 500, "cannot read legislation")
		return
	}
	if action == "/pdf" {
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `inline; filename="hg-720-2008.pdf"`)
		w.Write(data)
		return
	}
	var d lawDocument
	if json.Unmarshal(data, &d) != nil {
		failure(w, 500, "invalid legislative snapshot")
		return
	}
	if action == "/document" {
		output(w, 200, d)
		return
	}
	if action == "" || action == "/source" {
		_, admin := m.identity(r)
		output(w, 200, map[string]any{"source": d.Source, "positions": len(d.Medicines), "groups": len(d.Groups), "warnings": d.Warnings, "canImport": admin})
		return
	}
	rows, err := lawQuery(&d, action, r)
	if err != nil {
		failure(w, 400, err.Error())
		return
	}
	total := len(rows)
	start := protocolPageInt(r.URL.Query().Get("start"), 0)
	limit := protocolPageInt(r.URL.Query().Get("limit"), 50)
	if start < 0 || limit < 1 || limit > 2000 {
		failure(w, 400, "start >= 0 and limit between 1 and 2000 required")
		return
	}
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	listOutput(w, 200, rows[start:end], int64(total), map[string]any{"source": d.Source, "start": start, "limit": limit})
}
func lawQuery(d *lawDocument, action string, r *http.Request) ([]any, error) {
	q := r.URL.Query()
	allowed := map[string]bool{"q": true, "code": true, "sublist": true, "section": true, "diseaseCode": true, "programCode": true, "atc": true, "dci": true, "status": true, "selectable": true, "limit": true, "start": true}
	if action != "/medicines" {
		for _, k := range []string{"sublist", "diseaseCode", "programCode", "atc", "dci", "status"} {
			delete(allowed, k)
		}
	}
	if action != "/programs" {
		delete(allowed, "selectable")
	}
	if action == "/rules" {
		delete(allowed, "code")
		delete(allowed, "section")
	}
	for k := range q {
		if !allowed[k] {
			return nil, fmt.Errorf("unknown legislation filter: %s", k)
		}
	}
	if s := q.Get("selectable"); s != "" && s != "true" && s != "false" {
		return nil, errors.New("selectable must be true or false")
	}
	rows := []any{}
	term := strings.ToLower(q.Get("q"))
	if action == "/medicines" {
		for _, v := range d.Medicines {
			status := q.Get("status")
			if status == "" {
				status = "active"
			}
			if status != "all" && status != "active" && status != "repealed" {
				return nil, errors.New("invalid status")
			}
			if status != "all" && status != v.Status {
				continue
			}
			if q.Get("sublist") != "" && q.Get("sublist") != v.Sublist || q.Get("section") != "" && q.Get("section") != v.Section || q.Get("diseaseCode") != "" && !lawHas(v.DiseasePath, q.Get("diseaseCode")) || q.Get("dci") != "" && q.Get("dci") != v.DCI || q.Get("code") != "" && q.Get("code") != v.ID {
				continue
			}
			if q.Get("atc") != "" && (v.ATC == nil || *v.ATC != q.Get("atc")) {
				continue
			}
			if code := q.Get("programCode"); code != "" && !lawHas(v.ProgramPath, code) {
				continue
			}
			if term != "" && !strings.Contains(strings.ToLower(v.DCI+" "+v.Raw+" "+v.ID), term) {
				continue
			}
			rows = append(rows, v)
		}
		return rows, nil
	}
	if action == "/rules" {
		for _, v := range d.General {
			if term == "" || strings.Contains(strings.ToLower(v.Text), term) {
				rows = append(rows, v)
			}
		}
		return rows, nil
	}
	for _, g := range d.Groups {
		if action == "/programs" && g.Kind != "program" || action == "/disease-groups" && g.Kind != "disease" || action == "/sublists" && (g.Kind != "section" && g.Kind != "sublist") {
			continue
		}
		if q.Get("code") != "" && q.Get("code") != g.Code || q.Get("section") != "" && q.Get("section") != g.Section {
			continue
		}
		if term != "" && !strings.Contains(strings.ToLower(g.Code+" "+g.Name), term) {
			continue
		}
		count := 0
		medicineIDs := []string{}
		var compensation *lawCompensation
		for _, v := range d.Medicines {
			if v.Status == "active" && (lawHas(v.ProgramPath, g.Code) || lawHas(v.DiseasePath, g.Code) || v.Section == g.Code || v.Sublist == g.Code) {
				count++
				medicineIDs = append(medicineIDs, v.ID)
				if g.Code != "C" && g.Code != "E" {
					c := v.Compensation
					compensation = &c
				}
			}
		}
		// The number following P is the legal programme number. Lettered P1
		// subdivisions are displayed but have no invented numeric prescription code.
		number := ""
		if regexpLawProgramNumber.MatchString(g.Code) {
			number = strings.TrimPrefix(g.Code, "P")
		}
		if q.Get("selectable") == "true" && (number == "" || count == 0) {
			continue
		}
		conditions := append([]lawRule{}, g.Conditions...)
		if g.Kind == "program" || g.Kind == "disease" {
			for _, parent := range d.Groups {
				if parent.Code == g.Section {
					conditions = append(conditions, parent.Conditions...)
				}
			}
		}
		rows = append(rows, map[string]any{"code": g.Code, "name": g.Name, "kind": g.Kind, "parent": g.Parent, "section": g.Section, "page": g.Page, "conditions": conditions, "compensation": compensation, "activeMedicineCount": count, "medicineIds": medicineIDs, "prescriptionNumber": number})
	}
	return rows, nil
}
func lawHas(items []string, s string) bool {
	for _, v := range items {
		if v == s {
			return true
		}
	}
	return false
}
func (m *Module) lawImportHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		failure(w, 405, "POST required")
		return
	}
	actor, admin := m.identity(r)
	if !admin {
		failure(w, 403, "administrator required")
		return
	}
	if !m.requestHTTPS(r) {
		failure(w, 400, "legislation import requires HTTPS")
		return
	}
	if strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/pdf" {
		failure(w, 415, "application/pdf required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { r.Body.Close() })
	defer stop()
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	pdf, err := io.ReadAll(r.Body)
	if err != nil {
		failure(w, 400, "cannot read PDF (maximum 32 MiB)")
		return
	}
	d, err := readLawPDF(ctx, pdf)
	if err != nil {
		failure(w, 422, err.Error())
		return
	}
	d.Source.Filename = filepath.Base(r.Header.Get("X-Law-Filename"))
	if d.Source.Filename == "." {
		d.Source.Filename = "hg-720-2008.pdf"
	}
	if r.URL.Query().Get("dryRun") == "true" {
		output(w, 200, d)
		return
	}
	db, err := m.database(ctx)
	if err != nil {
		failure(w, 503, "database unavailable")
		return
	}
	if err = replaceLaw(ctx, db, d, pdf, actor); err != nil {
		failure(w, 409, err.Error())
		return
	}
	output(w, 200, map[string]any{"source": d.Source, "positions": len(d.Medicines), "groups": len(d.Groups), "warnings": d.Warnings, "replaced": true})
}
