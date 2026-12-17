package localhttp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type updateControllerStub struct {
	actions []string
	busy    bool
}

func (c *updateControllerStub) UpdateStatus() map[string]interface{} {
	return map[string]interface{}{"state": "downloading", "percent": 42, "busy": true}
}
func (c *updateControllerStub) RequestUpdate(action string) error {
	if c.busy {
		return errors.New("busy")
	}
	c.actions = append(c.actions, action)
	return nil
}

func TestUpdateActionRequiresAdminAndPost(t *testing.T) {
	for _, tc := range []struct {
		name, method, body string
		user               int
		auth, busy         bool
		want               int
	}{
		{"anonymous", "POST", `{"action":"install"}`, 0, false, false, 401},
		{"ordinary user", "POST", `{"action":"install"}`, 1, true, false, 403},
		{"get", "GET", "", 0, true, false, 405},
		{"invalid", "POST", `{"action":"delete"}`, 0, true, false, 400},
		{"admin check", "POST", `{"action":"check"}`, 0, true, false, 202},
		{"admin install", "POST", `{"action":"install"}`, -1, true, false, 202},
		{"busy", "POST", `{"action":"install"}`, 0, true, true, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			controller := &updateControllerStub{busy: tc.busy}
			rt := &wssSecretRuntime{services: map[string]interface{}{"app-update-controller": controller}}
			m := &Module{rt: rt}
			r := httptest.NewRequest(tc.method, "/api/app-update/action", strings.NewReader(tc.body))
			if tc.auth {
				token, err := m.encodeSessionToken(session{ID: "id", Username: "test", UserType: tc.user, ExpiresAt: time.Now().Add(time.Minute)})
				if err != nil {
					t.Fatal(err)
				}
				r.AddCookie(&http.Cookie{Name: m.sessionCookieName(), Value: token})
			}
			w := httptest.NewRecorder()
			m.handleAppUpdateAction(w, r)
			if w.Code != tc.want {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if (len(controller.actions) > 0) != (tc.want == 202) {
				t.Fatalf("unexpected actions %v", controller.actions)
			}
		})
	}
}
func TestUpdateStatusPollingNeverStartsAnotherCheck(t *testing.T) {
	c := &updateControllerStub{}
	m := &Module{rt: &wssSecretRuntime{services: map[string]interface{}{"app-update-controller": c}}}
	for i := 0; i < 5; i++ {
		status := m.appUpdateStatus(true)
		if status["state"] != "downloading" || status["percent"] != 42 {
			t.Fatal(status)
		}
	}
	if len(c.actions) != 0 {
		t.Fatal("GET status started an update")
	}
}
func TestUpdatePageAvailableInAllUtilityModes(t *testing.T) {
	for _, protocol := range []string{"siui", "siui-history", "siui-data", "ecard", "wisemed-ai", "wisemed-cron", "cash-register", "html-print-formatter", "signing-pad", "barcodeprinter", "astm"} {
		m := &Module{rt: &wssSecretRuntime{services: map[string]interface{}{"analyzer-config": map[string]interface{}{"protocol": protocol}}}}
		w := httptest.NewRecorder()
		m.handleIndex(w, httptest.NewRequest("GET", "/update", nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), `id="view-update"`) {
			t.Fatalf("%s: %d", protocol, w.Code)
		}
	}
}

type failedUpdateStub struct{}

func (*failedUpdateStub) RequestUpdate(string) error { return nil }
func (*failedUpdateStub) UpdateStatus() map[string]interface{} {
	return map[string]interface{}{"ok": true, "state": "error", "message": "download failed https://updates.example/package?token=private-test"}
}
func TestPublicUpdateBadgeDoesNotExposeDetailedDownloadErrors(t *testing.T) {
	m := &Module{rt: &wssSecretRuntime{services: map[string]interface{}{"app-update-controller": &failedUpdateStub{}}}}
	for _, authenticated := range []bool{false, true} {
		r := httptest.NewRequest("GET", "/api/app-update/status", nil)
		if authenticated {
			token, err := m.encodeSessionToken(session{ID: "id", Username: "test", UserType: 0, ExpiresAt: time.Now().Add(time.Minute)})
			if err != nil {
				t.Fatal(err)
			}
			r.AddCookie(&http.Cookie{Name: m.sessionCookieName(), Value: token})
		}
		w := httptest.NewRecorder()
		m.handleAppUpdateStatus(w, r)
		if w.Code != 200 || strings.Contains(w.Body.String(), "private-test") != authenticated {
			t.Fatalf("authenticated=%v status=%d body=%s", authenticated, w.Code, w.Body.String())
		}
	}
}
