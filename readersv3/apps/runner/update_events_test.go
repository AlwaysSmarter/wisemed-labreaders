package runner

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"wisemed-labreaders/readersv3/core/config"
)

func TestUpdateEventsReportDecisionsWithoutProgressOrPrematureSuccess(t *testing.T) {
	for _, tc := range []struct {
		name         string
		download     bool
		failDownload bool
		checksum     string
		want         []int
	}{
		{"disabled", false, false, "", []int{updateAvailable, updateDownloadSkipped}},
		{"downloaded", true, false, "", []int{updateAvailable, updateDownloadStarted, updateDownloaded, updateInstallDeferred}},
		{"download-failed", true, true, "", []int{updateAvailable, updateDownloadStarted, updateFailed}},
		{"checksum-failed", true, false, "invalid", []int{updateAvailable, updateDownloadStarted, updateFailed}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ids []int
			previous := emitUpdateEvent
			emitUpdateEvent = func(id int, message string) {
				ids = append(ids, id)
				if !strings.Contains(message, "siui-bridge:") || !strings.Contains(message, "9.8.7") {
					t.Errorf("event lacks app/version: %s", message)
				}
			}
			t.Cleanup(func() { emitUpdateEvent = previous })
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/public/check-update" {
					_ = json.NewEncoder(w).Encode(map[string]any{"status": "update_available", "latest_version": "9.8.7", "download_url": "/update.bin", "checksum_sha256": tc.checksum})
					return
				}
				if tc.failDownload {
					http.Error(w, "failed", 500)
					return
				}
				_, _ = w.Write([]byte("package"))
			}))
			defer server.Close()
			cfg, err := config.Load("../siui-bridge/deployments/config.install.yaml")
			if err != nil {
				t.Fatal(err)
			}
			settings := cfg.ModuleSettings("app-updates")
			settings["base_url"], settings["auto_download"], settings["download_dir"] = server.URL, tc.download, t.TempDir()
			cfg.Modules["wisemed-api"]["cfg_wisemed_key"] = "test-key"
			if err := checkForUpdates(cfg, RunOptions{}); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(ids, tc.want) {
				t.Fatalf("events=%v, want=%v", ids, tc.want)
			}
		})
	}
}

func TestUpdateSuccessEventFollowsRestart(t *testing.T) {
	script := windowsArchiveUpdateScript("stage", "app", "exe", "config", "log", "service", "task", 123, "reader", "9.8.7")
	ready := strings.Index(script, "::Running")
	success := strings.Index(script, "Write-UpdateEvent 105 'Information'")
	failure := strings.Index(script, "Write-UpdateEvent 106 'Error'")
	if ready < 0 || success <= ready || failure <= success || !strings.Contains(script, "reader: Versiunea 9.8.7 a fost instalata cu succes") {
		t.Fatal("installation events must follow successful restart and identify the target version")
	}
}
