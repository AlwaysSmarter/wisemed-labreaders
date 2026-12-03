// Package timesync runs only fixed OS time-service commands, never caller input.
package timesync

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

type Result struct {
	OK       bool   `json:"ok"`
	OS       string `json:"os"`
	UTC      string `json:"utc"`
	Output   string `json:"output"`
	Commands string `json:"commands"`
}

var gate sync.Mutex

const windowsScript = `$ErrorActionPreference = 'Stop'
Set-Service -Name W32Time -StartupType Automatic
Start-Service -Name W32Time
if ((Get-CimInstance Win32_ComputerSystem).PartOfDomain) {
 w32tm /config /syncfromflags:domhier /update
} else {
 w32tm /config /manualpeerlist:"time.windows.com,0x8" /syncfromflags:manual /update
}
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
Restart-Service W32Time
w32tm /resync /rediscover
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
w32tm /query /status
exit $LASTEXITCODE`

func plan(os string) (string, []string, string) {
	switch os {
	case "windows":
		return "powershell.exe", []string{"-NoProfile", "-NonInteractive", "-Command", windowsScript}, "PowerShell ca Administrator:\n" + windowsScript
	case "linux":
		script := `set -eu
if command -v chronyc >/dev/null 2>&1; then
 chronyc makestep
 chronyc waitsync 10 0.1 0 1
 chronyc tracking
else
 timedatectl set-ntp true
 systemctl restart systemd-timesyncd
 for attempt in 1 2 3 4 5 6 7 8 9 10; do
  if [ "$(timedatectl show -p NTPSynchronized --value)" = yes ]; then timedatectl status; exit 0; fi
  sleep 1
 done
 timedatectl status
 exit 1
fi`
		return "sh", []string{"-c", script}, "Pe host, cu drepturi administrator (NTP poate necesita câteva secunde):\nsudo timedatectl set-ntp true\nsudo systemctl restart systemd-timesyncd\ntimedatectl status\n# Dacă hostul folosește chrony, folosiți în schimb:\nsudo chronyc makestep\nchronyc tracking"
	case "darwin":
		return "sh", []string{"-c", "set -eu; /usr/sbin/systemsetup -setusingnetworktime on; /usr/bin/sntp -sS time.apple.com"}, "Terminal cu drepturi administrator:\nsudo systemsetup -setusingnetworktime on\nsudo sntp -sS time.apple.com"
	default:
		return "", nil, "Sincronizați ora folosind serviciul NTP al sistemului de operare."
	}
}
func Run(ctx context.Context) Result {
	return run(ctx, runtime.GOOS, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.WaitDelay = time.Second
		return cmd.CombinedOutput()
	})
}
func run(ctx context.Context, goos string, execute func(context.Context, string, ...string) ([]byte, error)) Result {
	name, args, commands := plan(goos)
	out := Result{OS: goos, Commands: commands}
	if !gate.TryLock() {
		out.Output = "O sincronizare este deja în curs."
		return out
	}
	defer gate.Unlock()
	if name == "" {
		out.Output = "Sistem de operare nesuportat."
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	data, err := execute(ctx, name, args...)
	out.UTC = time.Now().UTC().Format(time.RFC3339)
	out.Output = strings.TrimSpace(string(data))
	if len(out.Output) > 8192 {
		out.Output = out.Output[:8192]
	}
	out.OK = err == nil
	if err != nil {
		out.Output += fmt.Sprintf("\nSincronizare neconfirmată: %v. Rulați comenzile de mai jos pe host cu drepturi administrator.", err)
	}
	return out
}
