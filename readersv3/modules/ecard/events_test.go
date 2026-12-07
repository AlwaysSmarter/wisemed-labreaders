package ecard

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEventsOwnershipRedactionAndCursor(t *testing.T) {
	m := testModule(t)
	m.rt = eventRuntime{publisher: &eventPublisher{}, level: 5}
	m.emitEvent("", "", "pcsc", "card_inserted", map[string]string{"reader": "Reader"})
	m.emitEvent("local:a", "job-a", "sdk", "authentication", map[string]string{"token": "secret-token", "pin": "secret-pin", "state": "offline"})
	m.emitEvent("local:b", "job-b", "sdk", "read", map[string]string{"patient": "other-user"})
	fetch := func(path string) map[string]interface{} {
		w := httptest.NewRecorder()
		m.events(w, httptest.NewRequest("GET", path, nil), "local:a")
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		var out map[string]interface{}
		json.Unmarshal(w.Body.Bytes(), &out)
		if strings.Contains(w.Body.String(), "secret-") || strings.Contains(w.Body.String(), "other-user") {
			t.Fatal("event data leaked")
		}
		return out
	}
	out := fetch("/api/ecard/events")
	if len(out["items"].([]interface{})) != 2 {
		t.Fatal(out)
	}
	out = fetch("/api/ecard/events?after=2")
	if len(out["items"].([]interface{})) != 0 {
		t.Fatal(out)
	}
	var raw []byte
	m.store.db.QueryRow(`SELECT payload FROM events WHERE id=2`).Scan(&raw)
	if strings.Contains(string(raw), "offline") {
		t.Fatal("event is not encrypted")
	}
}
func TestEventPayloadBound(t *testing.T) {
	m := testModule(t)
	m.rt = eventRuntime{publisher: &eventPublisher{}, level: 5}
	m.emitEvent("", "", "sdk", "read", strings.Repeat("x", 70000))
	w := httptest.NewRecorder()
	m.events(w, httptest.NewRequest("GET", "/api/ecard/events", nil), "local:a")
	if w.Body.Len() > 1000 || !strings.Contains(w.Body.String(), "exceeds 64 KiB") {
		t.Fatal("event cap failed")
	}
}

func TestEventCategories(t *testing.T) {
	for _, tc := range []struct{ source, kind, want string }{
		{"pcsc", "card_inserted", "pcsc"},
		{"worker", "operation_finished", "operation"},
		{"2.0.0.4", "pin_required", "authentication"},
		{"2.0.0.4", "StareAutentificareSchimbata", "authentication"},
		{"2.0.0.4", "StareComunicatieCuUMSchimbata", "um"},
		{"2.0.0.4", "um_token_request_finished", "um"},
		{"2.0.0.4", "call_started", "sdk"},
	} {
		if got := eventType(tc.source, tc.kind); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.kind, got, tc.want)
		}
	}
}

func TestLiveEventLogFollowsUtilityVerbosityAndAdvancesCursor(t *testing.T) {
	m := testModule(t)
	m.rt = eventRuntime{publisher: &eventPublisher{}, level: 1}
	m.emitEvent("", "", "pcsc", "card_inserted", nil)
	m.emitEvent("local:a", "job", "sdk", "sdk_selected", nil)
	m.emitEvent("local:a", "job", "sdk", "sdk_attempt_finished", nil)
	fetch := func() map[string]interface{} {
		w := httptest.NewRecorder()
		m.events(w, httptest.NewRequest("GET", "/api/ecard/events", nil), "local:a")
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		var out map[string]interface{}
		json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	out := fetch()
	if len(out["items"].([]interface{})) != 1 || out["cursor"] != float64(3) {
		t.Fatal(out)
	}
	m.rt = eventRuntime{publisher: &eventPublisher{}, level: 5}
	out = fetch()
	if len(out["items"].([]interface{})) != 3 {
		t.Fatal(out)
	}
}

func TestVisualStateEventsAreAvailableAtMinimalVerbosity(t *testing.T) {
	for _, kind := range []string{"operation_accepted", "session_state", "StareComunicatieCuUMSchimbata", "StareAutentificareSchimbata", "cnas_offline_token"} {
		if !minimalLiveEvent(map[string]interface{}{"source": "sdk", "event": kind}) {
			t.Fatal("missing visual state:", kind)
		}
	}
	if minimalLiveEvent(map[string]interface{}{"source": "sdk", "event": "sdk_attempt_finished"}) {
		t.Fatal("debug event leaked")
	}
}

func TestEventContractSnapshotAndOwnership(t *testing.T) {
	m := testModule(t)
	m.rt = eventRuntime{publisher: &eventPublisher{}, level: 5}
	first := testRequest()
	first.Contract = Contract{CIF: "7991962", CUI: "7991962", Number: "2046", Date: "2023-06-28", House: "CAS-DJ", ProviderType: "CLN"}
	second := first
	second.Contract.Number = "2047"
	seed(t, m.store, "contract-a", first, 0)
	seed(t, m.store, "contract-b", second, 0)
	m.emitEvent("owner", "contract-a", "worker", "operation_finished", nil)
	m.emitEvent("owner", "contract-b", "worker", "operation_finished", nil)
	m.emitEvent("other", "contract-a", "sdk", "test", nil)
	m.emitEvent("", "", "pcsc", "reader_connected", nil)
	// The event snapshot survives deletion of the source job and a fresh API read.
	if _, err := m.store.db.Exec(`DELETE FROM jobs`); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	m.events(w, httptest.NewRequest("GET", "/api/ecard/events", nil), "owner")
	var out struct {
		Items []struct {
			Contract  *Contract `json:"contract"`
			Operation string    `json:"operation"`
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 3 || out.Items[0].Contract == nil || *out.Items[0].Contract != first.Contract || out.Items[1].Contract == nil || *out.Items[1].Contract != second.Contract || out.Items[0].Operation != "sign" || out.Items[2].Contract != nil {
		t.Fatalf("unexpected snapshots: %s", w.Body.String())
	}
	w = httptest.NewRecorder()
	m.events(w, httptest.NewRequest("GET", "/api/ecard/events", nil), "other")
	if strings.Contains(w.Body.String(), "7991962") {
		t.Fatal("another owner's contract leaked")
	}
}
