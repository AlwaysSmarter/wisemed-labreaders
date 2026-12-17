package cashregister

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
	"wisemed-labreaders/readersv3/core/module"
	"wisemed-labreaders/readersv3/shared/apibridge"
)

type testRuntime struct {
	dir      string
	mux      *http.ServeMux
	services map[string]any
}

func (r *testRuntime) ConfigPath() string          { return filepath.Join(r.dir, "config.yaml") }
func (r *testRuntime) ConfigDir() string           { return r.dir }
func (r *testRuntime) ReaderID() string            { return "wisemed-cash-register" }
func (r *testRuntime) Logf(string, ...interface{}) {}
func (r *testRuntime) ModuleSettings(string) map[string]interface{} {
	return map[string]interface{}{"devices": []Device{testDevice()}}
}
func (r *testRuntime) ResolvePath(p string) string             { return filepath.Join(r.dir, p) }
func (r *testRuntime) AddMenu(...module.MenuEntry)             {}
func (r *testRuntime) Handle(p string, h http.Handler)         { r.mux.Handle(p, h) }
func (r *testRuntime) Mux() *http.ServeMux                     { return r.mux }
func (r *testRuntime) RegisterService(k string, v interface{}) { r.services[k] = v }
func (r *testRuntime) Service(k string) (interface{}, bool)    { v, ok := r.services[k]; return v, ok }
func TestWSMHTTPParityAndIsolation(t *testing.T) {
	rt := &testRuntime{dir: t.TempDir(), mux: http.NewServeMux(), services: map[string]any{}}
	os.WriteFile(rt.ConfigPath(), []byte("analyzer:\n  protocol: cash-register\nmodules: {}\n"), 0600)
	m := &Module{}
	if err := m.Init(rt); err != nil {
		t.Fatal(err)
	}
	sim := newEmulator()
	m.engine.open = sim.open
	t.Cleanup(func() { m.cancel(); m.tasks.Wait(); m.engine.Close() })
	local := httptest.NewRecorder()
	rt.mux.ServeHTTP(local, httptest.NewRequest("GET", "/api/cash-register/devices", nil))
	if local.Code != 401 {
		t.Fatal("unauthenticated access", local.Code)
	}
	call := func(subject, method, path string, body any, admin bool) apibridge.Response {
		raw, _ := json.Marshal(body)
		out, err := apibridge.Invoke(context.Background(), rt.mux, apibridge.Principal{TenantID: "tenant", Subject: subject, Admin: admin}, apibridge.Request{Method: method, Path: "/api/cash-register/" + path, Body: raw})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := call("operator", "PUT", "devices", []Device{testDevice()}, false)
	if out.Status != 403 {
		t.Fatal("nonadmin changed config", out)
	}
	out = call("operator", "POST", "receipts", testReceipt(), false)
	if out.Status != 202 {
		t.Fatal(out)
	}
	m.tasks.Wait()
	out = call("operator", "GET", "operations/receipt1", nil, false)
	b, _ := json.Marshal(out.Body)
	var op Operation
	json.Unmarshal(b, &op)
	if op.State != "completed" {
		t.Fatal(string(b))
	}
	if out = call("other", "GET", "operations/receipt1", nil, false); out.Status != 404 {
		t.Fatal("owner isolation", out)
	}
	out = call("operator", "POST", "receipts", testReceipt(), false)
	if out.Status != 202 || sim.calls[48] != 1 {
		t.Fatal("duplicate", out, sim.calls)
	}
	out = call("operator", "POST", "operations/receipt1/cancel", map[string]bool{"confirm": true}, false)
	if out.Status != 409 {
		t.Fatal("cancelled closed receipt", out)
	}
	out = call("inspector", "GET", "operations/receipt1?owner=wsm%3Atenant%3Aoperator", nil, true)
	if out.Status != 200 {
		t.Fatal("administrator cannot inspect WSM receipt", out)
	}
	out = call("other", "GET", "operations/receipt1?owner=wsm%3Atenant%3Aoperator", nil, false)
	if out.Status != 403 {
		t.Fatal("owner query bypass", out)
	}
	out = call("operator", "GET", "devices", nil, false)
	b, _ = json.Marshal(out.Body)
	if string(b) == "" {
		t.Fatal("no device status")
	}
}
func TestOtherDeviceCanReserveWhilePrinting(t *testing.T) {
	e, _, _ := newTestEngine(t)
	second := testDevice()
	second.ID = "second"
	second.Name = "Second"
	second.Port = "COM4"
	if err := e.Configure([]Device{testDevice(), second}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	gate, started := make(chan struct{}), make(chan struct{})
	e.open = func(d Device) (*client, error) { close(started); <-gate; return nil, context.Canceled }
	done := make(chan struct{})
	go func() { e.Print(context.Background(), "owner", testReceipt()); close(done) }()
	<-started
	reserved := make(chan error, 1)
	go func() {
		r := testReceipt()
		r.OperationID = "other"
		r.DeviceID = "second"
		_, _, err := e.Reserve("owner", r)
		reserved <- err
	}()
	select {
	case err := <-reserved:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(time.Second):
		t.Error("other register blocked by active serial I/O")
	}
	close(gate)
	<-done
}
