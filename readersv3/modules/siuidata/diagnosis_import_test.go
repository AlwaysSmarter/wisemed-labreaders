package siuidata

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestParseDiagnosisImport(t *testing.T) {
	const fixture = `{"locale":"ro","revision":"10","diagnoses":{"A00":{"code":"A00","details":{"code":"A00","cod999":{"code":"1"},"morbidity":{"code":999}}},"A01":{"code":"A01","details":{"code":"A01","cod999":null}},"A02.2†":{"code":"A02.2†","details":{"code":"A02.2†","cod999":{"code":"2"}}}}}`
	pairs, r, e := parseDiagnosisImport(strings.NewReader(fixture))
	if e != nil || len(pairs) != 2 || r.WithoutLink != 1 || pairs[0].ICD != "1" || pairs[1].Code != "A02.2+" {
		t.Fatalf("%+v %+v %v", pairs, r, e)
	}
	for _, bad := range []string{fixture + `{}`, strings.Replace(fixture, `"revision":"10"`, `"revision":"11"`, 1), strings.Replace(fixture, `"code":"1"`, `"code":"bad"`, 1), `{}`} {
		if _, _, e := parseDiagnosisImport(strings.NewReader(bad)); e == nil {
			t.Fatal("accepted invalid input")
		}
	}
}
func TestDiagnosisImportSourceFile(t *testing.T) {
	path := os.Getenv("SIUI_DIAGNOSIS_IMPORT_TEST_FILE")
	if path == "" {
		t.Skip("optional source fixture")
	}
	f, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	pairs, r, e := parseDiagnosisImport(f)
	if e != nil {
		t.Fatal(e)
	}
	if len(pairs) != 15082 || r.Diagnoses != 17560 || r.WithoutLink != 2478 {
		t.Fatalf("unexpected source counts: %d %+v", len(pairs), r)
	}
}
func TestDiagnosisImportTransaction(t *testing.T) {
	m, _ := newTestModule(t, testPostgresSettings(t))
	ctx := context.Background()
	db, e := m.database(ctx)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(ctx, `INSERT INTO siui_data_diagnosis_nodes(kind,code,name,names,normalized,fingerprint,types) VALUES
 ('ICD10','1','Holera','[]','holera','i',ARRAY['CLIN']),
 ('Cim10','1_1_A00','Holera','[]','holera','c',ARRAY['CLIN']),
 ('Cim10','1_2_A02.2+','Altul','[]','altul','d',ARRAY['CLIN'])`)
	if e != nil {
		t.Fatal(e)
	}
	pairs := []diagnosisImportPair{{"A00", "1"}, {"A02.2+", "1"}, {"A99", "1"}, {"A01", "999"}}
	run := func() diagnosisImportReport {
		r, e := importDiagnosisLinks(ctx, db, pairs, diagnosisImportReport{Unresolved: []diagnosisImportPair{}}, "tester")
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	r := run()
	if r.Imported != 2 || len(r.Unresolved) != 2 {
		t.Fatalf("%+v", r)
	}
	_, e = db.Exec(ctx, `UPDATE siui_data_diagnosis_links SET status='rejected' WHERE cim10='1_1_A00'`)
	if e != nil {
		t.Fatal(e)
	}
	r = run()
	if r.Imported != 0 || r.Existing != 2 {
		t.Fatalf("%+v", r)
	}
	var audits int
	db.QueryRow(ctx, `SELECT count(*) FROM siui_data_diagnosis_audit`).Scan(&audits)
	if audits != 2 {
		t.Fatalf("audits %d", audits)
	}
	var status string
	db.QueryRow(ctx, `SELECT status FROM siui_data_diagnosis_links WHERE cim10='1_1_A00'`).Scan(&status)
	if status != "rejected" {
		t.Fatal(status)
	}
}
