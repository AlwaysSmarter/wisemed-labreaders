package runner

import (
	"bufio"
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wisemed-labreaders/readersv3/core/config"
	"wisemed-labreaders/readersv3/modules/cashregister"
)

func TestCashRegisterSetupRequiresMedicalIdentity(t *testing.T) {
	cfg := config.Default()
	cfg.Analyzer.Protocol = "cash-register"
	cfg.Analyzer.CommType = "utility"
	cfg.Modules["wisemed-api"] = map[string]interface{}{"cfg_wisemed_protocol": "https", "cfg_wisemed_ip": "example.invalid", "cfg_wisemed_port": "443", "cfg_wisemed_path": "/api", "cfg_wisemed_key": "test"}
	if !needsBootstrap(cfg) {
		t.Fatal("cash register must register its medical unit and equipment identity")
	}
	delete(cfg.Modules, "storage-sqlite")
	delete(cfg.Modules, "result-sync")
	delete(cfg.Modules, "transport-file")
	bootstrapModuleSettings(bufio.NewReader(strings.NewReader(strings.Repeat("\n", 10))), cfg, true)
	for _, id := range []string{"storage-sqlite", "result-sync", "transport-file"} {
		if _, ok := cfg.Modules[id]; ok {
			t.Fatalf("laboratory module prompted: %s", id)
		}
	}
}

func TestCashRegisterRuntimeReleasesDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("reader:\n  id: wisemed-cash-register\nanalyzer:\n  protocol: cash-register\nmodules:\n  app-updates:\n    enabled: false\n  cash-register:\n    path: cash.db\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 2; i++ {
		if err := runAppLoop(ctx, path, []string{"cash-register"}, log.New(io.Discard, "", 0), RunOptions{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	e, err := cashregister.Open(filepath.Join(filepath.Dir(path), "cash.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	e.Close()
}
