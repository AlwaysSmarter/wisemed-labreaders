package ecard

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

// A terminal has one physical PIN interaction. Authenticated terminal users may
// answer it, but this endpoint never grants access to the owner's job/report.
func (m *Module) pinRequests(w http.ResponseWriter, r *http.Request, path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if path == "pin-requests" && r.Method == "GET" {
		items := []map[string]string{}
		for id, a := range m.active {
			if a.requestID != "" {
				items = append(items, map[string]string{"job": id, "request_id": a.requestID, "challenge": a.challenge, "prompt": a.prompt, "mode": a.inputMode, "reader": a.reader})
			}
		}
		respond(w, 200, map[string]interface{}{"items": items})
		return
	}
	parts := strings.Split(path, "/")
	if len(parts) != 3 || r.Method != "POST" || (parts[2] != "pin" && parts[2] != "cancel") {
		fail(w, 405, errors.New("method not allowed"))
		return
	}
	var in struct {
		RequestID string `json:"request_id"`
		Challenge string `json:"challenge"`
		Value     string `json:"value"`
	}
	if err := decode(w, r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	a := m.active[parts[1]]
	if a == nil || a.requestID == "" || in.RequestID != a.requestID {
		fail(w, 409, errors.New("PIN request expired"))
		return
	}
	if parts[2] == "cancel" {
		m.closePINLocked(parts[1], a, "cancelled")
		if a.cancel != nil {
			a.cancel()
		}
		respond(w, 202, map[string]bool{"ok": true})
		return
	}
	if a.inputMode != "software" || a.challenge == "" || a.challenge != in.Challenge {
		fail(w, 409, errors.New("PIN challenge expired"))
		return
	}
	if len(in.Value) < 1 || len(in.Value) > 32 {
		fail(w, 400, errors.New("invalid input length"))
		return
	}
	select {
	case a.pin <- in.Value:
		m.closePINLocked(parts[1], a, "submitted")
		respond(w, 200, map[string]bool{"ok": true})
	default:
		fail(w, 409, errors.New("input already supplied"))
	}
}

// Caller holds m.mu. Closing an interaction is not cancellation of the job.
func (m *Module) closePINLocked(id string, a *activeJob, reason string) {
	requestID := a.requestID
	a.requestID = ""
	a.challenge = ""
	a.prompt = ""
	a.inputMode = ""
	if requestID != "" {
		m.emitEvent(a.owner, id, "worker", "pin_request_closed", map[string]string{"request_id": requestID, "reason": reason, "reader": a.reader})
	}
}

func (m *Module) terminalPIN(id string, a *activeJob, reader string, raw json.RawMessage) {
	var state struct {
		Active bool   `json:"active"`
		Keypad string `json:"keypad"`
	}
	if json.Unmarshal(raw, &state) != nil || !strings.EqualFold(state.Keypad, "true") {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.stopAfterItem {
		return
	}
	if !state.Active {
		if a.inputMode == "keypad" {
			m.closePINLocked(id, a, "terminal_input_finished")
		}
		return
	}
	if a.requestID != "" {
		return
	}
	a.requestID = uuid.NewString()
	a.inputMode = "keypad"
	a.reader = reader
	a.prompt = "Introduceți PIN-ul pe tastatura cititorului."
	m.emitEvent(a.owner, id, "worker", "pin_required", map[string]string{"request_id": a.requestID, "mode": "keypad", "reader": reader, "prompt": a.prompt})
}
