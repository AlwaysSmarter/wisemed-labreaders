package siui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type testSuperGuard struct{ super bool }

func (g testSuperGuard) RequireSession(h http.Handler) http.Handler { return h }
func (g testSuperGuard) SessionIdentity(*http.Request) (string, bool, bool) {
	return "test", true, true
}
func (g testSuperGuard) SessionSuperadmin(*http.Request) bool { return g.super }

func TestTestTokenActivationAndOfflineIsolation(t *testing.T) {
	m := &Module{guard: testSuperGuard{true}}
	h := m.testTokenHandler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("test request reached real backend") }))
	call := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	path := "/api/siui/insured?certificate_profile=CurrentUser:TESTCERT"
	if w := call("POST", path, "{}"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	before := time.Now()
	if w := call("POST", "/api/siui/test-token", "{}"); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if d := m.testTokenUntil.Sub(before); d < 30*time.Minute || d > 30*time.Minute+time.Second {
		t.Fatal(d)
	}
	for _, tc := range []struct{ path, body, want string }{{path, "{}", `"ok":true`}, {path + "&fail=1", "{}", `"ok":false`}, {path, `{"fail":true}`, `"ok":false`}} {
		w := call("POST", tc.path, tc.body)
		if w.Code != 200 || !strings.Contains(w.Body.String(), tc.want) {
			t.Fatal(w.Body.String())
		}
	}
	if w := call("POST", "/api/siui/settings?certificate_profile=CurrentUser:TESTCERT", `{"client_id":"OTHER"}`); w.Code != 403 {
		t.Fatal(w.Code)
	}
	m.testTokenUntil = time.Now().Add(-time.Second)
	if w := call("POST", path, "{}"); w.Code != 403 {
		t.Fatal(w.Code)
	}
}
func TestTestTokenActivationRequiresLocalSuperadmin(t *testing.T) {
	for _, tc := range []struct {
		super  bool
		bearer string
	}{{false, ""}, {true, "Bearer token"}} {
		m := &Module{guard: testSuperGuard{tc.super}}
		r := httptest.NewRequest("POST", "/api/siui/test-token", strings.NewReader("{}"))
		r.Header.Set("Authorization", tc.bearer)
		w := httptest.NewRecorder()
		m.testTokenHandler(nil).ServeHTTP(w, r)
		if w.Code != 403 || !m.testTokenUntil.IsZero() {
			t.Fatal(w.Code)
		}
	}
}
