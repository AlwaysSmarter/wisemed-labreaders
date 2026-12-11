package siui

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Every therapeutic method must use the ordinary SIUI Operations/History pipeline.
func TestTreatmentOperationsAndHistoryParity(t *testing.T) {
	m, rt := serviceTestModule(t, &treatmentBackend{})
	for _, op := range treatmentOperations() {
		t.Run(op.Name, func(t *testing.T) {
			registered, ok := findOperation("tratament", op.Name)
			if !ok || registered.Service != "SiuiTreatmentFormWS" {
				t.Fatal("missing Debug/catalog operation")
			}
			payload := map[string]any{"operation_id": "parity-" + op.Name, "parameters": sampleParameters(op)}
			if op.Name == "sendTreatmentForm" {
				delete(payload, "parameters")
				payload["fields"] = json.RawMessage(treatmentTestFields)
			}
			data, _ := json.Marshal(payload)
			req := httptest.NewRequest("POST", "/api/siui/tratament/"+op.Name, strings.NewReader(string(data)))
			req.Header.Set("Authorization", "test-local-session")
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			rt.mux.ServeHTTP(w, req)
			if w.Code != 202 {
				t.Fatal(w.Code, w.Body.String())
			}
			var reply struct {
				Call serviceCall `json:"call"`
			}
			_ = json.Unmarshal(w.Body.Bytes(), &reply)
			var status, owner, params, started, completed string
			for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
				if err := m.db.QueryRow(`SELECT status,owner FROM siui_calls WHERE id=?`, reply.Call.ID).Scan(&status, &owner); err != nil {
					t.Fatal(err)
				}
				if status != "queued" && status != "running" {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if status != "completed" {
				t.Fatal(status)
			}
			w = httptest.NewRecorder()
			m.operationsHTTP(w, httptest.NewRequest("GET", "/", nil), "operations/"+reply.Call.ID, owner, false)
			if w.Code != 200 || !strings.Contains(w.Body.String(), op.Name) {
				t.Fatal("missing Operations entry", w.Body.String())
			}
			var events int
			if err := m.db.QueryRow(`SELECT COUNT(*) FROM siui_operation_events WHERE call_id=?`, reply.Call.ID).Scan(&events); err != nil || events < 3 {
				t.Fatal("missing lifecycle events", events, err)
			}
			if err := m.db.QueryRow(`SELECT parameters,started_at,completed_at FROM siui_history_outbox WHERE call_id=?`, reply.Call.ID).Scan(&params, &started, &completed); err != nil {
				t.Fatal("missing History outbox", err)
			}
			if started == "" || completed == "" {
				t.Fatal("missing History timestamps")
			}
			rec, err := m.prepareHistory(context.Background(), reply.Call.ID, params, "", started, completed)
			if err != nil {
				t.Fatal(err)
			}
			if len(rec.Artifacts) == 0 {
				t.Fatal("missing History artifacts")
			}
			if op.Name == "sendTreatmentForm" {
				found := false
				for _, a := range rec.Artifacts {
					if a.Name == "request-xmlForm" {
						found = true
					}
				}
				if !found {
					t.Fatal("missing original therapeutic XML", rec)
				}
			} else {
				found := false
				for _, a := range rec.Artifacts {
					if strings.HasSuffix(a.Filename, ".pdf") {
						found = true
					}
				}
				if !found {
					t.Fatal("missing original therapeutic PDF", rec)
				}
			}
		})
	}
}
