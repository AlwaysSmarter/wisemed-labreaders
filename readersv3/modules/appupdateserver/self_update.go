package appupdateserver

import (
	"encoding/json"
	"net/http"
)

type selfUpdateController interface {
	UpdateStatus() map[string]interface{}
	RequestUpdate(string) error
}

func (m *Module) handleSelfUpdate(w http.ResponseWriter, r *http.Request) {
	session, ok := m.currentSession(r)
	if !ok || !m.isAdminUserType(session.UserType) {
		writeJSON(w, http.StatusUnauthorized, map[string]interface{}{"ok": false, "error": "administrator authentication required"})
		return
	}
	service, _ := m.rt.Service("app-update-controller")
	controller, ok := service.(selfUpdateController)
	if !ok {
		writeJSON(w, 503, map[string]interface{}{"ok": false, "error": "update coordinator unavailable"})
		return
	}
	if r.URL.Path == "/api/app-update/status" && r.Method == http.MethodGet {
		writeJSON(w, 200, controller.UpdateStatus())
		return
	}
	if r.URL.Path != "/api/app-update/action" || r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"ok": false, "error": "method not allowed"})
		return
	}
	var request struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil || (request.Action != "check" && request.Action != "install") {
		writeJSON(w, 400, map[string]interface{}{"ok": false, "error": "invalid action"})
		return
	}
	if err := controller.RequestUpdate(request.Action); err != nil {
		writeJSON(w, 409, map[string]interface{}{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 202, map[string]interface{}{"ok": true, "status": controller.UpdateStatus()})
}
