package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wisemed-labreaders/readersv3/apps/wisemed-monitor/internal/monitor"
)

func TestLocalUIRejectsMissingTokenAndForeignHost(t *testing.T) {
	a := &application{token: "secret", baseURL: "http://127.0.0.1:1234", settings: monitor.DefaultSettings()}
	for _, url := range []string{"http://127.0.0.1:1234/settings", "http://foreign.test/settings?token=secret"} {
		r := httptest.NewRequest("GET", url, nil)
		w := httptest.NewRecorder()
		a.serve(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatal(w.Code)
		}
	}
}
func TestSettingsNeverRenderStoredUpdateKey(t *testing.T) {
	s := monitor.DefaultSettings()
	s.Modules.Updates.APIKey = "DO-NOT-EXPOSE"
	a := &application{token: "secret", baseURL: "http://127.0.0.1:1234", settings: s}
	r := httptest.NewRequest("GET", a.baseURL+"/settings?token=secret", nil)
	w := httptest.NewRecorder()
	a.serve(w, r)
	if w.Code != 200 || strings.Contains(w.Body.String(), "DO-NOT-EXPOSE") || !strings.Contains(w.Body.String(), "Configurare") {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestNoUpdateRequestWithoutDedicatedKey(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer server.Close()
	s := monitor.DefaultSettings()
	s.Modules.Updates.BaseURL = server.URL
	a := &application{settings: s}
	a.checkUpdates()
	if called || !strings.Contains(a.updateStatus, "Nicio cerere") {
		t.Fatal(a.updateStatus)
	}
}

type monitorUpdateStub struct{ action string }

func (*monitorUpdateStub) Start(context.Context) error { return nil }
func (*monitorUpdateStub) UpdateStatus() map[string]interface{} {
	return map[string]interface{}{"ok": true, "busy": false, "state": "idle"}
}
func (u *monitorUpdateStub) RequestUpdate(action string) error { u.action = action; return nil }
func TestMonitorUpdateActionRetainsLocalProtection(t *testing.T) {
	for _, tc := range []struct {
		name, host, token, origin string
		want                      int
	}{
		{"local", "127.0.0.1:1234", "secret", "http://127.0.0.1:1234", 202},
		{"no token", "127.0.0.1:1234", "", "", 403},
		{"foreign host", "foreign.test", "secret", "", 403},
		{"foreign origin", "127.0.0.1:1234", "secret", "https://foreign.test", 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			updater := &monitorUpdateStub{}
			a := &application{token: "secret", baseURL: "http://127.0.0.1:1234", updater: updater}
			r := httptest.NewRequest("POST", "http://"+tc.host+"/api/app-update/action?token="+tc.token, strings.NewReader(`{"action":"install"}`))
			r.Header.Set("Origin", tc.origin)
			w := httptest.NewRecorder()
			a.serve(w, r)
			if w.Code != tc.want || (updater.action != "") != (tc.want == 202) {
				t.Fatalf("status=%d action=%s", w.Code, updater.action)
			}
		})
	}
}
