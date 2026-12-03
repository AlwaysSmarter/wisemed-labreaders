package ecard

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

type reusableBackend struct {
	sink       func(Reply)
	actions    []string
	closed     bool
	failResume bool
	failSign   bool
	supported  bool
	parent     context.Context
}

func (f *reusableBackend) SetEventSink(s func(Reply)) { f.sink = s }
func (f *reusableBackend) Close()                     { f.closed = true }
func (f *reusableBackend) Call(_ context.Context, p map[string]interface{}, _ func(string) (string, error)) (Reply, error) {
	action := p["action"].(string)
	f.actions = append(f.actions, action)
	if action == "open" {
		f.sink(Reply{Event: "reader_selected", Data: json.RawMessage(`{"reader":"ACS ACR83U 0"}`)})
	}
	if action == "resume" && f.failResume {
		return Reply{}, errors.New("lost host")
	}
	if action == "sign" {
		if f.failSign {
			return Reply{}, errors.New("lost signature response")
		}
		return Reply{OK: true, Data: json.RawMessage(`"cms"`)}, nil
	}
	return Reply{OK: true, SessionReusable: f.supported, Data: json.RawMessage(`{"cid":"cid"}`)}, nil
}
func sessionModule(t *testing.T) (*Module, *[]*reusableBackend) {
	m := testModule(t)
	m.settings.KeepSession = true
	m.continuity = func(string) (string, error) { return "reader:card:1", nil }
	var hosts []*reusableBackend
	m.factory = func(ctx context.Context, _ string, _ Settings) (backend, error) {
		f := &reusableBackend{supported: true, parent: ctx}
		hosts = append(hosts, f)
		return f, nil
	}
	t.Cleanup(func() { m.closeRetainedSession("test_finished") })
	return m, &hosts
}
func runSessionJob(t *testing.T, m *Module, id string, r Request) {
	t.Helper()
	seed(t, m.store, id, r, 2)
	m.run(context.Background(), id)
}
func TestSessionReusedAcrossBatchesWithoutRestart(t *testing.T) {
	m, hosts := sessionModule(t)
	runSessionJob(t, m, "first", testRequest())
	runSessionJob(t, m, "second", testRequest())
	if len(*hosts) != 1 {
		t.Fatalf("hosts: %d", len(*hosts))
	}
	f := (*hosts)[0]
	if f.closed || f.parent.Err() != nil {
		t.Fatal("retained host killed by job completion")
	}
	if got := f.actions; len(got) != 6 || got[0] != "open" || got[3] != "resume" {
		t.Fatalf("actions %v", got)
	}
	m.emitEvent("", "", "pcsc", "card_removed", nil)
	if !f.closed || m.heldSession != nil {
		t.Fatal("card removal kept session alive")
	}
}
func TestSessionBoundariesCloseOldHost(t *testing.T) {
	for _, name := range []string{"owner", "contract", "certificate", "endpoint", "disabled", "card_counter", "monitor_error", "mutation", "sdk_order"} {
		t.Run(name, func(t *testing.T) {
			m, hosts := sessionModule(t)
			runSessionJob(t, m, "first", testRequest())
			r := testRequest()
			switch name {
			case "owner":
			case "contract":
				r.Contract.Number = "other"
			case "certificate":
				r.Certificate = "mai"
			case "endpoint":
				m.settings.UMHost = "other.example"
			case "disabled":
				m.settings.KeepSession = false
			case "card_counter":
				m.continuity = func(string) (string, error) { return "reader:card:2", nil }
			case "monitor_error":
				m.continuity = func(string) (string, error) { return "", errors.New("offline") }
			case "mutation":
				r.Operation = "write"
			case "sdk_order":
				m.settings.SDKOrder = []string{"2.0.0.3"}
			}
			seed(t, m.store, "second", r, 2)
			if name == "owner" {
				_, _ = m.store.db.Exec(`UPDATE jobs SET owner='other' WHERE id='second'`)
			}
			m.run(context.Background(), "second")
			if len(*hosts) != 2 || !(*hosts)[0].closed {
				t.Fatal("context crossed retained session")
			}
		})
	}
}
func TestSessionFailureNeverReplaysAndOldHostNotRetained(t *testing.T) {
	for _, kind := range []string{"resume", "sign", "old_host"} {
		t.Run(kind, func(t *testing.T) {
			m, hosts := sessionModule(t)
			runSessionJob(t, m, "first", testRequest())
			f := (*hosts)[0]
			switch kind {
			case "resume":
				f.failResume = true
			case "sign":
				f.failSign = true
			case "old_host":
				f.supported = false
			}
			runSessionJob(t, m, "second", testRequest())
			if len(*hosts) != 1 || !f.closed || m.heldSession != nil {
				t.Fatal("failed/unsupported session retained or replayed")
			}
		})
	}
}
func TestIdleContinuityProbeClosesSession(t *testing.T) {
	m, hosts := sessionModule(t)
	runSessionJob(t, m, "first", testRequest())
	m.continuity = func(string) (string, error) { return "new-counter", nil }
	m.checkRetainedSession()
	if !(*hosts)[0].closed || m.heldSession != nil {
		t.Fatal("idle session survived card replacement")
	}
}

func TestRetainedSessionOptionCancelsActiveJobOnRemoval(t *testing.T) {
	m, _ := sessionModule(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.active["active"] = &activeJob{owner: "owner", cancel: cancel}
	m.emitEvent("", "", "pcsc", "card_removed", nil)
	if ctx.Err() == nil {
		t.Fatal("active session survived card removal")
	}
	delete(m.active, "active")
}
