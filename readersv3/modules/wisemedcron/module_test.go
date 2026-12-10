package wisemedcron

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"wisemed-labreaders/readersv3/core/config"
	"wisemed-labreaders/readersv3/core/module"
	"wisemed-labreaders/readersv3/core/runtime"
	"wisemed-labreaders/readersv3/shared/apibridge"
)

func TestHTTPAndWSMIdentity(t *testing.T) {
	cfg := &config.Config{}
	rt := runtime.New(cfg, log.New(io.Discard, "", 0), module.NewRegistry())
	m := &Module{}
	if err := m.Init(rt); err != nil {
		t.Fatal(err)
	}
	m.settings.Tokens = map[string]string{"client": "01234567890123456789012345678901"}
	e := openTest(t, Settings{Path: filepath.Join(t.TempDir(), "cron.db"), AllowedOrigins: []string{"https://example.org"}})
	rt.RegisterService("wisemed-cron-engine", e)
	req := httptest.NewRequest("GET", "/api/cron/jobs", nil)
	req.Header.Set("X-Tenant-ID", "forged")
	w := httptest.NewRecorder()
	rt.Mux().ServeHTTP(w, req)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	body := `{"name":"WSM job","owner":"forged","client":"forged","ip":"forged","schedule":{"mode":"at","at":"2099-01-01T00:00:00Z"},"steps":[{"id":"one","kind":"http","target":"https://example.org"}]}`
	principal := apibridge.Principal{TenantID: "tenant", Subject: "operator", SourceIP: "192.0.2.1", ConnectionID: "connection", Admin: true}
	result, err := apibridge.Invoke(context.Background(), rt.Mux(), principal, apibridge.Request{Method: "POST", Path: "/api/cron/jobs", Body: []byte(body)})
	if err != nil || result.Status != 201 {
		t.Fatal(result, err)
	}
	jobs := e.View("wsm:tenant:operator", false).Jobs
	if len(jobs) != 1 || jobs[0].IP != "192.0.2.1" || jobs[0].Client != "operator" {
		t.Fatal(jobs)
	}
	req = httptest.NewRequest("GET", "/api/cron/jobs", nil)
	req.Header.Set("Authorization", "Bearer "+m.settings.Tokens["client"])
	w = httptest.NewRecorder()
	rt.Mux().ServeHTTP(w, req)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatal(w.Code, w.Body.String())
	}
	req = httptest.NewRequest("POST", "/api/cron/jobs", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+m.settings.Tokens["client"])
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.org")
	w = httptest.NewRecorder()
	rt.Mux().ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
}
