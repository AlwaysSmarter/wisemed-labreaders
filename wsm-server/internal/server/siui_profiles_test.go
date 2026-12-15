package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestSIUICertificateProfilesShareEquipmentWithoutAmbiguousRouting(t *testing.T) {
	h := NewHub()
	for _, id := range []string{"doctor-a", "doctor-b"} {
		c := h.NewConnection(nil, "a", 8)
		c.EquipmentID = "42"
		if !h.Register(c, HelloPayload{ClientType: "siui-bridge", ReaderID: "siui-bridge", ClientID: id}) {
			t.Fatal("distinct profile rejected")
		}
	}
	for _, kind := range []string{"reader", "siui-bridge"} {
		c := h.NewConnection(nil, "a", 8)
		c.EquipmentID = "42"
		if h.Register(c, HelloPayload{ClientType: kind, ReaderID: "siui-bridge", ClientID: "doctor-a"}) {
			t.Fatal("duplicate identity accepted")
		}
	}
	sender := hubClient(h, "a", "browser", "browser", "")
	if n := h.Route(Envelope{Type: "command", Target: &Target{Mode: "equipment", EquipmentID: "42"}}, sender); n != 0 {
		t.Fatal("ambiguous command reached tokens")
	}
	target := h.Snapshot("a")[0]
	if n := h.Route(Envelope{Type: "command", Target: &Target{Mode: "connection", ConnectionID: target.ID}}, sender); n != 1 {
		t.Fatal("explicit target not routed")
	}
}
func TestSIUIProfilesEnrollmentAndStampEditKeepIndependentKeys(t *testing.T) {
	s, c := adminFixture(t, `{"user_type":-1,"token":"LOGIN"}`)
	tenant := c.Tenants["b"]
	tenant.WiseMed.APIKey = strings.Repeat("q", 40)
	c.Tenants["b"] = tenant
	keys := []string{}
	for _, stamp := range []string{"doctor-a", "doctor-b"} {
		body := fmt.Sprintf(`{"reader_id":"siui-bridge","equipment_id":"991","client_id":%q,"scopes":["route:reply"]}`, stamp)
		token := enrollmentToken(t, body, c.Tenants["a"].WiseMed.APIKey, func(c *enrollmentClaims) { c.Subject = "siui-bridge" })
		w := enrollCall(s, body, token)
		if w.Code != 201 {
			t.Fatalf("enroll %d %s", w.Code, w.Body.String())
		}
		var result struct {
			Device struct {
				KeyID string `json:"key_id"`
			} `json:"device"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, result.Device.KeyID)
	}
	cookie, csrf := loginAdmin(t, s, "a")
	secret := s.current().Devices[keys[0]].Secret
	w := adminCall(s, "PATCH", "/admin/api/devices/"+keys[0], `{"client_id":"new-stamp"}`, cookie, csrf)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if s.current().Devices[keys[0]].Secret != secret || s.current().Devices[keys[1]].ClientID != "doctor-b" {
		t.Fatal("edit rotated key or changed other profile")
	}
	if w := adminCall(s, "POST", "/admin/api/devices/key", `{"equipment_id":"991"}`, cookie, csrf); w.Code != 409 {
		t.Fatalf("ambiguous secret reveal: %d %s", w.Code, w.Body.String())
	}
}

func TestMultiCertificateControlTicketRequiresExplicitSelection(t *testing.T) {
	s, c := adminFixture(t, `{"user_type":-1,"token":"LOGIN"}`)
	selected := ""
	for _, id := range []string{"doctor-a", "doctor-b"} {
		conn := s.hub.NewConnection(nil, "a", 8)
		conn.EquipmentID = "42"
		if !s.hub.Register(conn, HelloPayload{ClientType: "siui-bridge", ReaderID: "siui-bridge", ClientID: id}) {
			t.Fatal("register")
		}
		if id == "doctor-b" {
			selected = conn.ID
		}
	}
	parent := claimsFor("a", "browser", "operator")
	parent.Scopes = []string{"api:invoke", "route:command", "api:admin"}
	if _, err := s.issueControlTicket(c, &parent, "42"); err == nil {
		t.Fatal("ambiguous console allowed")
	}
	result, err := s.issueControlTicket(c, &parent, "42", selected)
	if err != nil {
		t.Fatal(err)
	}
	ticket := s.tickets[result["ticket"].(string)]
	if ticket.claims.ControlClientID != "doctor-b" {
		t.Fatal("wrong certificate binding")
	}
}

func TestSIUIStampCanEnrollOnDifferentEquipmentOnly(t *testing.T) {
	for _, clientID := range []string{"legal", "B69134"} {
		t.Run(clientID, func(t *testing.T) {
			s, c := adminFixture(t, `{"user_type":-1,"token":"LOGIN"}`)
			tenant := c.Tenants["b"]
			tenant.WiseMed.APIKey = strings.Repeat("q", 40)
			c.Tenants["b"] = tenant
			for _, tc := range []struct {
				reader, equipment string
				want              int
			}{{"siui-bridge", "991", 201}, {"siui-bridge", "992", 201}, {"siui-bridge", "991", 409}, {"ecard", "993", 409}, {"siui-bridge-history", "994", 409}} {
				body := fmt.Sprintf(`{"reader_id":%q,"equipment_id":%q,"client_id":%q,"scopes":["route:reply"]}`, tc.reader, tc.equipment, clientID)
				token := enrollmentToken(t, body, c.Tenants["a"].WiseMed.APIKey, func(c *enrollmentClaims) { c.Subject = tc.reader })
				w := enrollCall(s, body, token)
				if w.Code != tc.want {
					t.Fatalf("%s/%s: %d %s", tc.reader, tc.equipment, w.Code, w.Body.String())
				}
			}
			// Registry validation must accept the same pair of SIUI keys again on reload.
			if _, err := s.current().WithDevices(s.current().Devices); err != nil {
				t.Fatal(err)
			}
			cookie, csrf := loginAdmin(t, s, "a")
			if w := adminCall(s, "POST", "/admin/api/devices", fmt.Sprintf(`{"reader_id":"siui-bridge","equipment_id":"995","client_id":%q}`, clientID), cookie, csrf); w.Code != 201 {
				t.Fatal(w.Code, w.Body.String())
			}
			if w := adminCall(s, "POST", "/admin/api/devices", fmt.Sprintf(`{"reader_id":"barcodeprinter","equipment_id":"996","client_id":%q}`, clientID), cookie, csrf); w.Code != 409 {
				t.Fatal("non-SIUI duplicate accepted", w.Code)
			}
		})
	}
}
func TestSIUIStampConcurrentConnectionsOnlyAcrossEquipment(t *testing.T) {
	h := NewHub()
	for _, tc := range []struct {
		kind, reader, equipment string
		want                    bool
	}{{"siui-bridge", "siui-bridge", "1", true}, {"siui-bridge", "siui-bridge", "2", true}, {"siui-bridge", "siui-bridge", "2", false}, {"reader", "ecard", "3", false}, {"siui-bridge-history", "siui-bridge-history", "4", false}, {"reader", "siui-bridge", "5", false}} {
		c := h.NewConnection(nil, "a", 8)
		c.EquipmentID = tc.equipment
		if got := h.Register(c, HelloPayload{ClientType: tc.kind, ReaderID: tc.reader, ClientID: "B69134"}); got != tc.want {
			t.Fatalf("%+v: %v", tc, got)
		}
	}
}
