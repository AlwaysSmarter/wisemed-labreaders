package siui

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestCNASReportsCatalogAndHTML(t *testing.T) {
	if err := loadReportDefinitions(); err != nil {
		t.Fatal(err)
	}
	if len(reportDefinitions) != 22 {
		t.Fatalf("want 22 source reports, got %d", len(reportDefinitions))
	}
	for id := range reportDefinitions {
		source, err := cnasReportHTML(id, cnasReportInput{Blank: true})
		if err != nil {
			t.Fatal(id, err)
		}
		for _, required := range []string{"<!doctype html>", "CnasReports.render", "data:font/woff2;base64,", "cnas-definition", "window.printError"} {
			if !strings.Contains(source, required) {
				t.Fatalf("%s missing %s", id, required)
			}
		}
		if strings.Contains(source, `<script src=`) || strings.Contains(source, `<link href=`) {
			t.Fatal("external runtime dependency", id)
		}
	}
}
func TestCNASReportsRejectUnknownAndEscapeData(t *testing.T) {
	if _, err := cnasReportHTML("../../secret", cnasReportInput{}); err == nil {
		t.Fatal("unknown template accepted")
	}
	payload := `</script><script>window.pwned=1</script>`
	source, err := cnasReportHTML("DefaultMedicalLetterReport", cnasReportInput{Data: map[string]any{"MedicalLetter.FIRST_NAME": payload}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(source, payload) {
		t.Fatal("script injection")
	}
	if _, err = cnasReportHTML("DefaultMedicalLetterReport", cnasReportInput{Rows: make([]map[string]any, 1001)}); err == nil {
		t.Fatal("unbounded rows")
	}
}
func TestCNASReportsHTTP(t *testing.T) {
	_, rt := serviceTestModule(t, &operationBackend{t: t})
	for _, tc := range []struct {
		path, method, body string
		status             int
	}{{"reports", "GET", "", 200}, {"reports/DefaultPrescriptionReport", "POST", `{"blank":true,"format":"html"}`, 200}, {"reports/missing", "POST", `{}`, 404}, {"reports/DefaultPrescriptionReport", "POST", `{"format":"exe"}`, 400}, {"reports/DefaultPrescriptionReport", "GET", "", 405}} {
		req := httptest.NewRequest(tc.method, "/api/siui/"+tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "test-local-session")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		rt.mux.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body.String())
		}
	}
	req := httptest.NewRequest("GET", "/api/siui/reports", nil)
	w := httptest.NewRecorder()
	rt.mux.ServeHTTP(w, req)
	if w.Code == 200 {
		t.Fatal("unauthenticated catalog")
	}
}
func TestCNASReportsPDF(t *testing.T) {
	if os.Getenv("CNAS_RENDER_PDF_TEST") != "1" {
		t.Skip("requires local Chrome")
	}
	_, rt := serviceTestModule(t, &operationBackend{t: t})
	body, _ := json.Marshal(cnasReportInput{Blank: true, Format: "pdf"})
	req := httptest.NewRequest("POST", "/api/siui/reports/DefaultWLClnMedicalNoteReport", bytes.NewReader(body))
	req.Header.Set("Authorization", "test-local-session")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	rt.mux.ServeHTTP(w, req)
	if w.Code != 200 || !bytes.HasPrefix(w.Body.Bytes(), []byte("%PDF")) {
		t.Fatalf("PDF: %d %s", w.Code, w.Body.String())
	}
}
