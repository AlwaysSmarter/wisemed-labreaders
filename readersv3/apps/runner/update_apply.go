package runner

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"wisemed-labreaders/readersv3/core/config"
)

func applyDownloadedUpdate(archivePath string, cfg *config.Config, appID, version string) error {
	if !isArchiveUpdate(archivePath) {
		return maybeRunInstaller(archivePath, true)
	}
	stageDir, err := extractUpdateArchive(archivePath)
	if err != nil {
		return err
	}
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	exePath, err = filepath.Abs(exePath)
	if err != nil {
		return err
	}
	configPath := ""
	if cfg != nil {
		configPath = cfg.Path()
	}
	appDir := filepath.Dir(exePath)
	if configPath != "" {
		configPath, err = filepath.Abs(configPath)
		if err != nil {
			return err
		}
		if err := preserveActiveUpdateConfig(stageDir, appDir, configPath); err != nil {
			return err
		}
	}
	switch runtime.GOOS {
	case "windows":
		return launchWindowsArchiveUpdate(stageDir, appDir, exePath, configPath, appID, version)
	default:
		return launchUnixArchiveUpdate(stageDir, appDir, exePath, configPath, appID, version)
	}
}

func preserveActiveUpdateConfig(stageDir, appDir, configPath string) error {
	relative, err := filepath.Rel(appDir, configPath)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return nil
	}
	// Release defaults must not replace the operator's active configuration.
	if err := os.Remove(filepath.Join(stageDir, relative)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func isArchiveUpdate(path string) bool {
	return strings.EqualFold(filepath.Ext(strings.TrimSpace(path)), ".zip")
}

func extractUpdateArchive(archivePath string) (string, error) {
	archivePath, err := filepath.Abs(archivePath)
	if err != nil {
		return "", err
	}
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", err
	}
	defer reader.Close()
	baseDir := filepath.Join(filepath.Dir(archivePath), ".update-stage", fmt.Sprintf("update-%d", time.Now().UnixNano()))
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return "", err
	}
	for _, file := range reader.File {
		target := filepath.Join(baseDir, filepath.Clean(file.Name))
		if !strings.HasPrefix(target, baseDir+string(os.PathSeparator)) && target != baseDir {
			return "", fmt.Errorf("invalid archive path %q", file.Name)
		}
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return "", err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return "", err
		}
		src, err := file.Open()
		if err != nil {
			return "", err
		}
		dst, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, file.Mode())
		if err != nil {
			_ = src.Close()
			return "", err
		}
		if _, err := io.Copy(dst, src); err != nil {
			_ = src.Close()
			_ = dst.Close()
			return "", err
		}
		_ = src.Close()
		if err := dst.Close(); err != nil {
			return "", err
		}
	}
	return baseDir, nil
}

func launchWindowsArchiveUpdate(stageDir, appDir, exePath, configPath, appID, version string) error {
	var err error
	stageDir, err = filepath.Abs(stageDir)
	if err != nil {
		return err
	}
	if configPath != "" {
		configPath, err = filepath.Abs(configPath)
		if err != nil {
			return err
		}
	}
	scriptPath := filepath.Join(stageDir, "apply-update.ps1")
	logPath := filepath.Join(stageDir, "apply-update.log")
	serviceName, err := currentUpdateServiceName()
	if err != nil {
		return fmt.Errorf("resolve update service: %w", err)
	}
	if currentRunsAsService() && serviceName == "" {
		return fmt.Errorf("cannot update Windows service without its SCM identity")
	}
	taskName := ""
	if serviceName != "" {
		taskName = fmt.Sprintf("WiseMED-Update-%d-%d", os.Getpid(), time.Now().UnixNano())
	}
	body := windowsArchiveUpdateScript(stageDir, appDir, exePath, configPath, logPath, serviceName, taskName, os.Getpid(), appID, version, updateRestartArgs(os.Args[1:], configPath)...)
	if err := os.WriteFile(scriptPath, []byte(body), 0o644); err != nil {
		return err
	}
	if serviceName != "" {
		return launchWindowsServiceUpdateTask(taskName, scriptPath, logPath)
	}
	return launchWindowsUpdateProcess(scriptPath, appDir, logPath)
}

func windowsArchiveUpdateScript(stageDir, appDir, exePath, configPath, logPath, serviceName, taskName string, pid int, appID, version string, restartArgs ...string) string {
	restartLines := []string{
		"if ([string]::IsNullOrWhiteSpace($ConfigPath)) {",
		"  Start-Process -FilePath $ExePath -WorkingDirectory $AppDir | Out-Null",
		"} else {",
		"  Start-Process -FilePath $ExePath -WorkingDirectory $AppDir -ArgumentList ('-config ' + [char]34 + $ConfigPath + [char]34) | Out-Null",
		"}",
	}
	if len(restartArgs) > 0 {
		restartLines = []string{"Start-Process -FilePath $ExePath -WorkingDirectory $AppDir -ArgumentList " + powerShellQuote(windowsRestartCommandLine(restartArgs)) + " | Out-Null"}
	}
	stopLines := []string{}
	if serviceName != "" {
		stopLines = []string{
			"$service = Get-Service -Name $ServiceName -ErrorAction Stop",
			"Write-Log ('stopping service ' + $ServiceName)",
			"$service.Stop()",
			"$service.WaitForStatus([System.ServiceProcess.ServiceControllerStatus]::Stopped, [TimeSpan]::FromSeconds(120))",
			"Write-Log 'service stopped'",
		}
		restartLines = []string{
			"Write-Log ('starting service ' + $ServiceName)",
			"Start-Service -Name $ServiceName -ErrorAction Stop",
			"$service = Get-Service -Name $ServiceName -ErrorAction Stop",
			"$service.WaitForStatus([System.ServiceProcess.ServiceControllerStatus]::Running, [TimeSpan]::FromSeconds(120))",
			"Write-Log 'service running'",
		}
	}
	lines := []string{
		"$ErrorActionPreference = 'Stop'",
		fmt.Sprintf("$AppDir = %s", powerShellQuote(appDir)),
		fmt.Sprintf("$StageDir = %s", powerShellQuote(stageDir)),
		fmt.Sprintf("$ExePath = %s", powerShellQuote(exePath)),
		fmt.Sprintf("$ConfigPath = %s", powerShellQuote(configPath)),
		fmt.Sprintf("$LogPath = %s", powerShellQuote(logPath)),
		fmt.Sprintf("$CurrentPid = %d", pid),
		fmt.Sprintf("$ServiceName = %s", powerShellQuote(serviceName)),
		fmt.Sprintf("$TaskName = %s", powerShellQuote(taskName)),
		fmt.Sprintf("$EventSource = %s", powerShellQuote(updateEventSource)),
		"function Write-UpdateEvent([int]$Id, [string]$Type, [string]$Message) {",
		"  try {",
		"    Write-EventLog -LogName Application -Source $EventSource -EventId $Id -EntryType $Type -Message $Message -ErrorAction Stop",
		"  } catch {",
		"    try { Write-Log ('Event Viewer write failed: ' + $_.Exception.Message + '; ' + $Message) } catch {}",
		"  }",
		"}",
		"function Write-Log([string]$Message) {",
		"  Add-Content -LiteralPath $LogPath -Value (\"[apply-update] \" + $Message)",
		"}",
		"New-Item -ItemType Directory -Force -Path (Split-Path -Parent $LogPath) | Out-Null",
		"Set-Content -LiteralPath $LogPath -Value (\"[apply-update] start \" + (Get-Date -Format 'yyyy-MM-dd HH:mm:ss'))",
		"Write-Log (\"APP_DIR=\" + $AppDir)",
		"Write-Log (\"STAGE_DIR=\" + $StageDir)",
		"Write-Log (\"EXE_PATH=\" + $ExePath)",
		"try {",
		"Set-Content -LiteralPath ($LogPath + '.ready') -Value 'ready'",
	}
	lines = append(lines, stopLines...)
	lines = append(lines, []string{
		"$exitDeadline = (Get-Date).AddSeconds(120)",
		"while (Get-Process -Id $CurrentPid -ErrorAction SilentlyContinue) {",
		"  if ((Get-Date) -ge $exitDeadline) { throw 'Timed out waiting for application process to exit' }",
		"  Write-Log 'waiting for current pid to exit'",
		"  Start-Sleep -Seconds 1",
		"}",
		"Write-Log 'copying staged files'",
		"function Copy-UpdateTree([string]$Source, [string]$Destination) {",
		"  New-Item -ItemType Directory -Force -Path $Destination | Out-Null",
		"  foreach ($item in (Get-ChildItem -LiteralPath $Source -Force)) {",
		"    if ($Source -eq $StageDir -and $item.Name -in @('apply-update.ps1', 'apply-update.log', 'apply-update.log.ready', 'apply-update.log.launcher')) { continue }",
		"    $target = Join-Path $Destination $item.Name",
		"    if ($item.PSIsContainer) {",
		"      Copy-UpdateTree $item.FullName $target",
		"      continue",
		"    }",
		"    Write-Log ('copying ' + $item.FullName + ' -> ' + $target)",
		"    for ($attempt = 1; $attempt -le 10; $attempt++) {",
		"      try {",
		"        Copy-Item -LiteralPath $item.FullName -Destination $target -Force -ErrorAction Stop",
		"        break",
		"      } catch {",
		"        Write-Log ('copy failed, attempt ' + $attempt + ': ' + $target + ': ' + $_.Exception.Message)",
		"        if ($attempt -eq 10) { throw }",
		"        Start-Sleep -Seconds 1",
		"      }",
		"    }",
		"  }",
		"}",
		"Copy-UpdateTree $StageDir $AppDir",
		"Write-Log 'copy finished'",
		"Write-Log 'restarting application'",
	}...)
	lines = append(lines, restartLines...)
	lines = append(lines, "Write-Log 'restart command dispatched'",
		fmt.Sprintf("Write-UpdateEvent %d 'Information' %s", updateInstalled, powerShellQuote(updateEventMessage(appID, "Versiunea "+version+" a fost instalata cu succes; repornirea a fost efectuata."))),
		"} catch {",
		fmt.Sprintf("Write-UpdateEvent %d 'Error' (%s + $_.Exception.Message)", updateFailed, powerShellQuote(updateEventMessage(appID, "Instalarea/repornirea versiunii "+version+" a esuat: "))),
		"Write-Log ($_ | Out-String)", "exit 1", "} finally {", "if ($TaskName) { & schtasks.exe /Delete /TN $TaskName /F | Out-Null }", "}")
	return strings.Join(lines, "\r\n") + "\r\n"
}

// A task launched by Task Scheduler survives WinSW stopping its process tree.
// Direct child processes (even with a new process group) do not provide this.
func launchWindowsServiceUpdateTask(taskName, scriptPath, logPath string) error {
	// Register an on-demand task with no time trigger. Explicit battery settings
	// matter on laptops: Task Scheduler otherwise may refuse or stop the update.
	arguments := `-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "` + scriptPath + `"`
	command := "$ErrorActionPreference = 'Stop'; " +
		"$action = New-ScheduledTaskAction -Execute ([System.IO.Path]::Combine($PSHOME, 'powershell.exe')) -Argument " + powerShellQuote(arguments) + "; " +
		"$settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit (New-TimeSpan -Minutes 10); " +
		"Register-ScheduledTask -TaskName " + powerShellQuote(taskName) + " -Action $action -Settings $settings -User 'SYSTEM' -RunLevel Highest -Force | Out-Null"
	register := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", command)
	configureUpdateProcess(register)
	output, err := register.CombinedOutput()
	if err != nil {
		return fmt.Errorf("create independent service updater: %w: %s", err, output)
	}
	defer exec.Command("schtasks.exe", "/Delete", "/TN", taskName, "/F").Run()
	output, err = exec.Command("schtasks.exe", "/Run", "/TN", taskName).CombinedOutput()
	if err != nil {
		return fmt.Errorf("start independent service updater: %w: %s", err, output)
	}
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-deadline.C:
			// Stop a delayed task before allowing the application to continue.
			_ = exec.Command("schtasks.exe", "/End", "/TN", taskName).Run()
			return fmt.Errorf("service updater startup timed out; inspect %s", logPath)
		case <-ticker.C:
			if _, err := os.Stat(logPath + ".ready"); err == nil {
				return nil
			}
		}
	}
}

func launchWindowsUpdateProcess(scriptPath, appDir, logPath string) error {
	// Leave evidence even when PowerShell fails before executing the script.
	if err := os.WriteFile(logPath, []byte("[apply-update] launcher starting PowerShell\r\n"), 0o600); err != nil {
		return err
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", scriptPath)
	cmd.Dir = appDir
	configureUpdateProcess(cmd)
	launchLog, err := os.OpenFile(logPath+".launcher", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer launchLog.Close()
	cmd.Stdout, cmd.Stderr = launchLog, launchLog
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			return updateHandoffError(err, logPath)
		case <-deadline.C:
			_ = cmd.Process.Kill()
			return fmt.Errorf("updater startup timed out; inspect %s.launcher", logPath)
		case <-ticker.C:
			if _, err := os.Stat(logPath + ".ready"); err == nil {
				return nil
			}
		}
	}
}

func updateHandoffError(processErr error, logPath string) error {
	status := "exit code 0, but the script did not confirm startup"
	if processErr != nil {
		status = processErr.Error()
	}
	output, readErr := os.ReadFile(logPath + ".launcher")
	detail := strings.TrimSpace(string(output))
	if readErr != nil {
		detail = "cannot read PowerShell output: " + readErr.Error()
	} else if detail == "" {
		detail = "PowerShell produced no diagnostic output"
	}
	return fmt.Errorf("updater exited before handoff (%s): %s; inspect %s and %s.launcher", status, detail, logPath, logPath)
}

func launchUnixArchiveUpdate(stageDir, appDir, exePath, configPath, appID, version string) error {
	scriptPath := filepath.Join(stageDir, "apply-update.sh")
	service, err := detectUnixUpdateService()
	if err != nil {
		return err
	}
	body := unixArchiveUpdateScript(stageDir, appDir, exePath, configPath, appID, version)
	// The helper waits for this process to drain, and lives outside its service.
	wait := fmt.Sprintf("deadline=120\nwhile kill -0 %d 2>/dev/null; do\n  [ \"$deadline\" -gt 0 ] || exit 1\n  deadline=$((deadline - 1))\n  sleep 1\ndone", os.Getpid())
	before := wait
	if service.kind != "" {
		before = service.stopCommand() + "\n" + wait
	}
	body = strings.Replace(body, "sleep 1\n", before+"\n", 1)
	if service.kind != "" {
		start := strings.Index(body, "nohup ")
		end := strings.Index(body[start:], "logger -t") + start
		body = body[:start] + service.startCommand() + "\n" + body[end:]
	} else {
		args := updateRestartArgs(os.Args[1:], configPath)
		restart := "nohup " + shellCommand(append([]string{exePath}, args...)...) + " >/dev/null 2>&1 &"
		body = strings.Replace(body, "nohup \"$EXE_PATH\" -config \"$CONFIG_PATH\" >/dev/null 2>&1 &", restart, 1)
	}
	if err := os.WriteFile(scriptPath, []byte(body), 0o755); err != nil {
		return err
	}
	if service.kind != "" {
		return launchUnixServiceUpdater(service, scriptPath)
	}
	cmd := exec.Command("/bin/sh", scriptPath)
	configureUpdateProcess(cmd)
	cmd.Dir = appDir
	return cmd.Start()
}

func unixArchiveUpdateScript(stageDir, appDir, exePath, configPath, appID, version string) string {
	return strings.Join([]string{
		"#!/bin/sh",
		"set -eu",
		fmt.Sprintf("APP_DIR=%s", shellQuotePath(appDir)),
		fmt.Sprintf("STAGE_DIR=%s", shellQuotePath(stageDir)),
		fmt.Sprintf("EXE_PATH=%s", shellQuotePath(exePath)),
		fmt.Sprintf("CONFIG_PATH=%s", shellQuotePath(configPath)),
		fmt.Sprintf("EVENT_SOURCE=%s", shellQuotePath(updateEventSource)),
		fmt.Sprintf("SUCCESS_MESSAGE=%s", shellQuotePath(fmt.Sprintf("event=%d %s", updateInstalled, updateEventMessage(appID, "Versiunea "+version+" a fost instalata cu succes; repornirea a fost efectuata.")))),
		fmt.Sprintf("FAILURE_MESSAGE=%s", shellQuotePath(fmt.Sprintf("event=%d %s", updateFailed, updateEventMessage(appID, "Instalarea/repornirea versiunii "+version+" a esuat.")))),
		`trap 'result=$?; if [ "$result" -ne 0 ]; then logger -t "$EVENT_SOURCE" -p user.err "$FAILURE_MESSAGE" || true; fi' EXIT`,
		"sleep 1",
		"cp -R \"$STAGE_DIR\"/. \"$APP_DIR\"/",
		"chmod +x \"$EXE_PATH\" || true",
		"nohup \"$EXE_PATH\" -config \"$CONFIG_PATH\" >/dev/null 2>&1 &",
		"restart_pid=$!",
		"sleep 1",
		"kill -0 \"$restart_pid\"",
		`logger -t "$EVENT_SOURCE" -p user.info "$SUCCESS_MESSAGE" || true`,
	}, "\n") + "\n"
}

func shellQuotePath(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func powerShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
