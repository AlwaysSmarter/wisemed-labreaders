package monitor

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func defaultRoots() []string {
	h, _ := os.UserHomeDir()
	return []string{"/usr/local", "/opt", "/Applications", filepath.Join(h, "Applications")}
}

func discoverServices(ctx context.Context) ([]App, []string) {
	h, _ := os.UserHomeDir()
	var result []App
	var warnings []string
	for _, dir := range []string{"/Library/LaunchDaemons", "/Library/LaunchAgents", filepath.Join(h, "Library/LaunchAgents")} {
		paths, _ := filepath.Glob(filepath.Join(dir, "*.plist"))
		for _, path := range paths {
			if !strings.Contains(strings.ToLower(filepath.Base(path)), "wisemed") {
				continue
			}
			b, err := command(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", path)
			if err != nil {
				warnings = append(warnings, err.Error())
				continue
			}
			var p struct {
				Label            string
				Program          string
				ProgramArguments []string
				WorkingDirectory string
			}
			if json.Unmarshal(b, &p) != nil {
				continue
			}
			exe := p.Program
			if exe == "" && len(p.ProgramArguments) > 0 {
				exe = p.ProgramArguments[0]
			}
			if exe == "" {
				continue
			}
			cwd := fallback(p.WorkingDirectory, filepath.Dir(exe))
			a, ok := readApp(exe, ConfigFromArgs(p.ProgramArguments, cwd))
			if !ok {
				continue
			}
			domain := "system"
			if !strings.Contains(dir, "LaunchDaemons") {
				domain = "gui/" + strconv.Itoa(os.Getuid())
			}
			out, e := command(ctx, "/bin/launchctl", "print", domain+"/"+p.Label)
			s := &Service{Name: p.Label, Domain: domain, Path: path, Known: true, Running: strings.Contains(string(out), "state = running")}
			// A booted-out but installed plist is stopped, not missing.
			if e != nil && !strings.Contains(string(out), "Could not find service") && !strings.Contains(string(out), "Bad request") {
				s.Known = false
				s.Error = e.Error()
				warnings = append(warnings, s.Error)
			}
			a.Service = s
			result = append(result, a)
		}
	}
	return result, warnings
}
func shquote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
func controlService(ctx context.Context, s Service, action string) error {
	target := s.Domain + "/" + s.Name
	// bootout removes KeepAlive as well, so Stop cannot trigger an automatic restart.
	stop := "/bin/launchctl bootout " + shquote(target)
	start := "/bin/launchctl enable " + shquote(target) + " && /bin/launchctl bootstrap " + shquote(s.Domain) + " " + shquote(s.Path)
	if _, e := command(ctx, "/bin/launchctl", "print", target); e == nil {
		start = "/bin/launchctl enable " + shquote(target) + " && /bin/launchctl kickstart " + shquote(target)
	}
	script := start
	if action == "stop" {
		if !s.Running {
			return nil
		}
		script = stop
	}
	if action == "restart" {
		script = "/bin/launchctl kickstart -k " + shquote(target)
		if !s.Running {
			script = start
		}
	}
	if s.Domain == "system" {
		_, err := command(ctx, "/usr/bin/osascript", "-e", "do shell script "+strconv.Quote(script)+" with administrator privileges")
		return err
	}
	_, err := command(ctx, "/bin/sh", "-c", script)
	return err
}
func OpenURL(ctx context.Context, url string) error {
	_, err := command(ctx, "/usr/bin/open", url)
	return err
}
func autostartPath() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Library/LaunchAgents/eu.wisemed.monitor.plist")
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
	var escaped strings.Builder
	_ = xml.EscapeText(&escaped, []byte(exe))
	var escapedConfig strings.Builder
	_ = xml.EscapeText(&escapedConfig, []byte(configPath))
	if e = os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return e
	}
	return os.WriteFile(p, []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>Label</key><string>eu.wisemed.monitor</string><key>ProgramArguments</key><array><string>%s</string><string>-config</string><string>%s</string></array><key>RunAtLoad</key><true/></dict></plist>`, escaped.String(), escapedConfig.String())), 0600)
}
