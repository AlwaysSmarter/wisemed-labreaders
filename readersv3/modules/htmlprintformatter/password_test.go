package htmlprintformatter

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func TestRejectInvalidPDFProtection(t *testing.T) {
	s := testAuthSettings(Settings{MaxBodyBytes: 4096, DefaultTimeoutMS: 1000})
	m := &Module{settings: s}
	for _, tc := range []struct{ path, value string }{
		{"/pdf", "null"}, {"/pdf", "123456"}, {"/pdf", `""`}, {"/pdf", `"   "`}, {"/pdf", `"123\n456"`},
		{"/api/html-print-formatter/pdf", `"` + strings.Repeat("x", 128) + `"`}, {"/render", `"secret-fixture"`},
	} {
		req := httptest.NewRequest("POST", tc.path, strings.NewReader(`{"html":"<p>Test</p>","pdf_password":`+tc.value+`}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", testBearer(t, s))
		w := httptest.NewRecorder()
		m.handleRender(w, req)
		if w.Code != 400 || w.Header().Get("X-PDF-Encrypted") != "" || strings.Contains(w.Body.String(), "secret-fixture") {
			t.Fatal("invalid protection request was not rejected cleanly")
		}
	}
	if out, err := encryptPDF([]byte("broken"), "secret-fixture"); err == nil || out != nil || strings.Contains(err.Error(), "secret-fixture") {
		t.Fatal("encryption did not fail closed")
	}
}

func checkProtectedPDF(t *testing.T, data []byte, pw string) {
	t.Helper()
	if !bytes.HasPrefix(data, []byte("%PDF-")) || bytes.Contains(data, []byte(pw)) {
		t.Fatal("invalid protected PDF")
	}
	for _, attempt := range []string{"", "incorrect", pw} {
		cfg := model.NewDefaultConfiguration()
		cfg.UserPW = attempt
		cfg.Offline = true
		var plain bytes.Buffer
		err := api.Decrypt(bytes.NewReader(data), &plain, cfg)
		if (err == nil) != (attempt == pw) {
			t.Fatalf("unexpected PDF authorization result, valid password=%t", attempt == pw)
		}
	}
	// A second, independent reader tests interoperability using only fixture data.
	if path, err := exec.LookPath("pdftotext"); err == nil {
		for _, attempt := range []string{"", "incorrect", pw} {
			cmd := exec.Command(path, "-upw", attempt, "-", "-")
			cmd.Stdin = bytes.NewReader(data)
			text, err := cmd.Output()
			if attempt == pw {
				if err != nil || !bytes.Contains(text, []byte("PDF FIXTURE")) {
					t.Fatalf("independent reader failed: %v", err)
				}
			} else if err == nil || len(text) > 0 {
				t.Fatal("independent reader unexpectedly opened document")
			}
		}
	}
}

func TestPasswordJSONRoundTrip(t *testing.T) {
	for _, pw := range []OpenPassword{"", "000123", "7MX0QK"} {
		encoded, err := json.Marshal(Request{HTML: "content", PDFPassword: pw})
		var req Request
		if err != nil || json.Unmarshal(encoded, &req) != nil || req.PDFPassword != pw {
			t.Fatal("password round trip failed")
		}
	}
}
