package ecard

import (
	"encoding/json"
	"strconv"
)

// Only idle sessions are retained here. The single worker owns an active host.
// A PIN typed on the reader is never available to, or cached by, this pool.
type retainedSession struct {
	backend                             backend
	owner, job, sdk, reader, stamp, key string
}

func sessionOperation(op string) bool { return op == "read" || op == "sign" || op == "certificates" }
func sessionKey(owner string, s Settings, r Request) string {
	b, _ := json.Marshal(struct {
		Owner       string
		Settings    Settings
		Contract    Contract
		Certificate string
	}{owner, s, r.Contract, r.Certificate})
	return string(b)
}
func (m *Module) sessionStamp(reader string) string {
	probe := m.continuity
	if probe == nil {
		probe = readerContinuity
	}
	epoch := m.cardEpoch.Load()
	stamp, err := probe(reader)
	if err != nil || stamp == "" || epoch != m.cardEpoch.Load() {
		return ""
	}
	return strconv.FormatUint(epoch, 10) + ":" + stamp
}
func (m *Module) closeRetainedSession(reason string) {
	m.sessionMu.Lock()
	held := m.heldSession
	m.heldSession = nil
	m.sessionMu.Unlock()
	if held != nil {
		m.disposeSession(held, reason)
	}
}
func (m *Module) disposeSession(held *retainedSession, reason string) {
	held.backend.Close()
	m.emitEvent(held.owner, held.job, held.sdk, "session_closed", map[string]string{"reason": reason})
}
func (m *Module) checkRetainedSession() {
	m.sessionMu.Lock()
	held := m.heldSession
	if held != nil && m.sessionStamp(held.reader) != held.stamp {
		m.heldSession = nil
	} else {
		held = nil
	}
	m.sessionMu.Unlock()
	if held != nil {
		m.disposeSession(held, "card_continuity_lost")
	}
}
func (m *Module) takeSession(owner string, s Settings, r Request) *retainedSession {
	m.sessionMu.Lock()
	held := m.heldSession
	m.heldSession = nil
	m.sessionMu.Unlock()
	if held == nil {
		return nil
	}
	if !s.KeepSession || !sessionOperation(r.Operation) || held.key != sessionKey(owner, s, r) {
		m.disposeSession(held, "context_changed")
		return nil
	}
	if m.sessionStamp(held.reader) != held.stamp {
		m.disposeSession(held, "card_continuity_lost")
		return nil
	}
	return held
}
func (m *Module) retainSession(held *retainedSession) bool {
	m.sessionMu.Lock()
	defer m.sessionMu.Unlock()
	if held.stamp == "" || m.sessionStamp(held.reader) != held.stamp || m.heldSession != nil {
		return false
	}
	m.heldSession = held
	return true
}
