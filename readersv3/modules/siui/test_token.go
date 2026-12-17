package siui

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"wisemed-labreaders/readersv3/shared/apibridge"
)

const testProfileID = "CurrentUser:TESTCERT"

// Activation lives only in memory: restart and expiry both disable the token.
func (m *Module) testTokenHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := strings.TrimPrefix(r.URL.Path, "/api/siui/")
		guard, ok := m.guard.(interface{ SessionSuperadmin(*http.Request) bool })
		_, remote := apibridge.PrincipalFrom(r.Context())
		super := ok && !remote && r.Header.Get("Authorization") == "" && guard.SessionSuperadmin(r)
		if route == "test-token" {
			if !super {
				fail(w, 403, "local super administrator required")
				return
			}
			m.mu.Lock()
			switch r.Method {
			case "POST":
				m.testTokenUntil = time.Now().Add(30 * time.Minute)
			case "DELETE":
				m.testTokenUntil = time.Time{}
			case "GET":
			default:
				m.mu.Unlock()
				fail(w, 405, "method not allowed")
				return
			}
			until := m.testTokenUntil
			m.mu.Unlock()
			respond(w, 200, map[string]any{"ok": true, "active": time.Now().Before(until), "expires_at": until, "certificate_profile": testProfileID, "client_id": "TEST"})
			return
		}
		key := apibridge.CertificateFrom(r.Context())
		if key == "" {
			key = r.URL.Query().Get("certificate_profile")
		}
		if !strings.EqualFold(key, testProfileID) {
			next.ServeHTTP(w, r)
			return
		}
		m.mu.Lock()
		until := m.testTokenUntil
		m.mu.Unlock()
		if !time.Now().Before(until) {
			fail(w, 403, "TESTCERT is inactive or expired; local super administrator must activate it")
			return
		}
		// Never dispatch test requests to real certificate, SOAP, queue or history code.
		if route == "settings" {
			if r.Method != "GET" {
				fail(w, 403, "TESTCERT configuration is read-only")
				return
			}
			respond(w, 200, map[string]any{"ok": true, "settings": map[string]any{"certificate_store": "CurrentUser", "certificate_thumbprint": "TESTCERT", "username": "TEST", "client_id": "TEST", "test": true, "readonly": true}})
			return
		}
		forced := r.URL.Query().Has("fail")
		if r.Body != nil && r.ContentLength != 0 {
			var body map[string]json.RawMessage
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&body); err != nil {
				fail(w, 400, "invalid test JSON request")
				return
			}
			if _, exists := body["fail"]; exists {
				forced = true
			}
		}
		result := "ok"
		if forced {
			result = "fail"
		}
		respond(w, 200, map[string]any{"ok": !forced, "fail": forced, "result": result, "test": true, "offline": true, "certificate_profile": testProfileID, "client_id": "TEST", "parafa": "TEST", "expires_at": until})
	})
}
