// Package monitor manages local reader installations without loading the reader
// runtime, logging into WiseMED or connecting to WSM.
package monitor

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type Service struct {
	Name    string
	Domain  string // system, gui/<uid>, or user
	Path    string
	Running bool
	Known   bool
	Error   string
}

type Process struct {
	PID        int32
	Created    int64
	Executable string
}

type App struct {
	ID          string
	Name        string
	Executable  string
	Config      string
	Address     string
	Port        string
	EquipmentID string
	Service     *Service
	Processes   []Process
	Error       string
}

func (a App) Key() string   { return a.ID + "|" + canonical(a.Config) }
func (a App) Running() bool { return len(a.Processes) > 0 || (a.Service != nil && a.Service.Running) }
func (a App) Title() string {
	state := "🔴"
	if a.Running() {
		state = "🟢"
	}
	if a.Error != "" || (a.Service != nil && !a.Service.Known) {
		state = "⚪"
	}
	if a.Service != nil {
		state += " 🔵"
	}
	return state + " " + a.Name
}
func (a App) Controllable() bool { return a.Error == "" && (a.Service == nil || a.Service.Known) }
func (a App) Details() string {
	state := "Oprită"
	if a.Running() {
		state = "Rulează"
	}
	service := "Nu"
	if a.Service != nil {
		service = a.Service.Name + " (" + a.Service.Domain + ")"
		if !a.Service.Known {
			state = "Necunoscută: " + a.Service.Error
		}
	}
	return fmt.Sprintf("Nume: %s\nAplicație: %s\nStare: %s\nPort HTTP configurat: %s\nAdresă HTTP: %s\nEquipment ID: %s\nServiciu: %s\nExecutabil: %s\nConfigurație: %s\n%s", a.Name, a.ID, state, fallback(a.Port, "neconfigurat"), fallback(a.Address, "dezactivat / neconfigurat"), fallback(a.EquipmentID, "neconfigurat"), service, a.Executable, a.Config, a.Error)
}
func fallback(s, d string) string {
	if s != "" {
		return s
	}
	return d
}
func canonical(p string) string {
	if p == "" {
		return ""
	}
	p, _ = filepath.Abs(p)
	if v, e := filepath.EvalSymlinks(p); e == nil {
		p = v
	}
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return filepath.Clean(p)
}

func knownExecutable(path string) string {
	if runtime.GOOS != "windows" && strings.EqualFold(filepath.Ext(path), ".exe") {
		return ""
	}
	if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(path), ".exe") {
		return ""
	}
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(path)), ".exe")
	for _, id := range Catalog {
		if name == id || name == id+"-v3" {
			return id
		}
	}
	return ""
}

func readApp(executable, configPath string) (App, bool) {
	id := knownExecutable(executable)
	if id == "" {
		return App{}, false
	}
	if st, e := os.Stat(executable); e != nil || st.IsDir() {
		return App{}, false
	}
	if configPath == "" {
		configPath = filepath.Join(filepath.Dir(executable), "deployments", "config.yaml")
	}
	a := App{ID: id, Name: id, Executable: canonical(executable), Config: canonical(configPath)}
	b, err := os.ReadFile(configPath)
	if os.IsNotExist(err) {
		b, err = os.ReadFile(filepath.Join(filepath.Dir(configPath), "config.install.yaml"))
	}
	if err != nil {
		a.Error = "Nu pot citi configurația: " + err.Error()
		return a, true
	}
	var raw struct {
		Reader struct {
			Label     string `yaml:"label"`
			Name      string `yaml:"analyzer_name"`
			Equipment string `yaml:"equipment_id"`
		} `yaml:"reader"`
		HTTP    map[string]interface{}            `yaml:"local_http"`
		Modules map[string]map[string]interface{} `yaml:"modules"`
	}
	if err = yaml.Unmarshal(b, &raw); err != nil {
		a.Error = "Configurație invalidă: " + err.Error()
		return a, true
	}
	a.Name = fallback(raw.Reader.Label, fallback(raw.Reader.Name, id))
	http := raw.Modules["local-http"]
	if len(http) == 0 {
		http = raw.HTTP
	}
	if http["enabled"] != false {
		a.Address = value(http, "address")
		_, a.Port, _ = net.SplitHostPort(a.Address)
	}
	a.EquipmentID = fallback(value(raw.Modules["wisemed-api"], "echipament_id"), raw.Reader.Equipment)
	return a, true
}
func value(m map[string]interface{}, key string) string {
	if v := m[key]; v != nil {
		return fmt.Sprint(v)
	}
	return ""
}

// ConfigFromArgs keeps installations sharing an executable but using separate
// configurations distinct. Relative paths belong to the process working directory.
func ConfigFromArgs(args []string, workDir string) string {
	for i, arg := range args {
		v := ""
		if (arg == "-config" || arg == "--config") && i+1 < len(args) {
			v = args[i+1]
		}
		if strings.HasPrefix(arg, "-config=") {
			v = strings.TrimPrefix(arg, "-config=")
		}
		if strings.HasPrefix(arg, "--config=") {
			v = strings.TrimPrefix(arg, "--config=")
		}
		if v != "" {
			if !filepath.IsAbs(v) {
				v = filepath.Join(workDir, v)
			}
			return v
		}
	}
	return filepath.Join(workDir, "deployments", "config.yaml")
}

func Discover(ctx context.Context, roots []string) ([]App, []string) {
	apps := map[string]App{}
	add := func(a App) { apps[a.Key()] = a }
	for _, root := range append(defaultRoots(), roots...) {
		// Bounded depth: installation roots, app directories and macOS bundles.
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if ctx.Err() != nil {
				return filepath.SkipAll
			}
			rel, _ := filepath.Rel(root, path)
			if d.IsDir() {
				if strings.Count(rel, string(filepath.Separator)) >= 4 {
					return filepath.SkipDir
				}
				return nil
			}
			if knownExecutable(path) != "" {
				// Bare binaries in caches/build trees are not installed applications.
				configDir := filepath.Join(filepath.Dir(path), "deployments")
				_, runtimeErr := os.Stat(filepath.Join(configDir, "config.yaml"))
				_, templateErr := os.Stat(filepath.Join(configDir, "config.install.yaml"))
				if runtimeErr != nil && templateErr != nil {
					return nil
				}
				if a, ok := readApp(path, ""); ok {
					add(a)
				}
			}
			return nil
		})
	}
	services, warnings := discoverServices(ctx)
	for _, a := range services {
		add(a)
	}
	processes, err := discoverProcesses(ctx)
	if err != nil {
		warnings = append(warnings, err.Error())
	}
	for _, p := range processes {
		a, ok := apps[p.App.Key()]
		if !ok {
			a = p.App
		}
		a.Executable = p.App.Executable
		a.Processes = append(a.Processes, p.Process)
		add(a)
	}
	out := make([]App, 0, len(apps))
	for _, a := range apps {
		if err != nil && a.Service == nil {
			a.Error = fallback(a.Error, "Inventarul proceselor este incomplet: "+err.Error())
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].Key() < out[j].Key()
		}
		return out[i].Name < out[j].Name
	})
	return out, warnings
}
