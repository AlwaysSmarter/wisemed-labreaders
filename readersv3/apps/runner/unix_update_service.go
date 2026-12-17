package runner

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type unixUpdateService struct {
	kind   string
	name   string
	user   bool
	plist  string
	domain string
}

func detectUnixUpdateService() (unixUpdateService, error) {
	switch runtime.GOOS {
	case "linux":
		data, err := os.ReadFile("/proc/self/cgroup")
		if err != nil {
			if os.Getenv("INVOCATION_ID") != "" {
				return unixUpdateService{}, err
			}
			return unixUpdateService{}, nil
		}
		unit := systemdUnitFromCgroup(string(data))
		if unit == "" {
			return unixUpdateService{}, nil
		}
		service := unixUpdateService{kind: "systemd", name: unit, user: strings.Contains(string(data), "/user.slice/")}
		args := service.systemctlArgs("show", "--property=MainPID", "--value", unit)
		out, err := exec.Command("systemctl", args...).Output()
		if err != nil {
			return service, fmt.Errorf("identify systemd service %s: %w", unit, err)
		}
		pid, _ := strconv.Atoi(strings.TrimSpace(string(out)))
		if pid != os.Getpid() && pid != os.Getppid() {
			return unixUpdateService{}, nil
		}
		return service, nil
	case "darwin":
		out, err := exec.Command("launchctl", "list").Output()
		if err != nil {
			return unixUpdateService{}, nil
		}
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) != 3 || fields[0] != strconv.Itoa(os.Getpid()) {
				continue
			}
			label := fields[2]
			domain := "system"
			directory := "/Library/LaunchDaemons"
			if os.Geteuid() != 0 {
				domain = fmt.Sprintf("gui/%d", os.Getuid())
				home, _ := os.UserHomeDir()
				directory = filepath.Join(home, "Library", "LaunchAgents")
			}
			service := unixUpdateService{kind: "launchd", name: label, domain: domain, plist: filepath.Join(directory, label+".plist")}
			if _, err := os.Stat(service.plist); err != nil {
				return service, fmt.Errorf("cannot locate launchd plist for %s: %w", label, err)
			}
			return service, nil
		}
	}
	return unixUpdateService{}, nil
}

func systemdUnitFromCgroup(data string) string {
	for _, line := range strings.Split(data, "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		segments := strings.Split(parts[2], "/")
		for i := len(segments) - 1; i >= 0; i-- {
			if strings.HasSuffix(segments[i], ".service") && !strings.HasPrefix(segments[i], "user@") {
				return segments[i]
			}
		}
	}
	return ""
}
func (s unixUpdateService) systemctlArgs(args ...string) []string {
	if s.user {
		return append([]string{"--user"}, args...)
	}
	return args
}
func (s unixUpdateService) stopCommand() string {
	if s.kind == "systemd" {
		return shellCommand(append([]string{"systemctl"}, s.systemctlArgs("stop", s.name)...)...)
	}
	return shellCommand("launchctl", "bootout", s.domain+"/"+s.name)
}
func (s unixUpdateService) startCommand() string {
	if s.kind == "systemd" {
		return shellCommand(append([]string{"systemctl"}, s.systemctlArgs("start", s.name)...)...) + "\n" + shellCommand(append([]string{"systemctl"}, s.systemctlArgs("is-active", "--quiet", s.name)...)...)
	}
	return shellCommand("launchctl", "bootstrap", s.domain, s.plist) + "\n" + shellCommand("launchctl", "kickstart", s.domain+"/"+s.name)
}
func shellCommand(parts ...string) string {
	quoted := make([]string, len(parts))
	for i, part := range parts {
		quoted[i] = shellQuotePath(part)
	}
	return strings.Join(quoted, " ")
}
func launchUnixServiceUpdater(s unixUpdateService, script string) error {
	name := fmt.Sprintf("wisemed-update-%d-%d", os.Getpid(), time.Now().UnixNano())
	var cmd *exec.Cmd
	if s.kind == "systemd" {
		args := []string{"--no-ask-password", "--collect", "--unit=" + name, "--property=Type=exec", "/bin/sh", script}
		if s.user {
			args = append([]string{"--user"}, args...)
		}
		cmd = exec.Command("systemd-run", args...)
	} else {
		cmd = exec.Command("launchctl", "submit", "-l", name, "--", "/bin/sh", script)
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("launch independent service updater (service-management permissions required): %w: %s", err, output)
	}
	return nil
}
