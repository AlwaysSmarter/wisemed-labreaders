package ecard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestBackendStopHelper(t *testing.T) {
	if os.Getenv("ECARD_TEST_STOP_HELPER") != "1" {
		return
	}
	for {
		if _, err := os.Stat(os.Getenv("ECARD_TEST_STOP_FILE")); err == nil {
			_ = os.WriteFile(os.Getenv("ECARD_TEST_STOP_ACK"), []byte("stopped"), 0600)
			os.Exit(0)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func TestBackendCloseRequestsGracefulStopBeforeKilling(t *testing.T) {
	dir := t.TempDir()
	stopDir := filepath.Join(dir, "control")
	if err := os.Mkdir(stopDir, 0700); err != nil {
		t.Fatal(err)
	}
	stopFile, ack := filepath.Join(stopDir, "stop"), filepath.Join(dir, "ack")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBackendStopHelper$")
	cmd.Env = append(os.Environ(), "ECARD_TEST_STOP_HELPER=1", "ECARD_TEST_STOP_FILE="+stopFile, "ECARD_TEST_STOP_ACK="+ack)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &processBackend{cmd: cmd, in: in, cancel: cancel, stopDir: stopDir, stopFile: stopFile}
	p.Close()
	p.Close()
	if data, err := os.ReadFile(ack); err != nil || string(data) != "stopped" {
		t.Fatalf("host did not stop gracefully: %v", err)
	}
	if _, err := os.Stat(stopDir); !os.IsNotExist(err) {
		t.Fatal("control directory was not removed")
	}
}
