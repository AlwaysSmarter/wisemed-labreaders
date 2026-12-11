package siui

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"wisemed-labreaders/readersv3/core/config"
	"wisemed-labreaders/readersv3/shared/apibridge"
)

func TestCertificateRequestScopeOverridesRemoteSelection(t *testing.T) {
	a := certificateProfile{Store: "CurrentUser", Thumbprint: "AA", Username: "a", Licence: "licence-a", WSS: map[string]interface{}{"device_secret": "secret-a"}}
	b := certificateProfile{Store: "CurrentUser", Thumbprint: "BB", Username: "b", Licence: "licence-b"}
	m := &Module{cfg: settings{Store: "CurrentUser", Thumbprint: "BB", Username: "default", Profiles: []certificateProfile{a, b}}}
	r := httptest.NewRequest("GET", "/api/siui/settings?certificate_profile=CurrentUser:BB", nil)
	r = r.WithContext(apibridge.WithCertificate(r.Context(), "CurrentUser:AA"))
	got := m.requestSettings(r)
	if got.Username != "a" || got.Licence != "licence-a" || got.Thumbprint != "AA" {
		t.Fatal("remote request escaped connection profile")
	}
	out, _ := json.Marshal(publicProfiles(m.cfg.Profiles))
	if strings.Contains(string(out), "licence-a") || strings.Contains(string(out), "secret-a") {
		t.Fatal("secret exposed")
	}
	s := m.cfg.forProfile(a)
	s.Licence = "updated"
	s.saveActiveProfile()
	if s.Profiles[0].WSS["device_secret"] != "secret-a" || s.Profiles[1].Licence != "licence-b" {
		t.Fatal("profile save lost unrelated data")
	}
}

func TestCertificateCLIListsWithoutSecrets(t *testing.T) {
	m, rt := serviceTestModule(t, &operationBackend{t: t})
	m.mu.Lock()
	profiles := append([]certificateProfile(nil), m.cfg.Profiles...)
	m.mu.Unlock()
	if len(profiles) == 0 {
		t.Fatal("missing migrated profile")
	}
	profiles[0].WSS = map[string]interface{}{"client_id": "B69134", "device_secret": "do-not-print"}
	if err := config.Update(rt.path, map[string]interface{}{"modules.siui.certificate_profiles": profiles}); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := ConfigureProfilesCLI(rt.path, "list", "", os.Stdin, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "B69134") || strings.Contains(output.String(), "do-not-print") || strings.Contains(output.String(), profiles[0].Licence) {
		t.Fatal("invalid CLI listing")
	}
}

func TestCertificateDisplayMetadataSurvivesSettingsSaveAndRestart(t *testing.T) {
	m, rt := serviceTestModule(t, &operationBackend{t: t})
	m.mu.Lock()
	p := m.cfg.Profiles[0]
	m.mu.Unlock()
	if err := m.rememberCertificateMetadata(p.Store, []Certificate{{Thumbprint: p.Thumbprint, Owner: "Ana Popescu", SerialNumber: "12AB"}}); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.cfg.saveActiveProfile()
	saved := m.cfg.Profiles[0]
	m.mu.Unlock()
	if saved.Owner != "Ana Popescu" || saved.SerialNumber != "12AB" {
		t.Fatal("display metadata lost during settings save")
	}
	cfg, err := config.Load(rt.path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(cfg.ModuleSettings("siui")["certificate_profiles"])
	if err != nil {
		t.Fatal(err)
	}
	var profiles []certificateProfile
	if err = json.Unmarshal(raw, &profiles); err != nil {
		t.Fatal(err)
	}
	if profiles[0].Owner != "Ana Popescu" || profiles[0].SerialNumber != "12AB" {
		t.Fatal("display metadata not persisted")
	}
}
