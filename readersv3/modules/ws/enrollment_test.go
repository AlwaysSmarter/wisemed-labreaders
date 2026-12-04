package ws

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type enrollAPI struct{}

func (enrollAPI) Settings() map[string]string {
	return map[string]string{"echipament_id": "991", "cfg_wisemed_key": strings.Repeat("a", 40)}
}
func (enrollAPI) EnsureEquipmentInitialized() (map[string]interface{}, error) { return nil, nil }

type enrollRuntime struct {
	secretRuntime
	code string
}

func (r enrollRuntime) ResolvePath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return r.secretRuntime.ResolvePath(path)
}
func (r enrollRuntime) Service(name string) (interface{}, bool) {
	if name == "reader-config" {
		return map[string]interface{}{"analyzer_code": r.code}, true
	}
	if name == "wisemed-api" {
		return enrollAPI{}, true
	}
	return nil, false
}
func TestRegisterDevicePersistsPendingCredentials(t *testing.T) {
	secret := strings.Repeat("new-secret-", 4)
	reject := false
	expectedClient := "reader-test"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/enrollment" || r.Method != "POST" {
			t.Error("wrong route")
		}
		raw, _ := io.ReadAll(r.Body)
		parts := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
		if len(parts) != 3 {
			t.Fatal("missing JWT")
		}
		mac := hmac.New(sha256.New, []byte(strings.Repeat("a", 40)))
		mac.Write([]byte(parts[0] + "." + parts[1]))
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		if !hmac.Equal(mac.Sum(nil), sig) {
			t.Error("wrong signing key")
		}
		claimBytes, _ := base64.RawURLEncoding.DecodeString(parts[1])
		var claims map[string]interface{}
		json.Unmarshal(claimBytes, &claims)
		digest := sha256.Sum256(raw)
		if claims["aud"] != "wsm-enrollment" || claims["body_sha256"] != hex.EncodeToString(digest[:]) {
			t.Error("missing audience/body binding")
		}
		var body map[string]interface{}
		json.Unmarshal(raw, &body)
		if body["client_id"] != expectedClient || body["reader_id"] != "reader-test" || claims["sub"] != "reader-test" || body["equipment_id"] != "991" {
			t.Error("identity fallback", body)
		}
		if reject {
			w.WriteHeader(409)
			io.WriteString(w, `{"error":"already registered"}`)
			return
		}
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(map[string]interface{}{"device": map[string]interface{}{"tenant_id": "clinic", "key_id": "device-991", "subject": "device-991", "issuer": "issuer", "audience": "wsm-server", "client_id": expectedClient, "key_state": "pending", "scopes": []string{"route:reply"}}, "secret": secret})
	}))
	defer server.Close()
	m := secretModule(t)
	rt := m.rt.(secretRuntime)
	m.rt = enrollRuntime{secretRuntime: rt}
	ca := filepath.Join(filepath.Dir(rt.path), "ca.pem")
	os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600)
	m.settings["url"] = "wss" + strings.TrimPrefix(server.URL, "https") + "/ws"
	m.settings["ca_file"] = "ca.pem"
	m.settings["scopes"] = "route:reply"
	result, err := m.RegisterDevice(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(result)
	public, _ := json.Marshal(m.Settings())
	if strings.Contains(string(data), secret) || strings.Contains(string(public), secret) {
		t.Fatal("secret exposed")
	}
	persisted, _ := os.ReadFile(rt.path)
	if !strings.Contains(string(persisted), secret) || m.Settings()["client_id"] != "reader-test" {
		t.Fatal("credentials not persisted")
	}
	expectedClient = "station-adi"
	m.rt = enrollRuntime{secretRuntime: rt, code: expectedClient}
	if _, err = m.RegisterDevice(context.Background()); err != nil {
		t.Fatal(err)
	}
	persisted, _ = os.ReadFile(rt.path)
	reject = true
	if _, err = m.RegisterDevice(context.Background()); err == nil {
		t.Fatal("duplicate accepted")
	}
	after, _ := os.ReadFile(rt.path)
	if string(after) != string(persisted) {
		t.Fatal("failed enrollment changed config")
	}
}
