package localhttp

import (
	"encoding/json"
	"net/http"
)

type appUpdateController interface {
	UpdateStatus() map[string]interface{}
	RequestUpdate(string) error
}

func (m *Module) appUpdateController() appUpdateController {
	service, ok := m.rt.Service("app-update-controller")
	if !ok {
		return nil
	}
	controller, _ := service.(appUpdateController)
	return controller
}
func (m *Module) handleAppUpdateAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"ok": false, "error": "method not allowed"})
		return
	}
	_, admin, authenticated := m.SessionIdentity(r)
	if !authenticated {
		writeJSON(w, http.StatusUnauthorized, map[string]interface{}{"ok": false, "error": "authentication required"})
		return
	}
	if !admin {
		writeJSON(w, http.StatusForbidden, map[string]interface{}{"ok": false, "error": "Actualizarea necesită un cont administrator"})
		return
	}
	var request struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil || (request.Action != "check" && request.Action != "install") {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"ok": false, "error": "action must be check or install"})
		return
	}
	controller := m.appUpdateController()
	if controller == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]interface{}{"ok": false, "error": "Coordonatorul de actualizare nu este disponibil"})
		return
	}
	if err := controller.RequestUpdate(request.Action); err != nil {
		writeJSON(w, http.StatusConflict, map[string]interface{}{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]interface{}{"ok": true, "status": controller.UpdateStatus()})
}
