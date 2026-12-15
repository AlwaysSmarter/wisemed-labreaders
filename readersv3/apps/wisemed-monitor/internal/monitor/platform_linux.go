package monitor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mattn/go-shellwords"
)

func defaultRoots() []string {
	h, _ := os.UserHomeDir()
	return []string{"/opt", "/usr/local", filepath.Join(h, ".local", "share", "WiseMED")}
}

func discoverServices(ctx context.Context) ([]App, []string) {
	h, _ := os.UserHomeDir()
	var result []App
	var warnings []string
	seen := map[string]bool{}
	for _, dir := range []string{"/etc/systemd/system", "/usr/lib/systemd/system", "/lib/systemd/system", filepath.Join(h, ".config/systemd/user")} {
		paths, _ := filepath.Glob(filepath.Join(dir, "*.service"))
		for _, path := range paths {
			name := filepath.Base(path)
			domain := "system"
			if strings.Contains(dir, "/.config/") {
				domain = "user"
			}
			if seen[domain+name] {
				continue
			}
			seen[domain+name] = true
			data, e := os.ReadFile(path)
			if e != nil {
				continue
			}
			if !strings.Contains(strings.ToLower(string(data)), "wisemed") {
				continue
			}
			args := []string{"show", name, "--property=ExecStart,WorkingDirectory,ActiveState,LoadState"}
			if domain == "user" {
				args = append([]string{"--user"}, args...)
			}
			out, e := command(ctx, "systemctl", args...)
			props := map[string]string{}
			for _, line := range strings.Split(string(out), "\n") {
				k, v, ok := strings.Cut(line, "=")
				if ok {
					props[k] = v
				}
			}
			// Parse source ExecStart to retain argv; systemctl supplies effective working directory/state.
			// Drop-ins overriding ExecStart are read below via systemctl cat.
			catArgs := []string{"cat", name}
			if domain == "user" {
				catArgs = append([]string{"--user"}, catArgs...)
			}
			if effective, err := command(ctx, "systemctl", catArgs...); err == nil {
				data = effective
			}
			exeLine := ""
			cwd := props["WorkingDirectory"]
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if v, ok := strings.CutPrefix(line, "ExecStart="); ok {
					exeLine = v
				}
				if v, ok := strings.CutPrefix(line, "WorkingDirectory="); ok {
					cwd = strings.Trim(v, "\"")
				}
			}
			argv, err := shellwords.Parse(exeLine)
			if err != nil || len(argv) == 0 {
				continue
			}
			exe := strings.TrimLeft(argv[0], "-+!:@")
			if cwd == "" {
				cwd = filepath.Dir(exe)
			}
			a, ok := readApp(exe, ConfigFromArgs(argv, cwd))
			if !ok {
				continue
			}
			s := &Service{Name: name, Domain: domain, Path: path, Running: props["ActiveState"] == "active", Known: e == nil && props["LoadState"] == "loaded"}
			if props["ActiveState"] == "activating" || props["ActiveState"] == "deactivating" {
				s.Known = false
				s.Error = "Tranziție serviciu în curs"
			}
			if e != nil {
				s.Error = e.Error()
				warnings = append(warnings, s.Error)
			}
			a.Service = s
			result = append(result, a)
		}
	}
	return result, warnings
}

func controlService(ctx context.Context, s Service, action string) error {
	args := []string{action, s.Name}
	if s.Domain == "user" {
		args = append([]string{"--user"}, args...)
	}
	_, err := command(ctx, "systemctl", args...)
	return err // systemctl invokes the desktop polkit agent when authorization is needed.
}

func OpenURL(ctx context.Context, url string) error {
	_, err := command(ctx, "xdg-open", url)
	return err
}
func autostartPath() string {
	h, _ := os.UserHomeDir()
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		dir = filepath.Join(h, ".config")
	}
	return filepath.Join(dir, "autostart", "wisemed-monitor.desktop")
}
func AutostartEnabled() bool { _, e := os.Stat(autostartPath()); return e == nil }
func SetAutostart(enabled bool, configPath string) error {
	p := autostartPath()
	if !enabled {
		e := os.Remove(p)
		if os.IsNotExist(e) {
			return nil
		}
		return e
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	if strings.ContainsAny(exe+configPath, "\n\r") {
		return fmt.Errorf("cale executabil invalidă")
	}
	quote := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "`", "\\`", "$", "\\$", "%", "%%").Replace(exe)
	configQuote := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "`", "\\`", "$", "\\$", "%", "%%").Replace(configPath)
	if e = os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return e
	}
	return os.WriteFile(p, []byte("[Desktop Entry]\nType=Application\nName=WiseMED Monitor\nExec=\""+quote+"\" -config \""+configQuote+"\"\nTerminal=false\nX-GNOME-Autostart-enabled=true\n"), 0600)
}
