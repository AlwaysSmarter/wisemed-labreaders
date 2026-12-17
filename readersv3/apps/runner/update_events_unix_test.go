//go:build !windows

package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnixUpdaterLogsActualResult(t *testing.T) {
	for _, failCopy := range []bool{false, true} {
		name := "success"
		if failCopy {
			name = "copy-failure"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			stage, app := filepath.Join(dir, "stage"), filepath.Join(dir, "app")
			if !failCopy {
				if err := os.Mkdir(stage, 0700); err != nil {
					t.Fatal(err)
				}
				// exec keeps the recorded PID alive; cleanup terminates it below.
				if err := os.WriteFile(filepath.Join(stage, "reader"), []byte("#!/bin/sh\necho $$ > \"$TEST_PID\"\nexec sleep 30\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Mkdir(app, 0700); err != nil {
				t.Fatal(err)
			}
			// Capture only this script's system events without touching host logs.
			if err := os.WriteFile(filepath.Join(dir, "logger"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$TEST_EVENTS\"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			events, pidPath := filepath.Join(dir, "events"), filepath.Join(dir, "pid")
			defer func() {
				if pid, err := os.ReadFile(pidPath); err == nil {
					_ = exec.Command("kill", strings.TrimSpace(string(pid))).Run()
				}
			}()
			cmd := exec.Command("/bin/sh", "-c", unixArchiveUpdateScript(stage, app, filepath.Join(app, "reader"), "config", "test-reader", "9.8.7"))
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "TEST_EVENTS="+events, "TEST_PID="+pidPath)
			output, err := cmd.CombinedOutput()
			if (err != nil) != failCopy {
				t.Fatalf("script: %v %s", err, output)
			}
			data, err := os.ReadFile(events)
			if err != nil {
				t.Fatal(err)
			}
			want, forbidden := "event=105", "event=106"
			if failCopy {
				want, forbidden = forbidden, want
			}
			if !strings.Contains(string(data), want) || strings.Contains(string(data), forbidden) || !strings.Contains(string(data), "test-reader") || !strings.Contains(string(data), "9.8.7") {
				t.Fatalf("wrong events: %s", data)
			}
		})
	}
}
