package server

import (
	"fmt"
	"github.com/gorilla/websocket"
	"net/http"
	"strings"
	"testing"
	"time"

	"wisemed-labreaders/serverlast/wsm-server/internal/config"
)

func TestApplicationTypeSharedButClientAndEquipmentUnique(t *testing.T) {
	h := NewHub()
	register := func(tenant, client, equipment, kind string) bool {
		c := h.NewConnection(nil, tenant, 8)
		c.EquipmentID = equipment
		return h.Register(c, HelloPayload{ClientType: kind, ClientID: client, ReaderID: "siui-bridge"})
	}
	if !register("a", "adi", "30", "siui-bridge") || !register("a", "ana", "31", "siui-bridge") {
		t.Fatal("shared application type rejected")
	}
	if register("a", "adi", "32", "reader") || register("a", "other", "30", "reader") {
		t.Fatal("duplicate identity accepted")
	}
	if !register("b", "adi", "30", "siui-bridge") {
		t.Fatal("tenant isolation")
	}
	sender := hubClient(h, "a", "browser", "browser", "")
	if n := h.Route(Envelope{Target: &Target{Mode: "reader", ReaderID: "siui-bridge"}}, sender); n != 2 {
		t.Fatalf("application group recipients %d", n)
	}
	if n := h.Route(Envelope{Target: &Target{Mode: "equipment", EquipmentID: "30"}}, sender); n != 1 {
		t.Fatalf("equipment recipients %d", n)
	}
}

func TestApplicationGroupRequiresBroadcastForAllRoles(t *testing.T) {
	for _, role := range []string{"reader", "service", "browser"} {
		for _, name := range []string{"api.request", "device.ping"} {
			c := claimsFor("a", role, "caller")
			c.Scopes = []string{"route:command", "api:invoke", "devices:debug"}
			msg := Envelope{Type: "command", RequestID: "test", Target: &Target{Mode: "reader", ReaderID: "siui-bridge"}, Payload: map[string]interface{}{"command": name}}
			if authorizeMessage(&c, msg) == nil {
				t.Fatalf("%s %s bypassed broadcast permission", role, name)
			}
			c.Scopes = append(c.Scopes, "route:broadcast")
			if err := authorizeMessage(&c, msg); err != nil {
				t.Fatalf("authorized group rejected: %v", err)
			}
		}
	}
}

func TestClientKeyCreationDefaultsUniquenessAndEditing(t *testing.T) {
	s, c := adminFixture(t, `{"user_type":-1,"token":"LOGIN"}`)
	tenant := c.Tenants["b"]
	tenant.WiseMed.APIKey = strings.Repeat("q", 40)
	c.Tenants["b"] = tenant
	a, csrf := loginAdmin(t, s, "a")
	b, csrfB := loginAdmin(t, s, "b")
	call := func(body string, want int) {
		t.Helper()
		w := adminCall(s, "POST", "/admin/api/devices", body, a, csrf)
		if w.Code != want {
			t.Fatalf("create %d: %s", w.Code, w.Body.String())
		}
	}
	call(`{"equipment_id":"30"}`, 400)
	call(`{"equipment_id":"30","reader_id":"ecard"}`, 201)
	call(`{"equipment_id":"31","reader_id":"ecard"}`, 409)
	call(`{"equipment_id":"31","reader_id":"ecard","client_id":"adi"}`, 201)
	call(`{"equipment_id":"32","reader_id":"siui-bridge","client_id":"adi"}`, 409)
	var keyID, secret string
	for id, d := range s.current().Devices {
		if d.EquipmentID == "31" {
			keyID = id
			secret = d.Secret
		}
	}
	path := "/admin/api/devices/" + keyID
	if w := adminCall(s, "PATCH", path, `{"client_id":"ecard"}`, a, csrf); w.Code != 409 {
		t.Fatal("duplicate edit accepted", w.Code)
	}
	if w := adminCall(s, "PATCH", path, `{"client_id":"adi-new"}`, a, csrf); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	registry, err := config.ReadDevices(c.Security.DeviceKeysFile)
	if err != nil || registry[keyID].ClientID != "adi-new" || registry[keyID].Secret != secret {
		t.Fatal("edit not durable or rotated key", err)
	}
	if w := adminCall(s, "POST", "/admin/api/devices", `{"equipment_id":"30","reader_id":"ecard"}`, b, csrfB); w.Code != 201 {
		t.Fatal("cross-tenant client rejected", w.Code)
	}
	// Inactive and pending keys still reserve client identities across both creation APIs.
	if w := adminCall(s, "POST", "/admin/api/keys/state", `{"id":"31","state":"inactive"}`, a, csrf); w.Code != 200 {
		t.Fatal(w.Code)
	}
	call(`{"equipment_id":"32","reader_id":"ecard","client_id":"adi-new"}`, 409)
	for i, client := range []string{"adi-new", "pending-client", "pending-client"} {
		body := fmt.Sprintf(`{"reader_id":"reader-new","equipment_id":"%d","client_id":%q,"scopes":["route:reply"]}`, 100+i, client)
		want := 409
		if i == 1 {
			want = 201
		}
		w := enrollCall(s, body, enrollmentToken(t, body, c.Tenants["a"].WiseMed.APIKey, nil))
		if w.Code != want {
			t.Fatalf("enroll %d: %s", w.Code, w.Body.String())
		}
	}
	call(`{"equipment_id":"200","reader_id":"ecard","client_id":"pending-client"}`, 409)
	// The persisted binding is enforced against JWT client_id.
	k := s.current().Security.Keys[keyID]
	claims := claimsFor("a", "reader", "ecard")
	claims.Subject = k.Subject
	claims.EquipmentID = "31"
	claims.Scopes = k.Scopes
	claims.ClientID = "wrong"
	// Reactivate before verifying authentication identity.
	adminCall(s, "POST", "/admin/api/keys/state", `{"id":"31","state":"active"}`, a, csrf)
	if _, err := authenticate(s.current(), authRequest(signed(t, s.current(), claims, keyID)), true); err == nil {
		t.Fatal("wrong JWT client accepted")
	}
	claims.ClientID = "adi-new"
	if _, err := authenticate(s.current(), authRequest(signed(t, s.current(), claims, keyID)), true); err != nil {
		t.Fatal(err)
	}
}

func TestWSSSharedApplicationTypeAndDuplicateClient(t *testing.T) {
	f := newFixture(t)
	connect := func(client, equipment string, accept bool) *websocket.Conn {
		t.Helper()
		c := claimsFor("a", "reader", client)
		c.ReaderID = "wisemed-pias-ecard"
		c.EquipmentID = equipment
		ws, _, err := f.dialer.Dial("wss"+strings.TrimPrefix(f.http.URL, "https")+"/ws", http.Header{"Authorization": []string{"Bearer " + signed(t, f.cfg, c, "a-key")}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ws.Close() })
		send(t, ws, Envelope{Type: "hello", Payload: map[string]interface{}{"client_type": "reader", "client_id": client, "reader_id": c.ReaderID, "equipment_id": equipment}})
		if accept {
			readType(t, ws, "hello_ack")
		} else {
			ws.SetReadDeadline(time.Now().Add(time.Second))
			var message Envelope
			if err := ws.ReadJSON(&message); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
				t.Fatalf("duplicate not rejected with policy close: %v", err)
			}
		}
		return ws
	}
	one := connect("station-27", "27", true)
	two := connect("station-adi", "30", true)
	connect("station-adi", "31", false)
	connect("station-other", "30", false)
	browser, _ := f.connect(t, "a", "browser", "operator")
	send(t, browser, command("group", &Target{Mode: "reader", ReaderID: "wisemed-pias-ecard"}))
	for _, ws := range []*websocket.Conn{one, two} {
		if m := readType(t, ws, "command"); m.RequestID != "group" {
			t.Fatal("wrong group command")
		}
	}
	if m := readType(t, browser, "command_ack"); m.Payload["recipients"] != float64(2) {
		t.Fatal("wrong recipient count", m.Payload)
	}
}

func TestConcurrentCreationCannotReserveSameClientTwice(t *testing.T) {
	s, c := adminFixture(t, `{"user_type":-1,"token":"LOGIN"}`)
	cookie, csrf := loginAdmin(t, s, "a")
	start := make(chan struct{})
	results := make(chan int, 2)
	for i := range 2 {
		go func(i int) {
			<-start
			w := adminCall(s, "POST", "/admin/api/devices", fmt.Sprintf(`{"equipment_id":"%d","reader_id":"ecard","client_id":"same-client"}`, 30+i), cookie, csrf)
			results <- w.Code
		}(i)
	}
	close(start)
	counts := map[int]int{}
	for range 2 {
		counts[<-results]++
	}
	if counts[201] != 1 || counts[409] != 1 {
		t.Fatal("concurrent duplicate creation", counts)
	}
	persisted, err := config.ReadDevices(c.Security.DeviceKeysFile)
	if err != nil || len(persisted) != 1 {
		t.Fatal("duplicate persisted", err)
	}
}

func TestDisplayNamesAndDiscoveryFilters(t *testing.T) {
	h := NewHub()
	for _, tc := range []struct{ tenant, client, reader, name, want string }{
		{"a", "one", "siui-bridge", " Dr. Preda ", "Dr. Preda"},
		{"a", "two", "siui-bridge", "", "two"},
		{"a", "", "legacy", "", "legacy"},
		{"b", "one", "siui-bridge", "Other tenant", "Other tenant"},
	} {
		c := h.NewConnection(nil, tc.tenant, 8)
		if !h.Register(c, HelloPayload{ClientType: "reader", ClientID: tc.client, ReaderID: tc.reader, DisplayName: tc.name}) {
			t.Fatal("register")
		}
		if c.DisplayName != tc.want {
			t.Fatalf("display name %q", c.DisplayName)
		}
	}
	all := h.Snapshot("a")
	if len(filterConnections(all, "", "", "siui-bridge")) != 2 {
		t.Fatal("shared reader type")
	}
	got := filterConnections(all, "reader", "one", "siui-bridge")
	if len(got) != 1 || got[0].DisplayName != "Dr. Preda" {
		t.Fatal("combined filters", got)
	}
	if len(filterConnections(all, "", "one", "other")) != 0 {
		t.Fatal("filters must intersect")
	}
	c := claimsFor("a", "reader", "one")
	if validateHelloAgainstClaims(HelloPayload{DisplayName: strings.Repeat("x", 257)}, &c) == nil {
		t.Fatal("unbounded display name")
	}
}

func TestDeletedClientKeyCanBeCreatedAgain(t *testing.T) {
	s, _ := adminFixture(t, `{"user_type":-1,"token":"LOGIN"}`)
	cookie, csrf := loginAdmin(t, s, "a")
	body := `{"equipment_id":"50","reader_id":"siui-bridge","client_id":"B69134"}`
	if w := adminCall(s, "POST", "/admin/api/devices", body, cookie, csrf); w.Code != 201 {
		t.Fatal(w.Code)
	}
	if w := adminCall(s, "POST", "/admin/api/devices", body, cookie, csrf); w.Code != 409 {
		t.Fatal(w.Code)
	}
	var key string
	for id, d := range s.current().Devices {
		if d.ClientID == "B69134" {
			key = id
		}
	}
	if w := adminCall(s, "DELETE", "/admin/api/devices/"+key, "", cookie, csrf); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := adminCall(s, "POST", "/admin/api/devices", body, cookie, csrf); w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestWebSocketDiscoveryFilters(t *testing.T) {
	f := newFixture(t)
	_, _ = f.connect(t, "a", "reader", "station-one")
	_, _ = f.connect(t, "a", "reader", "station-two")
	_, _ = f.connect(t, "b", "reader", "station-one")
	browser, _ := f.connect(t, "a", "browser", "operator")
	send(t, browser, Envelope{Type: "list_connections", RequestID: "filter", Payload: map[string]interface{}{"client_id": "station-one"}})
	reply := readType(t, browser, "connections")
	list := reply.Payload["connections"].([]interface{})
	if len(list) != 1 {
		t.Fatal(list)
	}
	c := list[0].(map[string]interface{})
	if c["tenant_id"] != "a" || c["display_name"] != "station-one" {
		t.Fatal(c)
	}
	send(t, browser, Envelope{Type: "list_connections", RequestID: "none", Payload: map[string]interface{}{"client_id": "station-one", "reader_id": "missing"}})
	if got := readType(t, browser, "connections").Payload["connections"].([]interface{}); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestWSSBrowserTabsShareCredentials(t *testing.T) {
	for _, equipment := range []string{"", "shared-equipment"} {
		t.Run("equipment="+equipment, func(t *testing.T) {
			f := newFixture(t)
			claims := claimsFor("a", "browser", "shared-browser")
			claims.EquipmentID = equipment
			token := signed(t, f.cfg, claims, "a-key")
			tabs := make([]*websocket.Conn, 0, 10)
			ids := make(map[string]bool)
			for range 10 {
				ws, _, err := f.dialer.Dial("wss"+strings.TrimPrefix(f.http.URL, "https")+"/ws", http.Header{"Authorization": []string{"Bearer " + token}})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { ws.Close() })
				send(t, ws, Envelope{Type: "hello", Payload: map[string]interface{}{"client_type": "browser", "client_id": claims.ClientID, "equipment_id": equipment}})
				id := readType(t, ws, "hello_ack").Payload["connection_id"].(string)
				if ids[id] {
					t.Fatal("tabs share connection ID")
				}
				ids[id] = true
				tabs = append(tabs, ws)
			}
			// Every tab remains usable after all ten have connected.
			for _, ws := range tabs {
				send(t, ws, Envelope{Type: "list_connections", RequestID: "tabs"})
				if got := readType(t, ws, "connections").Payload["connections"].([]interface{}); len(got) != 10 {
					t.Fatalf("got %d tabs", len(got))
				}
			}
		})
	}
}

func TestBrowserDoesNotReserveDeviceIdentity(t *testing.T) {
	for _, browserFirst := range []bool{false, true} {
		h := NewHub()
		kinds := []string{"reader", "browser", "browser"}
		if browserFirst {
			kinds = []string{"browser", "browser", "reader"}
		}
		for _, kind := range kinds {
			c := h.NewConnection(nil, "a", 8)
			c.EquipmentID = "shared"
			if !h.Register(c, HelloPayload{ClientType: kind, ClientID: "shared"}) {
				t.Fatalf("rejected %s, browserFirst=%t", kind, browserFirst)
			}
		}
		for _, kind := range []string{"reader", "service"} {
			c := h.NewConnection(nil, "a", 8)
			c.EquipmentID = "shared"
			if h.Register(c, HelloPayload{ClientType: kind, ClientID: "shared"}) {
				t.Fatalf("accepted duplicate %s", kind)
			}
		}
	}
}
