package ecard

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestTimingClocksAndSanitization(t *testing.T) {
	now := time.Now()
	v := newOperationTiming(now, now.Add(-time.Second), true)
	v.sdk = "2.0.0.4"
	v.attempt = "job:1"
	v.host(Reply{Event: "StareAutentificareSchimbata", Data: json.RawMessage(`{"states":["AUTENTIFICAT"]}`)})
	if !v.host(Reply{Event: "sdk_method_finished", Data: json.RawMessage(`{"duration_ms":12,"method":"ComputeHash","phase":"sign_payload","item_index":4,"returned_without_exception":false,"pin":"SECRET","text":"SECRET","token":"SECRET"}`)}) {
		t.Fatal("method event not buffered")
	}
	v.record("worker.sign_roundtrip", "worker_monotonic", 30, true, 0, nil)
	v.record("worker.sign_roundtrip", "worker_monotonic", 10, false, 1, nil)
	v.record("worker.persist_result", "worker_monotonic", 1, true, 0, nil)
	s := v.snapshot()
	if s["queue_ms"] != float64(1000) || s["signature_roundtrip_median_ms"] != float64(20) || s["successful_items"] != 1 {
		t.Fatal(s)
	}
	b, _ := json.Marshal(v.details)
	if strings.Contains(string(b), "SECRET") {
		t.Fatal("sensitive field in timings")
	}
	if v.details[0]["item_index"] != float64(4) {
		t.Fatal(v.details[0])
	}
	if v.stages["2.0.0.4 / host.sdk_method_finished.sign_payload.ComputeHash"].Failed != 1 {
		t.Fatal(s)
	}
	for i := 0; i < 1100; i++ {
		v.record("bounded", "worker_monotonic", 1, true, i, nil)
	}
	if len(v.details) != 1000 || v.dropped == 0 {
		t.Fatal("details unbounded")
	}
}
func TestTimingFailureAndSuccessReports(t *testing.T) {
	for _, ok := range []bool{false, true} {
		m := testModule(t)
		r := testRequest()
		r.Operation = "read"
		id := "timing-job"
		seed(t, m.store, id, r, 0)
		m.queuedAt.Store(id, time.Now())
		m.factory = func(context.Context, string, Settings) (backend, error) {
			return &fakeBackend{open: Reply{OK: ok, Code: "card_changed", Data: json.RawMessage(`{}`)}}, nil
		}
		m.run(context.Background(), id)
		j, _ := m.store.job(id, "owner")
		full, e := m.operationReport("owner", j)
		if e != nil {
			t.Fatal(e)
		}
		if full["timing"] == nil {
			t.Fatal("missing timing", full)
		}
		if compactOperationReport(full)["timing"] == nil {
			t.Fatal("compact discarded timing")
		}
	}
}

func TestTimingSummarySurvivesHistoryRedaction(t *testing.T) {
	v := newOperationTiming(time.Now(), time.Time{}, true)
	v.record("host.sdk_method_finished.ObtineToken", "host_stopwatch", 12, true, -1, nil)
	v.record("worker.browser_pin_wait_and_continuity", "worker_monotonic", 50, true, -1, nil)
	raw, _ := json.Marshal(v.snapshot())
	var summary interface{}
	json.Unmarshal(raw, &summary)
	raw, _ = json.Marshal(cleanHistory(summary))
	if strings.Contains(string(raw), "redacted") {
		t.Fatalf("timing metadata was redacted: %s", raw)
	}
}
