package ws

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type applicationRuntime struct {
	secretRuntime
	application string
	code        string
	label       string
}

func (r applicationRuntime) ReaderID() string { return r.application }

func (r applicationRuntime) Service(name string) (interface{}, bool) {
	if name == "reader-config" {
		return map[string]interface{}{"id": r.application, "analyzer_code": r.code, "label": r.label}, true
	}
	return r.secretRuntime.Service(name)
}

func TestAllApplicationTemplatesKeepTypeSeparateFromClient(t *testing.T) {
	paths, err := filepath.Glob("../../apps/*/deployments/config.install.yaml")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			Reader struct {
				ID   string `yaml:"id"`
				Code string `yaml:"analyzer_code"`
			}
			Modules map[string]map[string]interface{}
		}
		if err = yaml.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		if _, ok := cfg.Modules["wisemed-ws"]; !ok {
			continue
		}
		checked++
		t.Run(filepath.Base(filepath.Dir(filepath.Dir(path))), func(t *testing.T) {
			if !clientIDPattern.MatchString(cfg.Reader.ID) {
				t.Fatalf("invalid application type %q", cfg.Reader.ID)
			}
			m := secretModule(t)
			base := m.rt.(secretRuntime)
			m.settings["client_id"] = "obsolete-wss-override"
			for _, client := range []string{cfg.Reader.Code, "", "station-adi", "station-ana"} {
				m.rt = applicationRuntime{base, cfg.Reader.ID, client, ""}
				expected := client
				if expected == "" {
					expected = cfg.Reader.ID
				}
				token, err := m.accessToken(context.Background(), m.settingsSnapshot(), secretEquipmentAPI{strings.Repeat("d", 40)}, "30")
				if err != nil {
					t.Fatal(err)
				}
				payload, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1])
				if err != nil {
					t.Fatal(err)
				}
				var claims map[string]interface{}
				if err = json.Unmarshal(payload, &claims); err != nil {
					t.Fatal(err)
				}
				if claims["reader_id"] != cfg.Reader.ID || claims["client_id"] != expected || claims["equipment_id"] != "30" {
					t.Fatalf("identity: %s", payload)
				}
				status := m.Status()
				if status["reader_id"] != cfg.Reader.ID || status["client_id"] != expected {
					t.Fatal("status identity mismatch", status)
				}
			}
		})
	}
	if checked < 32 {
		t.Fatalf("expected all WSS applications, checked %d", checked)
	}
	t.Logf("Verified %d application templates", checked)
}

func TestClientIdentityComesOnlyFromAnalyzerCode(t *testing.T) {
	m := secretModule(t)
	m.rt = applicationRuntime{m.rt.(secretRuntime), "siui-bridge", "siui-bridge-local", ""}
	m.settings["client_id"] = "old-override"
	if m.clientID() != "siui-bridge-local" || m.Settings()["client_id"] != "siui-bridge-local" {
		t.Fatal("legacy WSS override used")
	}
	for _, id := range []string{"station-adi", "", "../bad"} {
		if err := m.SaveSettings(map[string]interface{}{"client_id": id}); err == nil {
			t.Fatal("separate identity accepted")
		}
	}
	if err := m.SaveSettings(map[string]interface{}{"client_id": "siui-bridge-local"}); err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"two words", strings.Repeat("a", 129)} {
		m.rt = applicationRuntime{m.rt.(applicationRuntime).secretRuntime, "siui-bridge", code, ""}
		if _, err := m.accessToken(context.Background(), m.settingsSnapshot(), secretEquipmentAPI{strings.Repeat("s", 40)}, "30"); err == nil {
			t.Fatal("invalid analyzer identity accepted")
		}
	}
}

func TestDisplayNameFallback(t *testing.T) {
	for _, tc := range []struct{ label, code, want string }{
		{" Dr. Preda Gabriel ", "B69134", "Dr. Preda Gabriel"},
		{"   ", "B69134", "B69134"},
		{"", "", "siui-bridge"},
	} {
		m := &Module{rt: applicationRuntime{application: "siui-bridge", code: tc.code, label: tc.label}}
		if got := m.displayName(); got != tc.want {
			t.Fatalf("got %q, want %q", got, tc.want)
		}
	}
}
