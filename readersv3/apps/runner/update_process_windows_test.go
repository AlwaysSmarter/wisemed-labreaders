package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPowerShellUpdaterLaunchWritesLogs(t *testing.T) {
	path, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Skip("Windows PowerShell is unavailable")
	}
	dir := filepath.Join(t.TempDir(), "stage with spaces")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "ready")
	script := filepath.Join(dir, "apply-update.ps1")
	body := "Set-Content -LiteralPath " + powerShellQuote(marker) + " -Value 'ready'\r\nWrite-Output 'updater started'\r\n"
	if err := os.WriteFile(script, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script)
	configureUpdateProcess(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "updater started") {
		t.Fatalf("PowerShell launch: %v, %s", err, out)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("updater never entered script: %v", err)
	}
}

// Exercise PowerShell with a fake SCM without stopping a real machine service.
func TestPowerShellServiceUpdateCopiesAndRestarts(t *testing.T) {
	path, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Skip("Windows PowerShell is unavailable")
	}
	dir := t.TempDir()
	stage, app := filepath.Join(dir, "stage"), filepath.Join(dir, "app")
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "reader.exe"), []byte("new version"), 0600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(stage, "apply-update.log")
	body := `
$global:steps = [System.Collections.Generic.List[string]]::new()
function Get-Service {
  param($Name)
  $s = New-Object PSObject
  $s | Add-Member ScriptMethod Stop { $global:steps.Add('stop') }
  $s | Add-Member ScriptMethod WaitForStatus { param($state, $timeout) $global:steps.Add([string]$state) }
  return $s
}
function Start-Service { param($Name) $global:steps.Add('start') }
function Start-Process { throw 'Standalone restart is forbidden' }
function Write-EventLog {
  param($LogName, $Source, $EventId, $EntryType, $Message)
  if ($LogName -ne 'Application' -or $Source -ne 'WiseMED-Updates' -or $Message -notlike '*test-reader*2.0*') { throw 'Invalid event metadata' }
  $global:steps.Add('event-' + $EventId)
}
`
	body += windowsArchiveUpdateScript(stage, app, filepath.Join(app, "reader.exe"), "", logPath, "installed-name", "", 2147483647, "test-reader", "2.0")
	body += "if (($global:steps -join ',') -ne 'stop,Stopped,start,Running,event-105') { throw 'Invalid SCM sequence' }\r\n"
	script := filepath.Join(stage, "apply-update.ps1")
	if err := os.WriteFile(script, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script)
	configureUpdateProcess(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		log, _ := os.ReadFile(logPath)
		t.Fatalf("service update: %v\n%s\n%s", err, out, log)
	}
	data, err := os.ReadFile(filepath.Join(app, "reader.exe"))
	if err != nil || string(data) != "new version" {
		t.Fatalf("updated executable: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(app, "apply-update.ps1")); !os.IsNotExist(err) {
		t.Fatalf("updater script should not be installed: %v", err)
	}
}
