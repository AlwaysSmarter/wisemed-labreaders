package siui

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"runtime"
	"strings"
	"wisemed-labreaders/readersv3/core/config"
	"wisemed-labreaders/readersv3/shared/apibridge"
)

func (s settings) forProfile(p certificateProfile) settings {
	s.PKCS11Module = p.PKCS11Module
	s.Store = p.Store
	s.Thumbprint = p.Thumbprint
	s.Username = p.Username
	s.Licence = p.Licence
	s.BaseURL = p.BaseURL
	s.PEBaseURL = p.PEBaseURL
	s.EInvoiceBaseURL = p.EInvoiceBaseURL
	s.DocMedBaseURL = p.DocMedBaseURL
	s.AllowInvalidServerCertificateDate = p.AllowInvalidServerCertificateDate
	s.AllowRevokedServerCertificate = p.AllowRevokedServerCertificate
	return s
}
func cloneWSS(s map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range s {
		out[k] = v
	}
	return out
}
func (m *Module) CertificateProfiles() map[string]map[string]interface{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]map[string]interface{}{}
	for _, p := range m.cfg.Profiles {
		settings := cloneWSS(p.WSS)
		if strings.TrimSpace(value(settings["display_name"])) == "" {
			settings["display_name"] = p.Owner
		}
		out[profileKey(p.Store, p.Thumbprint)] = settings
	}
	return out
}
func (m *Module) SaveCertificateWSS(key string, settings map[string]interface{}) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.cfg.Profiles {
		if profileKey(p.Store, p.Thumbprint) != key && value(settings["client_id"]) != "" && value(p.WSS["client_id"]) == value(settings["client_id"]) && value(p.WSS["tenant_id"]) == value(settings["tenant_id"]) {
			return errors.New("parafa este deja folosită de alt certificat în acest tenant")
		}
	}
	profiles := append([]certificateProfile(nil), m.cfg.Profiles...)
	found := false
	for i := range profiles {
		if profileKey(profiles[i].Store, profiles[i].Thumbprint) == key {
			profiles[i].WSS = cloneWSS(settings)
			found = true
		}
	}
	if !found {
		return errors.New("unknown certificate profile")
	}
	if err := os.Chmod(m.rt.ConfigPath(), 0600); err != nil {
		return err
	}
	if err := config.Update(m.rt.ConfigPath(), map[string]interface{}{"modules.siui.certificate_profiles": profiles}); err != nil {
		return err
	}
	m.cfg.Profiles = profiles
	return nil
}
func (m *Module) CertificatePresence() map[string]bool {
	m.mu.Lock()
	cfg := m.cfg
	profiles := append([]certificateProfile(nil), cfg.Profiles...)
	m.mu.Unlock()
	out := map[string]bool{}
	enumerated := map[string]bool{}
	for _, p := range profiles {
		selected := cfg.forProfile(p)
		key := selected.Store + ":" + selected.PKCS11Module
		if enumerated[key] {
			continue
		}
		enumerated[key] = true
		certs, err := configuredCertificates(selected)
		if err != nil {
			continue
		}
		for _, c := range certs {
			if c.Valid && c.HasPrivateKey {
				out[profileKey(selected.Store, c.Thumbprint)] = true
			}
		}
	}
	return out
}
func publicProfiles(profiles []certificateProfile) []map[string]interface{} {
	out := []map[string]interface{}{}
	for _, p := range profiles {
		b, _ := json.Marshal(p)
		item := map[string]interface{}{}
		_ = json.Unmarshal(b, &item)
		delete(item, "licence")
		delete(item, "wss")
		item["id"] = profileKey(p.Store, p.Thumbprint)
		item["licence_configured"] = p.Licence != ""
		item["licence_hint"] = licenceHint(p.Licence)
		item["client_id"] = p.WSS["client_id"]
		out = append(out, item)
	}
	return out
}

// Caller holds m.mu. A middleware validates explicit selectors before dispatch.
func (m *Module) requestSettings(r *http.Request) settings {
	key := apibridge.CertificateFrom(r.Context())
	if key == "" {
		key = r.URL.Query().Get("certificate_profile")
	}
	if key != "" {
		for _, p := range m.cfg.Profiles {
			if profileKey(p.Store, p.Thumbprint) == key {
				return m.cfg.forProfile(p)
			}
		}
	}
	return m.cfg
}
func (m *Module) profileHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := apibridge.CertificateFrom(r.Context())
		if key == "" {
			key = r.URL.Query().Get("certificate_profile")
		}
		if key != "" {
			if _, ok := m.CertificateProfiles()[key]; !ok {
				fail(w, 404, "unknown certificate profile")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (m *Module) ActiveCertificate() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.Thumbprint == "" {
		return ""
	}
	return profileKey(m.cfg.Store, m.cfg.Thumbprint)
}
func (m *Module) profilesHTTP(w http.ResponseWriter, r *http.Request, admin bool) {
	if !admin {
		fail(w, 403, "administrator required")
		return
	}
	if r.Method == "GET" {
		m.refreshMissingCertificateMetadata()
		m.mu.Lock()
		profiles := publicProfiles(m.cfg.Profiles)
		m.mu.Unlock()
		respond(w, 200, map[string]any{"ok": true, "profiles": profiles, "platform": runtime.GOOS})
		return
	}
	if r.Method != "POST" {
		fail(w, 405, "method not allowed")
		return
	}
	var in struct {
		Store      string `json:"certificate_store"`
		Thumbprint string `json:"certificate_thumbprint"`
	}
	if err := decode(w, r, &in); err != nil {
		fail(w, 400, err.Error())
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := profileKey(in.Store, in.Thumbprint)
	for _, p := range m.cfg.Profiles {
		if profileKey(p.Store, p.Thumbprint) == key {
			respond(w, 200, map[string]any{"ok": true, "id": key})
			return
		}
	}
	cfg := m.cfg
	cfg.Store = in.Store
	certs, err := configuredCertificates(cfg)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	found := false
	var certificate Certificate
	for _, c := range certs {
		if profileKey(in.Store, c.Thumbprint) == key && c.Valid && c.HasPrivateKey {
			found = true
			certificate = c
		}
	}
	if !found {
		fail(w, 400, "select an available valid certificate")
		return
	}
	p := certificateProfile{Owner: certificate.Owner, SerialNumber: certificate.SerialNumber, PKCS11Module: cfg.PKCS11Module, Store: in.Store, Thumbprint: in.Thumbprint, BaseURL: DefaultBaseURL, PEBaseURL: DefaultPEBaseURL, DocMedBaseURL: DefaultDocMedBaseURL, EInvoiceBaseURL: DefaultBaseURL, WSS: map[string]interface{}{"enabled": false, "url": m.rt.ModuleSettings("wisemed-ws")["url"]}}
	profiles := append(append([]certificateProfile(nil), m.cfg.Profiles...), p)
	if err := os.Chmod(m.rt.ConfigPath(), 0600); err != nil {
		fail(w, 500, "cannot protect configuration")
		return
	}
	if err := config.Update(m.rt.ConfigPath(), map[string]interface{}{"modules.siui.certificate_profiles": profiles}); err != nil {
		fail(w, 500, "cannot save configuration")
		return
	}
	m.cfg.Profiles = profiles
	respond(w, 200, map[string]any{"ok": true, "id": key})
}

// Backfill display metadata for legacy profiles while the certificate is available.
// Once saved, owner and serial remain visible with the USB token removed.
func (m *Module) rememberCertificateMetadata(store string, certs []Certificate) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	profiles := append([]certificateProfile(nil), m.cfg.Profiles...)
	changed := false
	for i := range profiles {
		for _, c := range certs {
			if profileKey(store, c.Thumbprint) == profileKey(profiles[i].Store, profiles[i].Thumbprint) && (profiles[i].Owner != c.Owner || profiles[i].SerialNumber != c.SerialNumber) {
				profiles[i].Owner = c.Owner
				profiles[i].SerialNumber = c.SerialNumber
				changed = true
			}
		}
	}
	if !changed {
		return nil
	}
	if err := os.Chmod(m.rt.ConfigPath(), 0600); err != nil {
		return err
	}
	if err := config.Update(m.rt.ConfigPath(), map[string]interface{}{"modules.siui.certificate_profiles": profiles}); err != nil {
		return err
	}
	m.cfg.Profiles = profiles
	return nil
}
func (m *Module) refreshMissingCertificateMetadata() {
	m.mu.Lock()
	cfg := m.cfg
	profiles := append([]certificateProfile(nil), cfg.Profiles...)
	m.mu.Unlock()
	seen := map[string]bool{}
	for _, p := range profiles {
		if p.Owner != "" && p.SerialNumber != "" {
			continue
		}
		key := p.Store + ":" + p.PKCS11Module
		if seen[key] {
			continue
		}
		seen[key] = true
		if certs, err := configuredCertificates(cfg.forProfile(p)); err == nil {
			_ = m.rememberCertificateMetadata(p.Store, certs)
		}
	}
}
