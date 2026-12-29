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
	"wisemed-labreaders/readersv3/shared/appmeta"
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

type cronSession bool

func (valid cronSession) SessionIdentity(*http.Request) (string, bool, bool) {
	return "operator", false, bool(valid)
}

func TestDashboardRequiresWiseMEDSession(t *testing.T) {
	rt := runtime.New(&config.Config{}, log.New(io.Discard, "", 0), module.NewRegistry())
	m := &Module{}
	if err := m.Init(rt); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("x", 32)
	m.settings.Tokens = map[string]string{"client": token}
	for _, tc := range []struct{ valid, bearer bool }{{false, false}, {false, true}, {true, false}} {
		rt.RegisterService("local-http-control", cronSession(tc.valid))
		r := httptest.NewRequest("GET", "/cron/", nil)
		if tc.bearer {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		rt.Mux().ServeHTTP(w, r)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable dashboard")
		}
		if tc.valid {
			if w.Code != 200 || !strings.Contains(w.Body.String(), "Versiunea "+appmeta.CurrentVersion()) {
				t.Fatal("missing compiled version")
			}
		} else if w.Code != 303 || w.Header().Get("Location") != "/settings/reader?cron_login=1" || strings.Contains(w.Body.String(), "Programare") {
			t.Fatal("unprotected dashboard")
		}
	}
}

type scheduledStub struct{ called bool }

func (s *scheduledStub) CallScheduledAPI(_ context.Context, method, path string, params []byte, token string) (int, error) {
	s.called = method == "POST" && path == "/custom/action" && string(params) == `{"value":7}` && token == strings.Repeat("x", 32)
	return 200, nil
}
func TestScheduledAPIStep(t *testing.T) {
	e := openTest(t, Settings{Tokens: map[string]string{"app": strings.Repeat("x", 32)}})
	stub := &scheduledStub{}
	e.wiseAPI = stub
	job := Job{Name: "test", Steps: []Step{{ID: "run", Kind: "wisemed", Method: "POST", Target: "/custom/action", Params: []byte(`{"value":7}`)}}}
	if _, err := e.Add(job, "session:app", "app", ""); err == nil {
		t.Fatal("browser session accepted")
	}
	for _, target := range []string{"https://example.org", "//example.org", "/a/../b", "/a?x=1", "/%2e%2e"} {
		bad := clone(job)
		bad.Steps[0].Target = target
		if _, err := e.Add(bad, "token:app", "app", ""); err == nil {
			t.Fatal(target)
		}
	}
	j, err := e.Add(job, "token:app", "app", "")
	if err != nil {
		t.Fatal(err)
	}
	st := e.execute(context.Background(), *j, j.Steps[0])
	if !stub.called || st.StatusCode != 200 || st.State != "success" {
		t.Fatal(st)
	}
}
