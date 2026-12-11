package ws

import (
	"context"
	"encoding/pem"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"wisemed-labreaders/readersv3/shared/apibridge"
)

type profileProviderTest struct {
	sync.Mutex
	profiles map[string]map[string]interface{}
	present  map[string]bool
}

func (p *profileProviderTest) CertificateProfiles() map[string]map[string]interface{} {
	p.Lock()
	defer p.Unlock()
	out := map[string]map[string]interface{}{}
	for k, v := range p.profiles {
		out[k] = cloneMap(v)
	}
	return out
}
func (p *profileProviderTest) CertificatePresence() map[string]bool {
	p.Lock()
	defer p.Unlock()
	out := map[string]bool{}
	for k, v := range p.present {
		out[k] = v
	}
	return out
}
func (p *profileProviderTest) SaveCertificateWSS(k string, s map[string]interface{}) error {
	p.Lock()
	defer p.Unlock()
	p.profiles[k] = cloneMap(s)
	return nil
}

type profileRuntimeTest struct {
	secretRuntime
	provider *profileProviderTest
}

func (r profileRuntimeTest) Service(name string) (interface{}, bool) {
	if name == "siui-certificate-profiles" {
		return r.provider, true
	}
	if name == "wisemed-api" {
		return enrollAPI{}, true
	}
	return nil, false
}
func (r profileRuntimeTest) Logf(string, ...interface{}) {}
func TestCertificateClientsKeepKeysAndEditableIdentitiesSeparate(t *testing.T) {
	secret := strings.Repeat("a", 32)
	p := &profileProviderTest{profiles: map[string]map[string]interface{}{"A": {"client_id": "doctor-a", "device_secret": secret, "enabled": false}, "B": {"client_id": "doctor-b", "device_secret": strings.Repeat("b", 32), "enabled": false}}}
	m := &Module{}
	if err := m.Init(profileRuntimeTest{provider: p}); err != nil {
		t.Fatal(err)
	}
	a, err := m.CertificateClient("A")
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.CertificateClient("B")
	if err != nil {
		t.Fatal(err)
	}
	if a == b || a.clientID() == b.clientID() {
		t.Fatal("shared identity")
	}
	if err := a.SaveSettings(map[string]interface{}{"client_id": "new-stamp", "display_name": "Dr. Nitoiu", "device_secret": ""}); err != nil {
		t.Fatal(err)
	}
	if a.clientID() != "new-stamp" || b.clientID() != "doctor-b" || a.settingsSnapshot()["device_secret"] != secret {
		t.Fatal("cross-profile mutation or lost key")
	}
	if a.displayName() != "Dr. Nitoiu" || b.displayName() != "doctor-b" || p.CertificateProfiles()["A"]["display_name"] != "Dr. Nitoiu" {
		t.Fatal("display name was not persisted independently per token")
	}
	if a.Settings()["device_secret"] != nil {
		t.Fatal("secret disclosed")
	}
	// Exercise status concurrently with settings writes: recursive read locks can deadlock with a waiting writer.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			_ = a.Status()
		}
	}()
	for i := 0; i < 100; i++ {
		if err := a.SaveSettings(map[string]interface{}{"enabled": false}); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("status deadlock")
	}
	if got := apibridge.CertificateFrom(certificateContext(context.Background(), "A")); got != "A" {
		t.Fatal(got)
	}
}
func TestCertificateManagerOnlyStartsPresentProfiles(t *testing.T) {
	p := &profileProviderTest{profiles: map[string]map[string]interface{}{"A": {"client_id": "a", "enabled": false}, "B": {"client_id": "b", "enabled": false}}, present: map[string]bool{"A": true}}
	m := &Module{}
	if err := m.Init(profileRuntimeTest{provider: p}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = m.Start(ctx) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("manager did not stop")
		}
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		m.certificates.Lock()
		a, b := m.certificates.items["A"], m.certificates.items["B"]
		ready := a != nil && b != nil && a.cancel != nil && b.cancel == nil
		m.certificates.Unlock()
		if ready {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("presence not applied")
}

func (r profileRuntimeTest) ResolvePath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return r.secretRuntime.ResolvePath(path)
}
func TestTwoCertificateSocketsFollowInsertionAndRemoval(t *testing.T) {
	var mu sync.Mutex
	active := map[string]bool{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var hello Envelope
		if conn.ReadJSON(&hello) != nil {
			return
		}
		id := asString(hello.Payload["client_id"])
		if err := conn.WriteJSON(Envelope{Type: "hello_ack", Payload: map[string]interface{}{"equipment_id": "991", "connection_id": id}}); err != nil {
			return
		}
		mu.Lock()
		active[id] = true
		mu.Unlock()
		defer func() { mu.Lock(); delete(active, id); mu.Unlock() }()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	p := &profileProviderTest{profiles: map[string]map[string]interface{}{}, present: map[string]bool{"A": true, "B": true}}
	for _, key := range []string{"A", "B"} {
		p.profiles[key] = map[string]interface{}{"client_id": key, "enabled": true, "url": "wss" + strings.TrimPrefix(server.URL, "https"), "ca_file": ca, "device_secret": strings.Repeat(key, 32), "tenant_id": "tenant", "key_id": key, "issuer": "issuer"}
	}
	m := &Module{}
	if err := m.Init(profileRuntimeTest{provider: p}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = m.Start(ctx) }()
	defer func() { cancel(); <-done }()
	wait := func(a, b bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			ok := active["A"] == a && active["B"] == b
			mu.Unlock()
			if ok {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("expected sockets A=%t B=%t", a, b)
	}
	wait(true, true)
	p.Lock()
	p.present["A"] = false
	p.Unlock()
	wait(false, true)
	p.Lock()
	p.present["A"] = true
	p.Unlock()
	wait(true, true)
}
