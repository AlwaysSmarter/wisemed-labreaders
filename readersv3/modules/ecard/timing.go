package ecard

import (
	"encoding/json"
	"sort"
	"sync"
	"time"
)

// Collect in memory. Persist once at completion, never add a transaction per
// signature/method. Only allowlisted metadata enters timing diagnostics.
type timingStage struct {
	Count  int     `json:"count"`
	Total  float64 `json:"total_ms"`
	Max    float64 `json:"max_ms"`
	Failed int     `json:"failed"`
}
type operationTiming struct {
	mu                                           sync.Mutex
	start                                        time.Time
	accepted                                     time.Time
	attempt, sdk                                 string
	stages                                       map[string]*timingStage
	signatures                                   []float64
	details                                      []map[string]interface{}
	verbose                                      bool
	dropped, successful, pinRequests, umRequests int
	auth, firstSignature                         time.Time
}

func newOperationTiming(start, accepted time.Time, verbose bool) *operationTiming {
	return &operationTiming{start: start, accepted: accepted, verbose: verbose, stages: map[string]*timingStage{}}
}
func milliseconds(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
func (t *operationTiming) record(stage, clock string, duration float64, ok bool, index int, extra map[string]interface{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	stageKey := t.sdk + " / " + stage
	s := t.stages[stageKey]
	if s == nil {
		s = &timingStage{}
		t.stages[stageKey] = s
	}
	s.Count++
	s.Total += duration
	if duration > s.Max {
		s.Max = duration
	}
	if !ok {
		s.Failed++
	}
	if stage == "worker.sign_roundtrip" {
		t.signatures = append(t.signatures, duration)
		if ok && t.firstSignature.IsZero() {
			t.firstSignature = time.Now()
		}
	}
	if stage == "worker.persist_result" && ok {
		t.successful++
	}
	if t.verbose {
		if len(t.details) >= 1000 {
			t.dropped++
			return
		}
		d := map[string]interface{}{"stage": stage, "clock": clock, "duration_ms": duration, "ok": ok, "attempt_id": t.attempt, "sdk": t.sdk, "item_index": index, "observed_utc": time.Now().UTC().Format(time.RFC3339Nano)}
		for k, v := range extra {
			d[k] = v
		}
		t.details = append(t.details, d)
	}
}
func (t *operationTiming) host(r Reply) bool {
	var d map[string]interface{}
	_ = json.Unmarshal(r.Data, &d)
	t.mu.Lock()
	if r.Event == "um_token_request_started" {
		t.umRequests++
	}
	if r.Event == "pin" || r.Event == "pin_terminal_input_changed" && d["method"] != "0" {
		t.pinRequests++
	}
	if r.Event == "StareAutentificareSchimbata" {
		if states, ok := d["states"].([]interface{}); ok {
			for _, state := range states {
				if state == "AUTENTIFICAT" || state == "AUTENTIFICAT_OFFLINE" || state == "AUTENTIFICAT_OFFILINE" {
					if t.auth.IsZero() {
						t.auth = time.Now()
					}
				}
			}
		}
	}
	t.mu.Unlock()
	trace := r.Event == "sdk_method_started" || r.Event == "sdk_method_finished" || r.Event == "host_command_started" || r.Event == "host_command_finished" || r.Event == "cnas_wrapper_call_started" || r.Event == "cnas_wrapper_call_finished" || r.Event == "cnas_wrapper_call_failed" || r.Event == "timing_stage"
	if trace {
		if duration, ok := d["duration_ms"].(float64); ok && (r.Event == "sdk_method_finished" || r.Event == "cnas_wrapper_call_finished" || r.Event == "cnas_wrapper_call_failed" || r.Event == "host_command_finished" || r.Event == "timing_stage") {
			method, _ := d["method"].(string)
			phase, _ := d["phase"].(string)
			extra := map[string]interface{}{}
			for _, k := range []string{"host_session_id", "command_sequence", "elapsed_ms", "utc", "phase", "method", "exception_type", "sdk_code", "item_index", "job_id", "attempt_id", "sdk"} {
				if v, ok := d[k]; ok {
					extra[k] = v
				}
			}
			t.record("host."+r.Event+"."+phase+"."+method, "host_stopwatch", duration, d["returned_without_exception"] != false && r.Event != "cnas_wrapper_call_failed", -1, extra)
		}
	}
	return trace // traced events are flushed together instead of synchronous SQL
}
func (t *operationTiming) snapshot() map[string]interface{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	out := map[string]interface{}{"version": 1, "started_utc": t.start.UTC().Format(time.RFC3339Nano), "worker_ms": milliseconds(now.Sub(t.start)), "stages": timingStages(t.stages), "successful_items": t.successful, "input_observations": t.pinRequests, "um_request_count": t.umRequests, "details_dropped": t.dropped, "input_observability": "Physical OK press is not exposed. Reader input state signals are observations, not verified PIN submission; SDK call intervals may include both waiting and verification.", "um_observability": "Counts token API calls only; internal SDK network exchanges are opaque.", "auth_interval_clock": "worker_monotonic_event_receipt"}
	if !t.accepted.IsZero() {
		out["queue_ms"] = milliseconds(t.start.Sub(t.accepted))
		out["total_ms"] = milliseconds(now.Sub(t.accepted))
	}
	if !t.auth.IsZero() {
		out["authentication_to_finish_ms"] = milliseconds(now.Sub(t.auth))
		if !t.firstSignature.IsZero() {
			out["authentication_to_first_signature_ms"] = milliseconds(t.firstSignature.Sub(t.auth))
		}
	}
	values := append([]float64(nil), t.signatures...)
	sort.Float64s(values)
	if n := len(values); n > 0 {
		median := values[n/2]
		if n%2 == 0 {
			median = (values[n/2-1] + median) / 2
		}
		out["signature_roundtrip_median_ms"] = median
		out["signature_roundtrip_max_ms"] = values[n-1]
		out["signature_calls"] = n
	}
	return out
}

func timingStages(stages map[string]*timingStage) []map[string]interface{} {
	names := make([]string, 0, len(stages))
	for name := range stages {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]map[string]interface{}, 0, len(names))
	for _, name := range names {
		s := stages[name]
		out = append(out, map[string]interface{}{"stage": name, "count": s.Count, "total_ms": s.Total, "max_ms": s.Max, "failed": s.Failed})
	}
	return out
}
