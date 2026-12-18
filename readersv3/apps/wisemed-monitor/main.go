package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"fyne.io/systray"
	"github.com/gofrs/flock"
	"wisemed-labreaders/readersv3/apps/runner"
	"wisemed-labreaders/readersv3/apps/wisemed-monitor/internal/monitor"
	"wisemed-labreaders/readersv3/resources"
	"wisemed-labreaders/readersv3/shared/appmeta"
)

type application struct {
	updater      runner.UpdateCoordinator
	mu           sync.RWMutex
	settings     monitor.Settings
	configPath   string
	apps         []monitor.App
	warnings     []string
	message      string
	updateStatus string
	updateBusy   bool
	busy         bool
	baseURL      string
	token        string
	refresh      chan struct{}
	done         chan struct{}
}

//go:embed deployments/config.install.yaml
var installDefaults []byte

func main() {
	configDefault, e := monitor.SettingsPath()
	if e != nil {
		log.Fatal(e)
	}
	configPath := flag.String("config", configDefault, "Configurația locală a monitorului")
	version := flag.Bool("version", false, "Afișează versiunea")
	list := flag.Bool("list", false, "Inventar JSON, fără tray și fără schimbarea aplicațiilor")
	flag.Parse()
	if *version {
		fmt.Println(appmeta.CurrentVersion())
		return
	}
	*configPath, e = filepath.Abs(*configPath)
	if e != nil {
		log.Fatal(e)
	}
	defaults := installDefaults
	if exe, err := os.Executable(); err == nil {
		if b, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "deployments", "config.install.yaml")); err == nil {
			defaults = b
		}
	}
	settings, e := monitor.LoadSettings(*configPath, defaults)
	if e != nil {
		log.Fatal(e)
	}
	if *list {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		apps, warnings := monitor.Discover(ctx, settings.Roots)
		_ = json.NewEncoder(os.Stdout).Encode(struct {
			Apps     []monitor.App
			Warnings []string
		}{apps, warnings})
		return
	}
	lock := flock.New(filepath.Join(filepath.Dir(*configPath), "monitor.lock"))
	ok, e := lock.TryLock()
	if e != nil {
		log.Fatal(e)
	}
	if !ok {
		fmt.Println("WiseMED Monitor rulează deja.")
		return
	}
	defer lock.Unlock()
	logFile, e := os.OpenFile(filepath.Join(filepath.Dir(*configPath), "monitor.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e == nil {
		defer logFile.Close()
		log.SetOutput(logFile)
	}
	token := make([]byte, 32)
	if _, e = rand.Read(token); e != nil {
		log.Fatal(e)
	}
	a := &application{settings: settings, configPath: *configPath, token: hex.EncodeToString(token), refresh: make(chan struct{}, 1), done: make(chan struct{}), updateStatus: "Neverificat"}
	a.initializeUpdates()
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		log.Fatal(e)
	}
	a.baseURL = "http://" + listener.Addr().String()
	server := &http.Server{Handler: http.HandlerFunc(a.serve), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second}
	go func() {
		if e := server.Serve(listener); e != nil && e != http.ErrServerClosed {
			log.Print(e)
		}
	}()
	systray.Run(func() {
		icon := resources.MonitorPNG
		if runtime.GOOS == "windows" {
			icon = resources.MonitorICO
		}
		systray.SetIcon(icon)
		systray.SetTooltip("WiseMED Monitor")
		go a.tray()
		go a.runUpdates()
	}, func() { close(a.done); _ = server.Close() })
}

func (a *application) requestRefresh() {
	select {
	case a.refresh <- struct{}{}:
	default:
	}
}
func (a *application) open(path string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if e := monitor.OpenURL(ctx, a.baseURL+path+"?token="+a.token); e != nil {
			log.Print(e)
		}
	}()
}

type appMenu struct {
	root, details, start, stop, restart *systray.MenuItem
	cancel                              chan struct{}
}

func (a *application) tray() {
	header := systray.AddMenuItem("WiseMED Monitor · "+appmeta.CurrentVersion(), "")
	header.Disable()
	status := systray.AddMenuItem("Se caută aplicații…", "")
	status.Disable()
	systray.AddSeparator()
	menus := map[string]*appMenu{}
	// An applications parent keeps global controls at the bottom as discoveries change.
	appsMenu := systray.AddMenuItem("Aplicații WiseMED", "")
	systray.AddSeparator()
	refresh := systray.AddMenuItem("Reîmprospătează", "")
	settings := systray.AddMenuItem("Configurare", "")
	updates := systray.AddMenuItem("Update", "")
	help := systray.AddMenuItem("Ajutor", "")
	exit := systray.AddMenuItem("Exit", "Închide doar WiseMED Monitor")
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	results := make(chan []monitor.App, 1)
	scanning := false
	scan := func() {
		if scanning {
			return
		}
		scanning = true
		go func() {
			a.mu.RLock()
			roots := append([]string(nil), a.settings.Roots...)
			a.mu.RUnlock()
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			apps, warnings := monitor.Discover(ctx, roots)
			a.mu.Lock()
			a.apps = apps
			a.warnings = warnings
			a.mu.Unlock()
			select {
			case results <- apps:
			case <-a.done:
			}
		}()
	}
	scan()
	for {
		select {
		case <-a.done:
			for _, m := range menus {
				close(m.cancel)
			}
			return
		case <-exit.ClickedCh:
			systray.Quit()
			return
		case <-refresh.ClickedCh:
			scan()
		case <-settings.ClickedCh:
			a.open("/settings")
		case <-updates.ClickedCh:
			a.open("/update")
		case <-help.ClickedCh:
			a.open("/help/")
			a.open("/settings")
		case <-ticker.C:
			scan()
		case <-a.refresh:
			scan()
		case apps := <-results:
			scanning = false
			status.SetTitle(fmt.Sprintf("%d aplicații instalate", len(apps)))
			a.mu.RLock()
			warnings := len(a.warnings)
			busy := a.busy
			a.mu.RUnlock()
			if warnings > 0 {
				status.SetTitle(fmt.Sprintf("%d aplicații · %d avertismente (Configurare)", len(apps), warnings))
			}
			seen := map[string]bool{}
			for _, app := range apps {
				key := app.Key()
				seen[key] = true
				m := menus[key]
				if m == nil {
					root := appsMenu.AddSubMenuItem(app.Title(), app.Executable)
					m = &appMenu{root: root, details: root.AddSubMenuItem("Info", "Locație, configurație și stare"), start: root.AddSubMenuItem("Start", ""), stop: root.AddSubMenuItem("Stop", ""), restart: root.AddSubMenuItem("Restart", ""), cancel: make(chan struct{})}
					menus[key] = m
					go a.watchMenu(m, key)
				}
				m.root.SetTitle(app.Title())
				m.root.SetTooltip(app.Executable)
				m.start.Disable()
				m.stop.Disable()
				m.restart.Disable()
				if !busy && app.Controllable() {
					if app.Running() {
						m.stop.Enable()
						m.restart.Enable()
					} else {
						m.start.Enable()
					}
				}
			}
			for key, m := range menus {
				if !seen[key] {
					close(m.cancel)
					m.root.Remove()
					delete(menus, key)
				}
			}
		}
	}
}
func (a *application) watchMenu(m *appMenu, key string) {
	for {
		select {
		case <-a.done:
			return
		case <-m.cancel:
			return
		case <-m.details.ClickedCh:
			a.open("/details/" + hex.EncodeToString([]byte(key)))
		case <-m.start.ClickedCh:
			a.act(key, "start")
		case <-m.stop.ClickedCh:
			a.act(key, "stop")
		case <-m.restart.ClickedCh:
			a.act(key, "restart")
		}
	}
}
func (a *application) act(key, action string) {
	a.mu.Lock()
	if a.busy {
		a.mu.Unlock()
		return
	}
	var app *monitor.App
	for i := range a.apps {
		if a.apps[i].Key() == key {
			copy := a.apps[i]
			app = &copy
			break
		}
	}
	if app == nil {
		a.mu.Unlock()
		return
	}
	a.busy = true
	roots := append([]string(nil), a.settings.Roots...)
	a.mu.Unlock()
	a.requestRefresh()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	err := monitor.Control(ctx, *app, action, roots)
	cancel()
	a.mu.Lock()
	a.busy = false
	if err != nil {
		a.message = err.Error()
		log.Print(err)
	} else {
		a.message = app.Name + ": " + action + " executat"
	}
	a.mu.Unlock()
	a.requestRefresh()
	if err != nil {
		a.open("/settings")
	}
}
