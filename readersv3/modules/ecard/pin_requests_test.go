package ecard

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSharedPINSingleWinnerAndNoJobDisclosure(t *testing.T) {
	m := testModule(t)
	a := &activeJob{owner: "owner", requestID: "request", challenge: "secret-challenge", inputMode: "software", prompt: "PIN", pin: make(chan string, 1)}
	m.active["job"] = a
	get := httptest.NewRecorder()
	m.pinRequests(get, httptest.NewRequest("GET", "/api/ecard/pin-requests", nil), "pin-requests")
	if !strings.Contains(get.Body.String(), "secret-challenge") || strings.Contains(get.Body.String(), "owner") {
		t.Fatal(get.Body.String())
	}
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			m.pinRequests(w, httptest.NewRequest("POST", "/api/ecard/pin-requests/job/pin", strings.NewReader(`{"request_id":"request","challenge":"secret-challenge","value":"1234"}`)), "pin-requests/job/pin")
			codes <- w.Code
		}()
	}
	wg.Wait()
	close(codes)
	sum := 0
	for c := range codes {
		sum += c
	}
	if sum != 609 || len(a.pin) != 1 {
		t.Fatalf("codes=%d submissions=%d", sum, len(a.pin))
	}
	if a.requestID != "" || a.challenge != "" {
		t.Fatal("challenge retained")
	}
	rows, err := m.store.db.Query(`SELECT payload FROM events`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		rows.Scan(&raw)
		var event map[string]interface{}
		m.store.open(raw, "ecard-event:owner", &event)
		b, _ := json.Marshal(event)
		if strings.Contains(string(b), "1234") || strings.Contains(string(b), "secret-challenge") {
			t.Fatal("PIN or challenge persisted")
		}
	}
}

func TestSharedPINBroadcastAtMinimalVerbosity(t *testing.T) {
	m := testModule(t)
	p := &eventPublisher{}
	m.rt = eventRuntime{publisher: p, level: 0}
	m.bus.subscriptions = map[string]eventSubscription{"a": {Owner: "owner", Connection: "a", Hardware: true, Expires: time.Now().Add(time.Minute)}, "b": {Owner: "another", Connection: "b", Hardware: true, Expires: time.Now().Add(time.Minute)}}
	m.emitEvent("owner", "job", "worker", "pin_request_closed", map[string]string{"request_id": "one", "reason": "submitted"})
	if len(p.payloads) != 2 {
		t.Fatal("missing cross-client close", len(p.payloads))
	}
	for _, payload := range p.payloads {
		if payload["operation_report"] != nil || payload["report_path"] != nil {
			t.Fatal("shared event exposes report")
		}
	}
}

func TestKeypadPINCannotBeSubmittedInSoftware(t *testing.T) {
	m := testModule(t)
	a := &activeJob{owner: "owner"}
	m.active["job"] = a
	m.terminalPIN("job", a, "Reader", json.RawMessage(`{"active":true,"keypad":"True"}`))
	if a.inputMode != "keypad" || a.requestID == "" {
		t.Fatal("missing keypad interaction")
	}
	w := httptest.NewRecorder()
	body, _ := json.Marshal(map[string]string{"request_id": a.requestID, "value": "1234"})
	m.pinRequests(w, httptest.NewRequest("POST", "/api/ecard/pin-requests/job/pin", bytes.NewReader(body)), "pin-requests/job/pin")
	if w.Code != 409 {
		t.Fatal(w.Code)
	}
	m.terminalPIN("job", a, "Reader", json.RawMessage(`{"active":false,"keypad":"True"}`))
	if a.requestID != "" {
		t.Fatal("keypad prompt not closed")
	}
}

func TestRemovalCancelsPINAndQueuedWorkButDrainsCurrentSignature(t *testing.T) {
	for _, signing := range []bool{false, true} {
		t.Run(map[bool]string{false: "PIN", true: "signature"}[signing], func(t *testing.T) {
			m := testModule(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			a := &activeJob{owner: "owner", cancel: cancel, signing: signing}
			if !signing {
				a.requestID = "request"
				a.challenge = "challenge"
			}
			m.active["active"] = a
			seed(t, m.store, "queued", testRequest(), 1)
			m.emitEvent("", "", "pcsc", "card_removed", nil)
			if a.requestID != "" || !a.stopAfterItem {
				t.Fatal("interaction survived removal")
			}
			if (ctx.Err() == nil) != signing {
				t.Fatal("incorrect cancellation policy")
			}
			j, err := m.store.job("queued", "owner")
			if err != nil || j.State != "cancelled" {
				t.Fatal(j, err)
			}
		})
	}
}

func TestAutomaticInsertionReadIsClaimedOnce(t *testing.T) {
	m := testModule(t)
	m.insertionEvent.Store(42)
	req := testRequest()
	req.Operation = "read"
	submit := func(owner string, event int64) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]interface{}{"operation_id": uuid.NewString(), "request": req, "auto_read_event": event})
		w := httptest.NewRecorder()
		m.createOperation(w, httptest.NewRequest("POST", "/api/ecard/operations", bytes.NewReader(b)), owner, false)
		return w
	}
	a, b := submit("owner", 42), submit("owner", 42)
	if a.Code != 202 || b.Code != 202 || a.Body.String() != b.Body.String() || len(m.queue) != 1 {
		t.Fatal(a.Body.String(), b.Body.String(), len(m.queue))
	}
	if w := submit("another", 42); w.Code != 200 || !strings.Contains(w.Body.String(), "observed") {
		t.Fatal(w.Body.String())
	}
	if w := submit("owner", 41); w.Code != 409 {
		t.Fatal("stale insertion accepted")
	}
	m.emitEvent("", "", "pcsc", "card_removed", nil)
	if w := submit("owner", 42); w.Code != 409 {
		t.Fatal("removed card accepted")
	}
}

func TestCancellationBeforeSubmissionIsDurableAndNeverQueues(t *testing.T) {
	m := testModule(t)
	id := uuid.NewString()
	req := testRequest()
	submit := func(cancel bool) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]interface{}{"operation_id": id, "request": req, "items": []Item{{ID: "1", Text: "text"}}, "cancel": cancel})
		w := httptest.NewRecorder()
		m.createOperation(w, httptest.NewRequest("POST", "/api/ecard/operations", bytes.NewReader(b)), "owner", false)
		return w
	}
	for _, cancel := range []bool{true, false, true} {
		w := submit(cancel)
		if w.Code != 202 || !strings.Contains(w.Body.String(), "cancelled") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if len(m.queue) != 0 {
		t.Fatal("cancelled operation queued")
	}
	j, err := m.store.job(id, "owner")
	if err != nil {
		t.Fatal(err)
	}
	report, err := m.operationReport("owner", j)
	if err != nil || compactOperationReport(report)["state"] != "cancelled" {
		t.Fatal(report, err)
	}
}

type removalDuringSignatureBackend struct {
	fakeBackend
	module *Module
}

func (b *removalDuringSignatureBackend) Call(ctx context.Context, p map[string]interface{}, pin func(string) (string, error)) (Reply, error) {
	if p["action"] == "sign" {
		b.module.emitEvent("", "", "pcsc", "card_removed", nil)
		if ctx.Err() != nil {
			return Reply{}, ctx.Err()
		}
	}
	return b.fakeBackend.Call(ctx, p, pin)
}
func TestRemovalRetainsInFlightSignatureAndStopsRemainingBatch(t *testing.T) {
	m := testModule(t)
	seed(t, m.store, "job", testRequest(), 3)
	b := &removalDuringSignatureBackend{fakeBackend: fakeBackend{open: Reply{OK: true, Data: json.RawMessage(`{"cid":"cid","cnp":""}`)}}, module: m}
	m.factory = func(context.Context, string, Settings) (backend, error) { return b, nil }
	m.run(context.Background(), "job")
	j, err := m.store.job("job", "owner")
	if err != nil || j.State != "cancelled" || j.Completed != 1 || b.signs != 1 {
		t.Fatalf("job=%+v signs=%d err=%v", j, b.signs, err)
	}
}
