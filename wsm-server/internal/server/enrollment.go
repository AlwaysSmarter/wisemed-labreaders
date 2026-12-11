package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"wisemed-labreaders/serverlast/wsm-server/internal/config"
)

type enrollmentClaims struct {
	BodySHA256 string `json:"body_sha256"`
	jwt.RegisteredClaims
}

// Enrollment authenticates with the tenant's WiseMED API signing secret, but
// uses a dedicated audience and body digest: ordinary API JWTs cannot enroll.
func (s *Server) enrollDevice(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.enrollmentMu.Lock()
	if !time.Now().Before(s.enrollmentWindow.Until) {
		s.enrollmentWindow = loginWindow{Until: time.Now().Add(time.Minute)}
	}
	allowed := s.enrollmentWindow.Count < 60
	s.enrollmentWindow.Count++
	s.enrollmentMu.Unlock()
	if !allowed {
		adminError(w, 429, "enrollment rate limit; retry in one minute")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	if err != nil {
		adminError(w, 400, "invalid enrollment body")
		return
	}
	var in struct {
		ReaderID    string   `json:"reader_id"`
		EquipmentID string   `json:"equipment_id"`
		ClientID    string   `json:"client_id"`
		Scopes      []string `json:"scopes"`
	}
	if json.Unmarshal(raw, &in) != nil || !config.ValidID(in.ReaderID) || !config.ValidID(in.EquipmentID) || in.EquipmentID == "0" {
		adminError(w, 400, "valid reader_id and equipment_id required")
		return
	}
	if in.ClientID == "" {
		in.ClientID = in.ReaderID
	}
	if !config.ValidID(in.ClientID) {
		adminError(w, 400, "invalid client_id")
		return
	}
	if err := config.ValidateDeviceScopes(in.Scopes); err != nil {
		adminError(w, 400, err.Error())
		return
	}
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if len(bearer) > 8192 || bearer == "" {
		adminError(w, 401, "invalid enrollment authorization")
		return
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	c := s.cfg
	if c.Security.DeviceKeysFile == "" {
		adminError(w, 503, "device registry unavailable")
		return
	}
	digest := sha256.Sum256(raw)
	tenantID := ""
	for id, t := range c.Tenants {
		if t.Disabled || len(t.WiseMed.APIKey) < 32 {
			continue
		}
		claims := &enrollmentClaims{}
		token, e := jwt.ParseWithClaims(bearer, claims, func(*jwt.Token) (interface{}, error) { return []byte(t.WiseMed.APIKey), nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithAudience("wsm-enrollment"), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
		if e != nil || !token.Valid || claims.IssuedAt == nil || claims.ExpiresAt == nil || claims.Subject != in.ReaderID || claims.BodySHA256 != hex.EncodeToString(digest[:]) || claims.ExpiresAt.Sub(claims.IssuedAt.Time) <= 0 || claims.ExpiresAt.Sub(claims.IssuedAt.Time) > 5*time.Minute {
			continue
		}
		if tenantID != "" {
			adminError(w, 401, "ambiguous tenant API key")
			return
		}
		tenantID = id
	}
	if tenantID == "" {
		adminError(w, 401, "enrollment JWT invalid; verify WiseMED API key and clock")
		return
	}
	pending := 0
	for id, k := range c.Security.Keys {
		if k.TenantID != tenantID {
			continue
		}
		if k.ClientID == in.ClientID && !config.SharedSIUIClient(in.ReaderID, in.EquipmentID, k.ReaderID, k.EquipmentID) {
			adminError(w, 409, "client_id already registered; use existing key or ask administrator")
			return
		}
		if k.EquipmentID == in.EquipmentID && !config.SharedSIUIEquipment(in.ReaderID, in.ClientID, k.ReaderID, k.ClientID) {
			adminError(w, 409, "equipment already registered; use existing key or ask administrator")
			return
		}
		if c.Security.Keys[id].AccessState() == "pending" {
			pending++
		}
	}
	if pending >= 100 {
		adminError(w, 429, "too many pending registrations; contact administrator")
		return
	}
	secret, e := randomAdminToken()
	if e != nil {
		adminError(w, 500, "cannot generate key")
		return
	}
	suffix, e := randomAdminToken()
	if e != nil {
		adminError(w, 500, "cannot generate identity")
		return
	}
	id := "device-" + suffix
	registry, e := config.ReadRegistry(c.Security.DeviceKeysFile)
	if e != nil {
		adminError(w, 500, "cannot read registry")
		return
	}
	d := config.Device{TenantID: tenantID, ReaderID: in.ReaderID, EquipmentID: in.EquipmentID, ClientID: in.ClientID, Subject: id, Secret: secret, Scopes: &in.Scopes}
	registry.Devices[id] = d
	registry.KeyStates[id] = "pending"
	next := s.persistAccess(w, c, registry)
	if next == nil {
		return
	}
	log.Printf("device enrollment pending tenant=%s equipment=%s key=%s", tenantID, in.EquipmentID, id)
	writeJSON(w, 201, map[string]interface{}{"device": s.deviceView(next, id, d), "secret": secret, "auth_mode": "device_key"})
}

func (s *Server) adminKeyState(w http.ResponseWriter, r *http.Request) {
	c, sess, ok := s.requireAdmin(w, r, true)
	if !ok {
		return
	}
	var in struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	if !decodeAdmin(w, r, &in) {
		return
	}
	if !config.ValidID(in.ID) || (in.State != "active" && in.State != "inactive") {
		adminError(w, 400, "id and active/inactive state required")
		return
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if !s.adminMutationSession(w, r, c) {
		return
	}
	id := ""
	for kid, k := range c.Security.Keys {
		if k.TenantID == sess.TenantID && (kid == in.ID || k.EquipmentID == in.ID) {
			if id != "" && id != kid {
				adminError(w, 409, "ambiguous ID; use exact key ID")
				return
			}
			id = kid
		}
	}
	if id == "" {
		adminError(w, 404, "key not found in current tenant")
		return
	}
	k := c.Security.Keys[id]
	if in.State == "active" && (k.Disabled || k.Secret == "") {
		adminError(w, 409, "enable the key in YAML and reload first")
		return
	}
	registry, e := config.ReadRegistry(c.Security.DeviceKeysFile)
	if e != nil {
		adminError(w, 500, "cannot read registry")
		return
	}
	registry.KeyStates[id] = in.State
	if s.persistAccess(w, c, registry) == nil {
		return
	}
	if in.State == "inactive" {
		s.revokeTenantAccess(sess.TenantID)
	}
	log.Printf("admin key state tenant=%s key=%s state=%s", sess.TenantID, id, in.State)
	writeJSON(w, 200, map[string]string{"key_id": id, "key_state": in.State})
}
