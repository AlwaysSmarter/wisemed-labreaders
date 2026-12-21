package siuidata

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestLawProvidedConsolidation(t *testing.T) {
	path := os.Getenv("HG720_TEST_TEXT")
	if path == "" {
		path = "testdata/hg720-2026.txt"
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	d, err := parseLaw(string(b))
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, r := range d.Medicines {
		counts[r.Section]++
	}
	t.Logf("groups=%d positions=%d counts=%v warnings=%v", len(d.Groups), len(d.Medicines), counts, d.Warnings)
	for _, r := range d.Medicines {
		if r.ID == "C1/G3/1" && (r.ATC == nil || *r.ATC != "B01AC04" || !strings.Contains(r.DCI, "cel mult 9 luni") || *r.Compensation.Percent != 100) {
			t.Fatalf("G3: %+v", r)
		}
		if r.ID == "C1/G7/1" {
			b, _ := json.Marshal(r.Conditions)
			if !strings.Contains(string(b), "medicină internă") || !strings.Contains(string(b), "poziţiile 1 şi 2") {
				t.Fatalf("G7 exception lost: %s", b)
			}
		}
		if r.Section == "C2" && r.Compensation.Percent != nil {
			t.Fatal("invented C2 reference rate")
		}
		if r.DCICode != nil {
			t.Fatal("invented CNAS DCI code")
		}
	}
	if out := os.Getenv("HG720_TEST_JSON"); out != "" {
		b, _ := json.MarshalIndent(d, "", "  ")
		if err := os.WriteFile(out, b, 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func lawFixture(t *testing.T) (*lawDocument, string) {
	t.Helper()
	b, err := os.ReadFile("testdata/hg720-2026.txt")
	if err != nil {
		t.Fatal(err)
	}
	d, err := parseLaw(string(b))
	if err != nil {
		t.Fatal(err)
	}
	return d, string(b)
}
func TestLawCoverageAndQueries(t *testing.T) {
	d, _ := lawFixture(t)
	if len(d.Medicines) != 1643 || len(d.Groups) != 100 || len(d.Pages) != 59 {
		t.Fatalf("incomplete source coverage: %d / %d / %d", len(d.Medicines), len(d.Groups), len(d.Pages))
	}
	active, repealed, missing := 0, 0, 0
	byID := map[string]lawMedicine{}
	for _, r := range d.Medicines {
		byID[r.ID] = r
		if r.Status == "active" {
			active++
		} else {
			repealed++
		}
		if r.ATCStatus == "not_specified_in_source" {
			missing++
		}
	}
	if active != 1643 || repealed != 0 || d.ExcludedRepealed != 33 || missing != 9 {
		t.Fatalf("bad states: %d/%d/%d", active, repealed, missing)
	}
	for _, id := range []string{"A//156", "A//160", "C1/G11/15", "C2/P3/168", "C2/P3/177", "C1/G18/1", "C2/P1.A/1"} {
		if byID[id].Status != "active" {
			t.Errorf("lost row %s", id)
		}
	}
	if _, exists := byID["C1/G7/16"]; exists {
		t.Fatal("repealed G7 row exposed")
	}
	for _, id := range []string{"C1/G1/1", "C1/G2/1"} {
		b, _ := json.Marshal(byID[id].Conditions)
		if !strings.Contains(string(b), "cardiologie") {
			t.Errorf("lost shared G1/G2 rule: %s", id)
		}
	}
	if byID["C2/P1.B/29"].DCI != "Combinaţii (rifampicinum + pyrazinamidum + izoniazidum + ethambutolum)" {
		t.Fatalf("wrapped cell: %s", byID["C2/P1.B/29"].DCI)
	}
	for _, q := range []struct {
		path string
		want int
	}{
		{"/medicines?diseaseCode=G31", 76}, {"/medicines?diseaseCode=G3", 2}, {"/medicines?diseaseCode=G7", 20}, {"/medicines?diseaseCode=G7&status=all", 20},
		{"/medicines?programCode=P6.5.2", 1}, {"/medicines?programCode=P6.5", 6}, {"/programs?code=P6.11&selectable=true", 0},
		{"/programs?code=P1.A&selectable=true", 0}, {"/programs?code=P1", 1}, {"/medicines?atc=B01AC04&diseaseCode=G3", 1},
	} {
		req := httptest.NewRequest("GET", q.path, nil)
		rows, err := lawQuery(d, req.URL.Path, req)
		if err != nil || len(rows) != q.want {
			t.Errorf("%s: %d wanted %d: %v", q.path, len(rows), q.want, err)
		}
	}
}
func TestLawRejectsIncompleteOrAmbiguousSource(t *testing.T) {
	_, src := lawFixture(t)
	for name, bad := range map[string]string{
		"missing page":        strings.Replace(src, "17/59", "", 1),
		"missing section":     strings.ReplaceAll(src, "SECŢIUNEA C2", "SECŢIUNEA Z2"),
		"ambiguous duplicate": strings.Replace(src, "100. Meloxicamum", "100. DifferentDrug", 1),
		"missing rate":        strings.Replace(src, "compensare 90% din preţul de referinţă", "compensare nespecificată", 1),
		"bad position syntax": strings.Replace(src, "1.   Clopidogrelum", "1)   Clopidogrelum", 1),
		"conflicting rate":    strings.Replace(src, "compensare 90% din preţul de referinţă", "compensare 85% din preţul de referinţă", 1),
		"empty":               "", "incomplete": src[:len(src)/2],
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseLaw(bad); err == nil {
				t.Fatal("unsafe source accepted")
			}
		})
	}
}
func TestLawAtomicReplacementIntegration(t *testing.T) {
	m, server := newTestModule(t, testPostgresSettings(t))
	defer server.Close()
	ctx := context.Background()
	db, err := m.database(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Existing CNAS catalogues must survive every law replacement/rollback.
	_, err = db.Exec(ctx, `INSERT INTO siui_data_imports(id,catalogue_type,status,as_of) VALUES('72020080-0000-0000-0000-000000000001','CLIN','ready','2026-12-21'); INSERT INTO siui_data_active(catalogue_type,import_id) VALUES('CLIN','72020080-0000-0000-0000-000000000001')`)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := lawFixture(t)
	d.Source.SHA256 = "test-source"
	if err = replaceLaw(ctx, db, d, []byte("first PDF"), "test"); err != nil {
		t.Fatal(err)
	}
	// A failed INSERT after DELETE must roll back, keeping the previous snapshot.
	_, err = db.Exec(ctx, `ALTER TABLE siui_data_legislation ADD CONSTRAINT test_reject CHECK (sha256 <> 'reject')`)
	if err != nil {
		t.Fatal(err)
	}
	d.Source.SHA256 = "reject"
	if replaceLaw(ctx, db, d, []byte("bad"), "test") == nil {
		t.Fatal("expected constraint failure")
	}
	var hash string
	db.QueryRow(ctx, `SELECT sha256 FROM siui_data_legislation`).Scan(&hash)
	if hash != "test-source" {
		t.Fatal("failed replacement erased old snapshot")
	}
	d.Source.SHA256 = "second"
	d.Medicines = d.Medicines[:1]
	if err = replaceLaw(ctx, db, d, []byte("second PDF"), "test"); err != nil {
		t.Fatal(err)
	}
	var count int
	db.QueryRow(ctx, `SELECT jsonb_array_length(document->'medicines') FROM siui_data_legislation`).Scan(&count)
	if count != 1 {
		t.Fatal("stale relations survived replacement")
	}
	var activeID string
	if err = db.QueryRow(ctx, `SELECT import_id::text FROM siui_data_active WHERE catalogue_type='CLIN'`).Scan(&activeID); err != nil || activeID != "72020080-0000-0000-0000-000000000001" {
		t.Fatal("CNAS current snapshot changed", err)
	}
	d.Source.ConsolidatedDate = "2025-01-01"
	if replaceLaw(ctx, db, d, nil, "test") == nil {
		t.Fatal("older consolidation accepted")
	}
	req := httptest.NewRequest("GET", prefix+lawRoute+"/medicines", nil)
	w := httptest.NewRecorder()
	m.legislationHTTP(w, req, lawRoute+"/medicines")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Omeprazolum") {
		t.Fatalf("API: %d %s", w.Code, w.Body.String())
	}
	req = httptest.NewRequest("POST", prefix+lawRoute+"/import", strings.NewReader("bad PDF"))
	req = req.WithContext(context.WithValue(req.Context(), identityKey{}, &claims{Admin: false}))
	w = httptest.NewRecorder()
	m.legislationHTTP(w, req, lawRoute+"/import")
	if w.Code != 403 {
		t.Fatalf("non-admin import: %d", w.Code)
	}
}
