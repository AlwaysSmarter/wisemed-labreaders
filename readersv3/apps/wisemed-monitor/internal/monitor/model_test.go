package monitor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shirou/gopsutil/v4/process"
)

func fixture(t *testing.T, body string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, "generic-test-reader")
	if os.PathSeparator == '\\' {
		exe += ".exe"
	}
	if e := os.WriteFile(exe, []byte("fixture"), 0700); e != nil {
		t.Fatal(e)
	}
	cfg := filepath.Join(dir, "deployments", "config.yaml")
	if e := os.MkdirAll(filepath.Dir(cfg), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(cfg, []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
	return exe, cfg
}
func TestReadAppUsesRealEquipmentAndModulePort(t *testing.T) {
	exe, cfg := fixture(t, "reader:\n  label: Analizor test\n  equipment_id: 7\nlocal_http:\n  address: 127.0.0.1:18080\nmodules:\n  local-http:\n    enabled: true\n    address: '[::1]:19117'\n  wisemed-api:\n    echipament_id: 42\n    cfg_wisemed_key: never-display-this\n")
	a, ok := readApp(exe, cfg)
	if !ok || a.Error != "" || a.Name != "Analizor test" || a.EquipmentID != "42" || a.Port != "19117" {
		t.Fatalf("%+v", a)
	}
	if strings.Contains(a.Details(), "never-display-this") {
		t.Fatal("credential leak")
	}
	a.Service = &Service{Name: "test", Known: true}
	if !strings.Contains(a.Title(), "🔴 🔵") {
		t.Fatal(a.Title())
	}
	a.Processes = []Process{{PID: 12}}
	if !strings.Contains(a.Title(), "🟢 🔵") {
		t.Fatal(a.Title())
	}
}
func TestTemplateFallbackAndDisabledHTTP(t *testing.T) {
	exe, cfg := fixture(t, "reader:\n  label: Test\nmodules:\n  local-http:\n    enabled: false\n    address: 127.0.0.1:9999\n")
	if e := os.Rename(cfg, filepath.Join(filepath.Dir(cfg), "config.install.yaml")); e != nil {
		t.Fatal(e)
	}
	a, ok := readApp(exe, cfg)
	if !ok || a.Error != "" || a.Port != "" {
		t.Fatalf("%+v", a)
	}
}
func TestConfigArgumentsKeepInstancesDistinct(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"reader", "-config", "one.yaml"}, {"reader", "--config=one.yaml"}, {"reader", "-config=one.yaml"}} {
		if got := ConfigFromArgs(args, dir); got != filepath.Join(dir, "one.yaml") {
			t.Fatal(got)
		}
	}
	a := App{Executable: filepath.Join(dir, "reader"), Config: filepath.Join(dir, "a.yaml")}
	b := a
	b.Config = filepath.Join(dir, "b.yaml")
	if a.Key() == b.Key() {
		t.Fatal("instances merged")
	}
	b = a
	b.Executable = a.Executable + "-v3"
	if a.Key() != b.Key() {
		t.Fatal("alternate binaries of the same installation must not create duplicate menu entries")
	}
}
func TestMalformedConfigurationDisablesControl(t *testing.T) {
	exe, cfg := fixture(t, "reader: [ invalid")
	a, ok := readApp(exe, cfg)
	if !ok || a.Controllable() {
		t.Fatalf("%+v", a)
	}
	if _, ok = readApp(filepath.Join(filepath.Dir(exe), "unrelated"), cfg); ok {
		t.Fatal("unrelated executable accepted")
	}
}
func TestSettingsPreserveOperatorChoices(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	s := DefaultSettings()
	s.Modules.Updates.Enabled = false
	s.Modules.Updates.AutoDownload = false
	s.Modules.Updates.Channel = "preview"
	s.Roots = []string{"/custom"}
	if e := SaveSettings(p, s); e != nil {
		t.Fatal(e)
	}
	loaded, e := LoadSettings(p)
	if e != nil || loaded.Modules.Updates.Enabled || loaded.Modules.Updates.AutoDownload || loaded.Modules.Updates.Channel != "preview" || len(loaded.Roots) != 1 {
		t.Fatalf("%+v %v", loaded, e)
	}
}
func TestReleaseDefaultsAppliedOnFirstRun(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	s, e := LoadSettings(p, []byte("modules:\n  app-updates:\n    base_url: https://updates.example.test\n"))
	if e != nil || s.Modules.Updates.BaseURL != "https://updates.example.test" || s.Modules.Updates.AppID != "wisemed-monitor" {
		t.Fatalf("%+v %v", s, e)
	}
}
func TestRefusesReusedPIDWithoutSignalling(t *testing.T) {
	p, e := process.NewProcess(int32(os.Getpid()))
	if e != nil {
		t.Fatal(e)
	}
	exe, e := p.Exe()
	if e != nil {
		t.Fatal(e)
	}
	created, e := p.CreateTime()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = verifiedProcess(context.Background(), App{Executable: exe}, Process{PID: p.Pid, Created: created + 1}); e == nil {
		t.Fatal("reused PID accepted")
	}
}
