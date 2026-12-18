package cashregister

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"

	"gopkg.in/yaml.v3"
)

type browserRuntime struct{ *testRuntime }

func (r *browserRuntime) ModuleSettings(string) map[string]interface{} {
	return map[string]interface{}{}
}

func TestBrowserConfigurationPersistence(t *testing.T) {
	nodePath := os.Getenv("CASH_UI_NODE_PATH")
	if nodePath == "" {
		t.Skip("set CASH_UI_NODE_PATH to node_modules containing playwright")
	}
	rt := &browserRuntime{&testRuntime{dir: t.TempDir(), mux: http.NewServeMux(), services: map[string]any{"local-http-control": &dashboardSession{valid: true}}}}
	if err := os.WriteFile(rt.ConfigPath(), []byte("modules: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m := &Module{}
	if err := m.Init(rt); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.cancel(); m.engine.Close() })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/cash-register/ports":
			writeJSON(w, 200, []string{"COM4", "COM5"})
		case "/styles.css":
			http.ServeFile(w, r, "../localhttp/ui/styles.css")
		default:
			rt.mux.ServeHTTP(w, r)
		}
	}))
	defer server.Close()
	cmd := exec.Command("node", "testdata/browser-flow.cjs")
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath, "CASH_TEST_URL="+server.URL)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("browser: %v\n%s", err, out)
	} else {
		t.Log(string(out))
	}
	blob, err := os.ReadFile(rt.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Modules struct {
			Cash struct {
				Devices []Device `yaml:"devices"`
			} `yaml:"cash-register"`
		} `yaml:"modules"`
	}
	if err := yaml.Unmarshal(blob, &saved); err != nil {
		t.Fatal(err)
	}
	ds := saved.Modules.Cash.Devices
	sort.Slice(ds, func(i, j int) bool { return ds[i].ID < ds[j].ID })
	if len(ds) != 2 || ds[0].Name != "Recepție" || ds[0].Password != "1234" || !ds[0].Enabled || ds[1].Port != "COM5" {
		b, _ := json.Marshal(ds)
		t.Fatalf("persisted profiles incorrect: %s", b)
	}
	reopened, err := Open(filepath.Join(rt.dir, "reload.db"), ds)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if len(reopened.Configs()) != 2 {
		t.Fatal("profiles missing after reopening")
	}
}

func TestProfileCanBeSavedWithoutOperatorPassword(t *testing.T) {
	d := testDevice()
	d.Enabled = true
	d.Password = ""
	if err := validateDevices([]Device{d}); err != nil {
		t.Fatal(err)
	}
	d.Enabled = true
	if err := validateDevices([]Device{d}); err != nil {
		t.Fatal(err)
	}
}

func TestProfileSavePersistsAndRejectsDuplicatePort(t *testing.T) {
	rt := &browserRuntime{&testRuntime{dir: t.TempDir(), mux: http.NewServeMux(), services: map[string]any{"local-http-control": &dashboardSession{valid: true}}}}
	if err := os.WriteFile(rt.ConfigPath(), []byte("modules: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m := &Module{}
	if err := m.Init(rt); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.cancel(); m.engine.Close() })
	save := func(ds []Device) int {
		b, _ := json.Marshal(ds)
		w := httptest.NewRecorder()
		r := httptest.NewRequest("PUT", "/api/cash-register/devices", bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		rt.mux.ServeHTTP(w, r)
		return w.Code
	}
	d := testDevice()
	d.Enabled = true
	d.Password = ""
	if status := save([]Device{d}); status != 200 {
		t.Fatalf("inactive profile save: %d", status)
	}
	original, err := os.ReadFile(rt.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	d2 := d
	d2.ID = "second"
	d2.Name = "Second"
	if status := save([]Device{d, d2}); status != 400 {
		t.Fatalf("duplicate port allowed: %d", status)
	}
	unchanged, _ := os.ReadFile(rt.ConfigPath())
	if !bytes.Equal(original, unchanged) {
		t.Fatal("rejected save modified persisted configuration")
	}
	var saved struct {
		Modules struct {
			Cash struct {
				Devices []Device `yaml:"devices"`
			} `yaml:"cash-register"`
		} `yaml:"modules"`
	}
	if err := yaml.Unmarshal(original, &saved); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(filepath.Join(rt.dir, "reopen.db"), saved.Modules.Cash.Devices)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if len(reopened.Configs()) != 1 || reopened.Configs()[0].Port != d.Port {
		t.Fatal("profile missing after reload")
	}
}

func TestPasswordPreserveAndExplicitClear(t *testing.T) {
	rt := &browserRuntime{&testRuntime{dir: t.TempDir(), mux: http.NewServeMux(), services: map[string]any{"local-http-control": &dashboardSession{valid: true}}}}
	if err := os.WriteFile(rt.ConfigPath(), []byte("modules: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m := &Module{}
	if err := m.Init(rt); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.cancel(); m.engine.Close() })
	save := func(d Device, clear bool) {
		b, _ := json.Marshal([]struct {
			Device
			Clear bool `json:"clear_password"`
		}{{d, clear}})
		r := httptest.NewRequest("PUT", "/api/cash-register/devices", bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		rt.mux.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("save: %d %s", w.Code, w.Body.String())
		}
	}
	d := daisyDevice()
	d.Password = "1234"
	save(d, false)
	d.Password = ""
	save(d, false)
	if m.engine.Configs()[0].Password != "1234" {
		t.Fatal("blank field erased existing password")
	}
	save(d, true)
	if m.engine.Configs()[0].Password != "" {
		t.Fatal("explicit clear did not remove password")
	}
	raw, _ := os.ReadFile(rt.ConfigPath())
	if bytes.Contains(raw, []byte("1234")) || bytes.Contains(raw, []byte("clear_password")) {
		t.Fatal("password or transient clear flag persisted")
	}
	save(d, false)
	if m.engine.Configs()[0].Password != "" {
		t.Fatal("empty password replaced")
	}
}
