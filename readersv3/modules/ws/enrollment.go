package ws

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// RegisterDevice requests a pending key. Secrets stay on the local backend and
// are persisted via the same write-only settings path as manually entered keys.
func (m *Module) RegisterDevice(ctx context.Context) (map[string]interface{}, error) {
	if err := m.validateIdentity(); err != nil {
		return nil, err
	}
	settings := m.settingsSnapshot()
	u, e := url.Parse(strings.TrimSpace(asString(settings["url"])))
	if e != nil || u.Scheme != "wss" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("Configurați adresa wss:// a serverului WSM.")
	}
	svc, ok := m.rt.Service("wisemed-api")
	if !ok {
		return nil, errors.New("WiseMED API indisponibil")
	}
	api, ok := svc.(equipmentAPI)
	if !ok {
		return nil, errors.New("Inițializare WiseMED indisponibilă")
	}
	if _, e = api.EnsureEquipmentInitialized(); e != nil {
		return nil, e
	}
	apiSettings := api.Settings()
	equipment := strings.TrimSpace(apiSettings["echipament_id"])
	secret := strings.TrimSpace(apiSettings["cfg_wisemed_key"])
	if equipment == "" || equipment == "0" || len(secret) < 32 {
		return nil, errors.New("Inițializați echipamentul și configurați cheia API WiseMED.")
	}
	scopes := strings.FieldsFunc(asString(settings["scopes"]), func(r rune) bool { return r == ',' || r == ' ' })
	if len(scopes) == 0 {
		return nil, errors.New("Selectați permisiunile WSS înainte de înregistrare.")
	}
	raw, _ := json.Marshal(map[string]interface{}{"reader_id": m.rt.ReaderID(), "equipment_id": equipment, "client_id": m.clientID(), "scopes": scopes})
	digest := sha256.Sum256(raw)
	now := time.Now()
	claims, _ := json.Marshal(map[string]interface{}{"aud": "wsm-enrollment", "sub": m.rt.ReaderID(), "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "body_sha256": hex.EncodeToString(digest[:])})
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	unsigned := header + "." + base64.RawURLEncoding.EncodeToString(claims)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(unsigned))
	token := unsigned + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	u.Scheme = "https"
	u.Path = "/api/enrollment"
	u.RawPath = ""
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if file := strings.TrimSpace(asString(settings["ca_file"])); file != "" {
		data, err := os.ReadFile(m.rt.ResolvePath(file))
		if err != nil {
			return nil, errors.New("Nu pot citi CA WSM")
		}
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(data) {
			return nil, errors.New("CA WSM invalid")
		}
		tlsConfig.RootCAs = roots
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequestWithContext(ctx, "POST", u.String(), bytes.NewReader(raw))
	if e != nil {
		return nil, e
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, e := client.Do(req)
	if e != nil {
		return nil, errors.New("Înregistrarea WSM nu a putut contacta serverul.")
	}
	defer resp.Body.Close()
	var result struct {
		Device struct {
			TenantID string   `json:"tenant_id"`
			KeyID    string   `json:"key_id"`
			Issuer   string   `json:"issuer"`
			Audience string   `json:"audience"`
			Subject  string   `json:"subject"`
			ClientID string   `json:"client_id"`
			KeyState string   `json:"key_state"`
			Scopes   []string `json:"scopes"`
		} `json:"device"`
		Secret string `json:"secret"`
		Error  string `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 32768)).Decode(&result) != nil {
		return nil, errors.New("Răspuns WSM invalid")
	}
	if resp.StatusCode != 201 {
		if result.Error != "" {
			return nil, errors.New(result.Error)
		}
		return nil, errors.New("Înregistrare WSM refuzată")
	}
	d := result.Device
	if d.ClientID != m.clientID() {
		return nil, errors.New("Client ID din răspunsul WSM nu corespunde Codului analizorului; cheia nu a fost salvată.")
	}
	if d.KeyState != "pending" || d.TenantID == "" || d.KeyID == "" || d.Subject == "" || d.Issuer == "" || d.Audience == "" || len(result.Secret) < 32 {
		return nil, errors.New("Date WSM incomplete")
	}
	if e = m.SaveSettings(map[string]interface{}{"auth_mode": "device_key", "tenant_id": d.TenantID, "key_id": d.KeyID, "issuer": d.Issuer, "audience": d.Audience, "subject": d.Subject, "device_secret": result.Secret, "secret_file": "", "scopes": strings.Join(d.Scopes, ",")}); e != nil {
		return nil, errors.New("Cheia este pending în WSM, dar salvarea locală a eșuat. Recuperați cheia din consola WSM cu key <equipment-id>.")
	}
	return map[string]interface{}{"key_state": "pending", "key_id": d.KeyID, "equipment_id": equipment}, nil
}
