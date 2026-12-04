package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/gorilla/websocket"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"wisemed-labreaders/serverlast/wsm-server/internal/config"
)

func enrollmentToken(t *testing.T, body, secret string, change func(*enrollmentClaims)) string {
	t.Helper()
	hash := sha256.Sum256([]byte(body))
	now := time.Now()
	c := &enrollmentClaims{BodySHA256: hex.EncodeToString(hash[:]), RegisteredClaims: jwt.RegisteredClaims{Audience: jwt.ClaimStrings{"wsm-enrollment"}, Subject: "reader-new", IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(time.Minute))}}
	if change != nil {
		change(c)
	}
	token, e := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(secret))
	if e != nil {
		t.Fatal(e)
	}
	return token
}
func enrollCall(s *Server, body, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://admin.example/api/enrollment", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.routes().ServeHTTP(w, r)
	return w
}
func TestEnrollmentApprovalLifecycle(t *testing.T) {
	s, c := adminFixture(t, `{"user_type":-1,"token":"LOGIN"}`)
	tenant := c.Tenants["b"]
	tenant.WiseMed.APIKey = strings.Repeat("q", 40)
	c.Tenants["b"] = tenant
	body := `{"reader_id":"reader-new","equipment_id":"991","client_id":"client-new","scopes":["route:reply"]}`
	token := enrollmentToken(t, body, c.Tenants["a"].WiseMed.APIKey, nil)
	for _, mutate := range []func(*enrollmentClaims){func(c *enrollmentClaims) { c.Audience = jwt.ClaimStrings{"other"} }, func(c *enrollmentClaims) { c.IssuedAt = jwt.NewNumericDate(time.Now().Add(time.Hour)) }, func(c *enrollmentClaims) { c.BodySHA256 = "bad" }, func(c *enrollmentClaims) { c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute)) }} {
		if w := enrollCall(s, body, enrollmentToken(t, body, c.Tenants["a"].WiseMed.APIKey, mutate)); w.Code != 401 {
			t.Fatalf("invalid JWT accepted: %d", w.Code)
		}
	}
	if w := enrollCall(s, body, enrollmentToken(t, body, strings.Repeat("x", 40), nil)); w.Code != 401 {
		t.Fatal("wrong key accepted")
	}
	w := enrollCall(s, body, token)
	if w.Code != 201 {
		t.Fatalf("enroll %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Device struct {
			KeyID    string `json:"key_id"`
			KeyState string `json:"key_state"`
		} `json:"device"`
		Secret string `json:"secret"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	id := out.Device.KeyID
	if out.Device.KeyState != "pending" || len(out.Secret) < 32 {
		t.Fatal("not pending or weak key")
	}
	if w = enrollCall(s, body, token); w.Code != 409 || strings.Contains(w.Body.String(), out.Secret) {
		t.Fatal("replay overwrote/revealed key")
	}
	cookie, csrf := loginAdmin(t, s, "a")
	other, otherCSRF := loginAdmin(t, s, "b")
	if w = adminCall(s, "GET", "/admin/api/devices", "", cookie, ""); strings.Contains(w.Body.String(), out.Secret) {
		t.Fatal("list secret leak")
	}
	if w = adminCall(s, "POST", "/admin/api/keys/state", `{"id":"991","state":"active"}`, other, otherCSRF); w.Code != 404 {
		t.Fatal("cross tenant activation")
	}
	if w = adminCall(s, "POST", "/admin/api/keys/state", `{"id":"991","state":"active"}`, cookie, "wrong"); w.Code != 403 {
		t.Fatal("missing CSRF validation")
	}
	now := time.Now()
	claims := AuthClaims{TenantID: "a", Role: "reader", ClientID: "client-new", EquipmentID: "991", ReaderID: "reader-new", Scopes: []string{"route:reply"}, RegisteredClaims: jwt.RegisteredClaims{Subject: id, Issuer: c.Tenants["a"].Issuer, Audience: jwt.ClaimStrings{c.Security.Audience}, IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(time.Minute))}}
	auth := func() error {
		tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
		tok.Header["kid"] = id
		raw, _ := tok.SignedString([]byte(out.Secret))
		r := httptest.NewRequest("GET", "/ws", nil)
		r.Header.Set("Authorization", "Bearer "+raw)
		_, err := authenticate(s.current(), r, false)
		return err
	}
	if auth() == nil {
		t.Fatal("pending key authenticated")
	}
	for _, state := range []string{"active", "inactive", "active"} {
		w = adminCall(s, "POST", "/admin/api/keys/state", fmt.Sprintf(`{"id":%q,"state":%q}`, id, state), cookie, csrf)
		if w.Code != 200 {
			t.Fatalf("state %s: %d %s", state, w.Code, w.Body.String())
		}
		if (auth() == nil) != (state == "active") {
			t.Fatal("incorrect auth state", state)
		}
		clone := *s.current()
		if err := clone.RefreshDevices(); err != nil {
			t.Fatal(err)
		}
		if clone.Security.Keys[id].AccessState() != state {
			t.Fatal("state lost on reload")
		}
	}
	claims.ClientID = "other"
	if auth() == nil {
		t.Fatal("client binding not enforced")
	}
	if w = adminCall(s, "POST", "/admin/api/keys/state", fmt.Sprintf(`{"id":%q,"state":"pending"}`, id), cookie, csrf); w.Code != 400 {
		t.Fatal("manual pending accepted")
	}
	registry, err := config.ReadRegistry(c.Security.DeviceKeysFile)
	if err != nil || registry.KeyStates[id] != "active" {
		t.Fatal("state not persisted", err)
	}
}
func TestBrowserKeyStateAndPersistenceFailure(t *testing.T) {
	s, _ := adminFixture(t, `{"user_type":-1,"token":"LOGIN"}`)
	cookie, csrf := loginAdmin(t, s, "a")
	w := adminCall(s, "POST", "/admin/api/browsers", `{"key_id":"web-state","origin":"https://web.example"}`, cookie, csrf)
	if w.Code != 201 {
		t.Fatal(w.Body.String())
	}
	for _, state := range []string{"inactive", "active"} {
		w = adminCall(s, "POST", "/admin/api/keys/state", fmt.Sprintf(`{"id":"web-state","state":%q}`, state), cookie, csrf)
		if w.Code != 200 || s.current().Security.Keys["web-state"].AccessState() != state {
			t.Fatal("browser state", w.Body.String())
		}
	}
	s.current().Security.DeviceKeysFile = "/dev/null/registry.yaml"
	w = adminCall(s, "POST", "/admin/api/keys/state", `{"id":"web-state","state":"inactive"}`, cookie, csrf)
	if w.Code != 500 || s.current().Security.Keys["web-state"].AccessState() != "active" {
		t.Fatal("failed persistence published")
	}
}

func TestInactiveKeyClosesExistingSocket(t *testing.T) {
	s, _ := adminFixture(t, `{"user_type":-1,"token":"LOGIN"}`)
	cookie, csrf := loginAdmin(t, s, "a")
	w := adminCall(s, "POST", "/admin/api/devices", `{"equipment_id":"991","reader_id":"reader-live"}`, cookie, csrf)
	var created struct {
		Device struct {
			KeyID   string `json:"key_id"`
			Subject string `json:"subject"`
		} `json:"device"`
	}
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &created) != nil {
		t.Fatal(w.Body.String())
	}
	server := httptest.NewTLSServer(s.routes())
	defer server.Close()
	dialer := websocket.Dialer{TLSClientConfig: server.Client().Transport.(*http.Transport).TLSClientConfig}
	claims := claimsFor("a", "reader", "reader-live")
	claims.Subject = created.Device.Subject
	claims.EquipmentID = "991"
	claims.Scopes = config.DeviceScopes()
	token := signed(t, s.current(), claims, created.Device.KeyID)
	conn, _, err := dialer.Dial("wss"+strings.TrimPrefix(server.URL, "https")+"/ws", http.Header{"Authorization": []string{"Bearer " + token}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.WriteJSON(Envelope{Type: "hello", Payload: map[string]interface{}{"client_type": "reader", "client_id": "reader-live", "reader_id": "reader-live", "equipment_id": "991"}})
	var ack Envelope
	if err = conn.ReadJSON(&ack); err != nil || ack.Type != "hello_ack" {
		t.Fatal(ack, err)
	}
	w = adminCall(s, "POST", "/admin/api/keys/state", `{"id":"991","state":"inactive"}`, cookie, csrf)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	conn.SetReadDeadline(time.Now().Add(time.Second))
	for {
		if _, _, err = conn.ReadMessage(); err != nil {
			break
		}
	}
	if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal("inactive socket stayed open")
	}
}
