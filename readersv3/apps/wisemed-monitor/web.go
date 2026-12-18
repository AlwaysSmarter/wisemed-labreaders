package main

import (
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"wisemed-labreaders/readersv3/shared/appupdates"

	"wisemed-labreaders/readersv3/apps/wisemed-monitor/internal/monitor"
)

//go:embed deployments/help/index.html
var monitorHelp []byte

var page = template.Must(template.New("page").Parse(`<!doctype html><html lang="ro"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>WiseMED Monitor</title><style>
body{font:16px system-ui,sans-serif;background:#f1f5f8;color:#17364a;margin:0}main{max-width:760px;margin:36px auto;padding:28px;background:white;border-radius:16px;box-shadow:0 6px 24px #1231}h1{font-size:26px;margin-top:0}h2{font-size:19px;margin-top:28px}label{display:block;margin:16px 0 6px}input[type=text],input[type=url],input[type=password],textarea{box-sizing:border-box;width:100%;padding:10px;border:1px solid #b5c5ce;border-radius:6px;font:inherit}button{padding:10px 18px;border:0;border-radius:6px;background:#087d63;color:white;cursor:pointer;margin:12px 8px 0 0}pre{white-space:pre-wrap;overflow-wrap:anywhere;line-height:1.6}small,.muted{color:#596b76}aside{background:#edf5fa;padding:14px;border-radius:8px;white-space:pre-wrap}a{color:#087d63}
</style></head><body><main><h1>WiseMED Monitor</h1>{{if .Details}}<h2>Info aplicație</h2><pre>{{.Details}}</pre><form method="post" action="/open-config?token={{.Token}}"><input type="hidden" name="app" value="{{.AppKey}}"><button>{{.EditorLabel}}</button></form><small>Date citite local. Portul afișat este cel configurat; starea procesului nu certifică disponibilitatea HTTP.</small>{{else}}
<p class="muted">Utilitar local pentru aplicațiile WiseMED instalate. Fără login WiseMED sau conexiune WSM.</p>{{if .Message}}<aside>{{.Message}}</aside>{{end}}
<form method="post" action="/settings?token={{.Token}}"><h2>Configurare</h2>
<label><input type="checkbox" name="autostart" {{if .Autostart}}checked{{end}}> Pornește automat la autentificarea în sistem</label>
<label for="roots">Directoare suplimentare de căutare</label><textarea id="roots" name="roots" rows="3">{{.Roots}}</textarea><small>Câte un director pe linie. Instalările și serviciile din locațiile standard sunt căutate automat.</small>
<h2>Actualizări</h2><label><input type="checkbox" name="enabled" {{if .Updates.Enabled}}checked{{end}}> Verifică automat la 15 minute, între 19:00 și 07:00</label>
<label for="url">Server de actualizări</label><input id="url" type="url" name="url" required value="{{.Updates.BaseURL}}">
<label for="channel">Canal</label><input id="channel" name="channel" type="text" value="{{.Updates.Channel}}" required>
<label><input type="checkbox" name="download" {{if .Updates.AutoDownload}}checked{{end}}> Descarcă și instalează automat actualizările disponibile</label>
<label for="key">Cheie de acces la serverul de actualizări (opțional)</label><input id="key" name="key" type="password" autocomplete="new-password" placeholder="{{if .HasKey}}Cheie configurată — lasă gol pentru a o păstra{{else}}Neconfigurată{{end}}">
<small>Serverul existent cere o cheie pentru verificare și descărcare. Nu este necesar un cont sau login WiseMED. Fără cheie nu se trimite nicio cerere.</small>
<label><input type="checkbox" name="clear_key"> Șterge cheia salvată</label><button type="submit">Salvează</button></form>
<p><a href="/update?token={{.Token}}">Update · progres și instalare manuală</a> · <a href="/help/?token={{.Token}}">Ajutor</a></p><h2>Stare actualizări</h2><aside>{{.UpdateStatus}}</aside><form method="post" action="/updates?token={{.Token}}"><button {{if .UpdateBusy}}disabled{{end}}>Verifică acum</button></form><a href="/settings?token={{.Token}}">Reîmprospătează starea</a>
{{if .Warnings}}<h2>Diagnostic detectare</h2><pre>{{.Warnings}}</pre>{{end}}<p class="muted">Configurație locală: {{.ConfigPath}}</p>{{end}}</main></body></html>`))

func (a *application) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Path == "/app-update-page.js" && r.Method == http.MethodGet {
		appupdates.ServePageScript(w, r)
		return
	}
	if r.Host != strings.TrimPrefix(a.baseURL, "http://") || subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("token")), []byte(a.token)) != 1 {
		http.Error(w, "Acces local neautorizat", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/api/app-update/status" || r.URL.Path == "/api/app-update/action" {
		a.serveUpdateAPI(w, r)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/update" {
		appupdates.ServePage(w, r)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/help/" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(monitorHelp)
		return
	}
	if r.Method == http.MethodPost {
		if origin := r.Header.Get("Origin"); origin != "" && origin != a.baseURL {
			http.Error(w, "Origine invalidă", 403)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
		if e := r.ParseForm(); e != nil {
			http.Error(w, "Formular invalid", 400)
			return
		}
		switch r.URL.Path {
		case "/settings":
			a.mu.Lock()
			s := a.settings
			s.Roots = nil
			for _, root := range strings.Split(r.Form.Get("roots"), "\n") {
				if root = strings.TrimSpace(root); root != "" {
					s.Roots = append(s.Roots, root)
				}
			}
			s.Modules.Updates.Enabled = r.Form.Get("enabled") == "on"
			s.Modules.Updates.AutoDownload = r.Form.Get("download") == "on"
			s.Modules.Updates.BaseURL = strings.TrimSpace(r.Form.Get("url"))
			s.Modules.Updates.Channel = strings.TrimSpace(r.Form.Get("channel"))
			if key := strings.TrimSpace(r.Form.Get("key")); key != "" {
				s.Modules.Updates.APIKey = key
			}
			if r.Form.Get("clear_key") == "on" {
				s.Modules.Updates.APIKey = ""
			}
			if e := monitor.SaveSettings(a.configPath, s); e != nil {
				a.mu.Unlock()
				http.Error(w, e.Error(), 400)
				return
			}
			a.settings = s
			a.message = "Configurația a fost salvată."
			if e := monitor.SetAutostart(r.Form.Get("autostart") == "on", a.configPath); e != nil {
				a.message = "Configurația a fost salvată, dar pornirea automată nu a putut fi modificată: " + e.Error()
			}
			a.mu.Unlock()
			a.requestRefresh()
		case "/open-config":
			a.mu.RLock()
			var selected *monitor.App
			for _, app := range a.apps {
				if hex.EncodeToString([]byte(app.Key())) == r.Form.Get("app") {
					copy := app
					selected = &copy
					break
				}
			}
			a.mu.RUnlock()
			if selected == nil {
				http.NotFound(w, r)
				return
			}
			if err := openConfig(*selected); err != nil {
				http.Error(w, "Nu pot deschide configurația: "+err.Error(), 400)
				return
			}
			http.Redirect(w, r, "/details/"+r.Form.Get("app")+"?token="+a.token, http.StatusSeeOther)
			return
		case "/updates":
			go a.checkUpdates()
		default:
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/settings?token="+a.token, http.StatusSeeOther)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "Metodă neacceptată", 405)
		return
	}
	a.mu.RLock()
	data := struct {
		Token, Roots, Message, Details, Warnings, UpdateStatus, ConfigPath, AppKey, EditorLabel string
		Autostart, HasKey, UpdateBusy                                                           bool
		Updates                                                                                 monitor.UpdateSettings
	}{Token: a.token, Roots: strings.Join(a.settings.Roots, "\n"), Message: a.message, Warnings: strings.Join(a.warnings, "\n"), UpdateStatus: a.updateStatus, ConfigPath: a.configPath, Autostart: monitor.AutostartEnabled(), HasKey: a.settings.Modules.Updates.APIKey != "", UpdateBusy: a.updateBusy, Updates: a.settings.Modules.Updates}
	data.Updates.APIKey = ""
	if a.updater != nil {
		status := a.updater.UpdateStatus()
		data.UpdateStatus, _ = status["message"].(string)
		data.UpdateBusy, _ = status["busy"].(bool)
	}
	if strings.HasPrefix(r.URL.Path, "/details/") {
		key, e := hex.DecodeString(strings.TrimPrefix(r.URL.Path, "/details/"))
		if e == nil {
			for _, app := range a.apps {
				if app.Key() == string(key) {
					data.Details = app.Details() + "\nDirector: " + filepath.Dir(app.Executable)
					data.AppKey = hex.EncodeToString([]byte(app.Key()))
					data.EditorLabel = "Deschide configurația YAML cu…"
					break
				}
			}
		}
		if data.Details == "" {
			a.mu.RUnlock()
			http.NotFound(w, r)
			return
		}
	} else if r.URL.Path != "/settings" {
		a.mu.RUnlock()
		http.NotFound(w, r)
		return
	}
	a.mu.RUnlock()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, data)
}

func (a *application) serveUpdateAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fail := func(code int, message string) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]interface{}{"ok": false, "error": message})
	}
	if a.updater == nil {
		fail(503, "Update indisponibil")
		return
	}
	if r.URL.Path == "/api/app-update/status" && r.Method == http.MethodGet {
		json.NewEncoder(w).Encode(a.updater.UpdateStatus())
		return
	}
	if r.URL.Path != "/api/app-update/action" || r.Method != http.MethodPost {
		fail(405, "Metodă neacceptată")
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != a.baseURL {
		fail(403, "Origine invalidă")
		return
	}
	var request struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil || (request.Action != "check" && request.Action != "install") {
		fail(400, "Acțiune invalidă")
		return
	}
	if err := a.updater.RequestUpdate(request.Action); err != nil {
		fail(409, err.Error())
		return
	}
	w.WriteHeader(202)
	json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "status": a.updater.UpdateStatus()})
}

// openConfig only accepts an inventoried application's path, never a path from HTTP.
func openConfig(app monitor.App) error {
	path := app.Config
	if _, err := os.Stat(path); os.IsNotExist(err) {
		path = filepath.Join(filepath.Dir(path), "config.install.yaml")
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("configurația nu este un fișier obișnuit")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32.exe", "shell32.dll,OpenAs_RunDLL", path)
	case "darwin":
		cmd = exec.Command("osascript", "-e", "on run argv", "-e", `set chosenApp to choose application with prompt "Alege aplicația pentru configurația YAML"`, "-e", "open POSIX file (item 1 of argv) using chosenApp", "-e", "end run", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
