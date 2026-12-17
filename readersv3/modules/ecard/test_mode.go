package ecard

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

type testCard struct {
	CNP    string `json:"cnp"`
	CID    string `json:"cid"`
	Number string `json:"card_number"`
}

func (m *Module) isSuperadmin(r *http.Request) bool {
	guard, ok := m.guard.(interface{ SessionSuperadmin(*http.Request) bool })
	return ok && guard.SessionSuperadmin(r)
}

func (m *Module) simulateCardInsert(w http.ResponseWriter, r *http.Request) {
	var card testCard
	if err := decode(w, r, &card); err != nil {
		fail(w, 400, err)
		return
	}
	if strings.TrimSpace(card.CNP) == "" || strings.TrimSpace(card.CID) == "" || strings.TrimSpace(card.Number) == "" || len(card.CNP) > 128 || len(card.CID) > 128 || len(card.Number) > 128 {
		fail(w, 400, errors.New("cnp, cid and card_number are required strings (max 128 characters)"))
		return
	}
	m.mu.Lock()
	if !m.settings.TestMode {
		m.mu.Unlock()
		fail(w, 403, errors.New("test mode is disabled"))
		return
	}
	m.testCard = &card
	reader := m.settings.Reader
	m.mu.Unlock()
	if reader == "" {
		reader = "test"
	}
	// Dedicated test events do not invalidate or cancel physical card jobs.
	m.emitEvent("", "", "test", "card_inserted", map[string]interface{}{"reader": reader, "test_mode": true, "pin_entered": true, "cnp": card.CNP, "cid": card.CID, "card_number": card.Number})
	respond(w, 200, map[string]interface{}{"ok": true, "test_mode": true, "pin_entered": true, "card": card, "reader": reader})
}

// No host, SDK, PIN, certificate, network request or delay is involved.
func (m *Module) runTestOperation(ctx context.Context, id string, req Request, total int, a *activeJob) (string, string) {
	if _, err := m.store.db.Exec(`UPDATE jobs SET sdk='test' WHERE id=?`, id); err != nil {
		return "failed", "storage_failed"
	}
	if req.Operation == "sign" {
		for n := 0; n < total; n++ {
			m.mu.Lock()
			stopped := a.stopAfterItem
			m.mu.Unlock()
			if ctx.Err() != nil || stopped {
				return "cancelled", "remaining_items_not_signed"
			}
			var payload []byte
			if err := m.store.db.QueryRow(`SELECT payload FROM items WHERE job=? AND n=?`, id, n).Scan(&payload); err != nil {
				return "failed", "storage_failed"
			}
			var item Item
			if err := m.store.open(payload, id+":"+strconv.Itoa(n), &item); err != nil {
				return "failed", "payload_decryption_failed"
			}
			sum := md5.Sum([]byte(item.Text))
			if err := m.saveResult(id, n, map[string]interface{}{"id": item.ID, "ok": true, "signature": "test-" + hex.EncodeToString(sum[:]), "signature_verified": false, "test_mode": true}, true); err != nil {
				return "failed", "result_storage_failed"
			}
		}
		return "completed", ""
	}
	m.mu.Lock()
	card := m.testCard
	reader := m.settings.Reader
	m.mu.Unlock()
	if reader == "" {
		reader = "test"
	}
	var data interface{}
	switch req.Operation {
	case "status":
		state := "CardAbsent"
		if card != nil {
			state = "CardInserat"
		}
		data = map[string]interface{}{"StareCardInTerminal": state, "TerminalCurent": reader, "pin_entered": card != nil, "test_mode": true}
	case "read":
		if card == nil {
			return "failed", "test_card_not_inserted"
		}
		data = map[string]string{"A1": card.Number, "B4": card.CNP, "C1": card.CID}
	default:
		return "failed", "operation_not_supported_in_test_mode"
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return "failed", "result_storage_failed"
	}
	if _, err = m.store.db.Exec(`INSERT INTO items(job,n,id,payload) VALUES(?,0,'result',?)`, id, []byte{}); err != nil {
		return "failed", "storage_failed"
	}
	reply := Reply{OK: true, Data: encoded}
	m.emitEvent(a.owner, id, "test", "call_finished", map[string]interface{}{"action": req.Operation, "response": reply, "test_mode": true})
	if err = m.saveResult(id, 0, reply, true); err != nil {
		return "failed", "result_storage_failed"
	}
	return "completed", ""
}
