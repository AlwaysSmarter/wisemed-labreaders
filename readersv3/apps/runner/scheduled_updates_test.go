package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wisemed-labreaders/readersv3/core/config"
	"wisemed-labreaders/readersv3/shared/appupdates"
)

func TestNightUpdateWindowAndNextCheck(t *testing.T) {
	for _, tc := range []struct {
		now, next string
		active    bool
	}{
		{"2026-12-17T18:59:59+02:00", "2026-12-17T19:00:00+02:00", false},
		{"2026-12-17T19:00:00+02:00", "2026-12-17T19:15:00+02:00", true},
		{"2026-12-17T23:59:59+02:00", "2026-12-18T00:00:00+02:00", true},
		{"2026-12-18T06:44:00+02:00", "2026-12-18T06:45:00+02:00", true},
		{"2026-12-18T06:45:00+02:00", "2026-12-18T19:00:00+02:00", true},
		{"2026-12-18T07:00:00+02:00", "2026-12-18T19:00:00+02:00", false},
	} {
		now, _ := time.Parse(time.RFC3339, tc.now)
		if got := nextNightUpdate(now).Format(time.RFC3339); got != tc.next {
			t.Errorf("%s: %s != %s", tc.now, got, tc.next)
		}
		if inUpdateWindow(now) != tc.active {
			t.Errorf("wrong window %s", tc.now)
		}
	}
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for _, stamp := range []string{"2026-03-29T01:59:00+01:00", "2026-10-25T02:59:00+02:00"} {
		now, _ := time.Parse(time.RFC3339, stamp)
		now = now.In(loc)
		next := nextNightUpdate(now)
		if !next.After(now) || next.Sub(now) > 15*time.Minute || next.Minute()%15 != 0 || !inUpdateWindow(next) {
			t.Fatalf("DST schedule: %v -> %v", now, next)
		}
	}
}

func testScheduledUpdater(t *testing.T, handler http.HandlerFunc) (*scheduledUpdates, *config.Config) {
	t.Helper()
	t.Setenv("WISEMED_CONTAINER", "")
	old := emitUpdateEvent
	emitUpdateEvent = func(int, string) {}
	t.Cleanup(func() { emitUpdateEvent = old })
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	cfg, err := config.Load("../siui-bridge/deployments/config.install.yaml")
	if err != nil {
		t.Fatal(err)
	}
	settings := cfg.ModuleSettings("app-updates")
	settings["enabled"], settings["auto_download"], settings["base_url"], settings["download_dir"] = true, true, server.URL, t.TempDir()
	cfg.Modules["wisemed-api"]["cfg_wisemed_key"] = "test-key"
	u := &scheduledUpdates{load: func() (*config.Config, error) { return cfg, nil }, now: func() time.Time { return time.Date(2026, 12, 17, 20, 0, 0, 0, time.Local) }, requests: make(chan string, 1), status: map[string]interface{}{"busy": false}}
	u.apply = func(string, *config.Config, string, string) error { return nil }
	return u, cfg
}

func TestScheduledAndManualUpdatePolicy(t *testing.T) {
	for _, tc := range []struct {
		name, action      string
		enabled, download bool
		hour              int
		checksum          string
		wantState         string
		applied           bool
	}{
		{"cash startup installs during day", "startup", true, true, 12, "valid", "installing", true},
		{"cash startup respects disabled updates", "startup", false, true, 12, "valid", "disabled", false},
		{"cash startup respects disabled download", "startup", true, false, 12, "valid", "update_available", false},
		{"cash scheduled download after window", "automatic", true, true, 7, "valid", "deferred", false},
		{"SIUI daytime check only", "daytime", true, true, 12, "valid", "update_available", false},
		{"SIUI daytime disabled", "daytime", false, true, 12, "valid", "disabled", false},
		{"startup downloads during day", "startup", true, true, 12, "valid", "deferred", false},
		{"startup respects disabled updates", "startup", false, true, 12, "valid", "disabled", false},
		{"startup respects disabled download", "startup", true, false, 12, "valid", "update_available", false},
		{"startup installs at night", "startup", true, true, 20, "valid", "installing", true},
		{"night installs optional latest", "automatic", true, true, 20, "valid", "installing", true},
		{"manual installs during day", "install", true, true, 12, "valid", "installing", true},
		{"manual overrides auto disabled", "install", false, false, 12, "valid", "installing", true},
		{"check only never downloads", "check", true, true, 20, "valid", "update_available", false},
		{"disabled", "automatic", false, true, 20, "valid", "disabled", false},
		{"download disabled", "automatic", true, false, 20, "valid", "update_available", false},
		{"download completed after window", "automatic", true, true, 7, "valid", "deferred", false},
		{"bad checksum", "install", true, true, 20, "bad", "verifying", false},
		{"missing checksum", "install", true, true, 20, "missing", "update_available", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			downloads, applied := 0, 0
			payload := []byte("verified test archive")
			sum := sha256.Sum256(payload)
			checksum := hex.EncodeToString(sum[:])
			if tc.checksum == "bad" {
				checksum = hex.EncodeToString(make([]byte, 32))
			}
			if tc.checksum == "missing" {
				checksum = ""
			}
			u, cfg := testScheduledUpdater(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/public/check-update" {
					json.NewEncoder(w).Encode(appupdates.CheckResponse{Status: "update_available", LatestVersion: "9.8.7", DownloadURL: "/latest.zip", ChecksumSHA256: checksum})
					return
				}
				downloads++
				w.Write(payload)
			})
			if strings.HasPrefix(tc.name, "cash ") {
				cfg.ModuleSettings("app-updates")["app_id"] = "wisemed-cash-register"
			}
			cfg.ModuleSettings("app-updates")["enabled"] = tc.enabled
			cfg.ModuleSettings("app-updates")["auto_download"] = tc.download
			u.now = func() time.Time { return time.Date(2026, 12, 17, tc.hour, 0, 0, 0, time.Local) }
			u.apply = func(path string, c *config.Config, id, version string) error {
				applied++
				if version != "9.8.7" {
					t.Fatal(version)
				}
				return nil
			}
			err := u.perform(context.Background(), tc.action)
			if tc.applied != errors.Is(err, errUpdateStarted) || (applied == 1) != tc.applied {
				t.Fatalf("apply %d error %v", applied, err)
			}
			if tc.checksum != "valid" && err == nil {
				t.Fatal("checksum error ignored")
			}
			if state := u.UpdateStatus()["state"]; state != tc.wantState {
				t.Fatalf("state=%v error=%v", state, err)
			}
			if (tc.action == "daytime" || tc.action == "check" || !tc.enabled && (tc.action == "automatic" || tc.action == "startup") || !tc.download && (tc.action == "automatic" || tc.action == "startup")) && downloads != 0 {
				t.Fatal("unexpected download")
			}
		})
	}
}

func TestUpdateRequestsAreSerialized(t *testing.T) {
	u := &scheduledUpdates{status: map[string]interface{}{}, requests: make(chan string, 1)}
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted := 0
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if u.RequestUpdate("install") == nil {
				mu.Lock()
				accepted++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if accepted != 1 || u.reserveAutomatic() {
		t.Fatalf("accepted %d concurrent updates", accepted)
	}
	snapshot := u.UpdateStatus()
	snapshot["busy"] = false
	if u.UpdateStatus()["busy"] != true {
		t.Fatal("snapshot aliases live state")
	}
	if u.RequestUpdate("unknown") == nil {
		t.Fatal("invalid action accepted")
	}
}

func TestScheduledCheckCancelsOnRuntimeShutdown(t *testing.T) {
	entered := make(chan struct{})
	u, _ := testScheduledUpdater(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(entered)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- u.Start(ctx) }()
	<-entered
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("HTTP request blocked shutdown")
	}
	if u.RequestUpdate("install") == nil {
		t.Fatal("stopped coordinator accepted request")
	}
}

func TestUpdateFailureStatusRemainsReadable(t *testing.T) {
	u := &scheduledUpdates{status: map[string]interface{}{}}
	u.phase("error", "server offline")
	status := u.UpdateStatus()
	if status["ok"] != true || status["state"] != "error" || status["message"] != "server offline" {
		t.Fatal(status)
	}
}
func TestMonitorCannotUseAnImplicitWiseMEDKey(t *testing.T) {
	called := false
	u, cfg := testScheduledUpdater(t, func(w http.ResponseWriter, r *http.Request) { called = true })
	cfg.ModuleSettings("app-updates")["app_id"] = "wisemed-monitor"
	delete(cfg.ModuleSettings("app-updates"), "api_key")
	if err := u.perform(context.Background(), "check"); err == nil || called {
		t.Fatalf("missing dedicated monitor key: %v request=%v", err, called)
	}
}

func TestStartupChecksDuringDayAndLogsResult(t *testing.T) {
	u, _ := testScheduledUpdater(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(appupdates.CheckResponse{Status: "up_to_date"})
	})
	u.now = func() time.Time { return time.Date(2026, 12, 17, 12, 0, 0, 0, time.Local) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var events []int
	emitUpdateEvent = func(id int, _ string) {
		events = append(events, id)
		if id == updateNoNewVersion {
			cancel()
		}
	}
	done := make(chan error, 1)
	go func() { done <- u.Start(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("startup skipped daytime check")
	}
	if len(events) != 2 || events[0] != updateCheckStarted || events[1] != updateNoNewVersion {
		t.Fatalf("events=%v", events)
	}
	if u.UpdateStatus()["trigger"] != "startup" {
		t.Fatal("startup not identified")
	}
}

func TestSIUIDaytimeSchedule(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 9, 0, 0, time.Local)
	if next := nextUpdateCheck(now, true); !next.Equal(now.Add(6 * time.Minute)) {
		t.Fatalf("next daytime check: %v", next)
	}
}
