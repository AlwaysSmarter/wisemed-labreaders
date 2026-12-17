package runner

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateHandoffErrorIncludesLauncherOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apply-update.log")
	if err := os.WriteFile(path+".launcher", []byte("PowerShell startup diagnostic\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	message := updateHandoffError(nil, path).Error()
	if !strings.Contains(message, "exit code 0") || !strings.Contains(message, "PowerShell startup diagnostic") || strings.Contains(message, "<nil>") {
		t.Fatal(message)
	}
	if err := os.WriteFile(path+".launcher", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if message = updateHandoffError(nil, path).Error(); !strings.Contains(message, "no diagnostic output") {
		t.Fatal(message)
	}
}

func TestExtractUpdateArchiveReturnsAbsoluteStage(t *testing.T) {
	dir, err := os.MkdirTemp(".", "update-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	archive := filepath.Join(dir, "release.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	entry, err := z.Create("deployments/host/ECardHost.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("host")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	stage, err := extractUpdateArchive(archive)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(stage) {
		t.Fatalf("relative updater stage: %s", stage)
	}
	data, err := os.ReadFile(filepath.Join(stage, "deployments/host/ECardHost.exe"))
	if err != nil || string(data) != "host" {
		t.Fatalf("extraction failed: %q %v", data, err)
	}
}

func TestWindowsServiceUpdateStopsBeforeCopyAndRestartsOnlyService(t *testing.T) {
	script := windowsArchiveUpdateScript(`C:\stage`, `C:\app`, `C:\app\reader.exe`, `C:\app\config.yaml`, `C:\stage\apply-update.log`, "installed-service's-name", "update-task", 123, "test-reader", "2.0")
	previous := -1
	for _, step := range []string{
		"$service.Stop()",
		"$service.WaitForStatus([System.ServiceProcess.ServiceControllerStatus]::Stopped",
		"while (Get-Process -Id $CurrentPid",
		"Copy-UpdateTree $StageDir $AppDir",
		"Start-Service -Name $ServiceName -ErrorAction Stop",
		"$service.WaitForStatus([System.ServiceProcess.ServiceControllerStatus]::Running",
	} {
		index := strings.Index(script, step)
		if index <= previous {
			t.Fatalf("missing or out-of-order step %q", step)
		}
		previous = index
	}
	if strings.Contains(script, "Start-Process") {
		t.Fatal("service updater must never fall back to a standalone application")
	}
	if !strings.Contains(script, "$ServiceName = 'installed-service''s-name'") {
		t.Fatal("must preserve and quote the installed SCM identity")
	}
	if !strings.Contains(script, "} finally {\r\nif ($TaskName)") {
		t.Fatal("temporary task must be cleaned up on both success and failure")
	}
}

func TestWindowsStandaloneUpdateStillRestartsApplication(t *testing.T) {
	script := windowsArchiveUpdateScript("stage", "app", "reader.exe", "config.yaml", "update.log", "", "", 123, "test-reader", "2.0")
	if strings.Contains(script, "$service.Stop()") || strings.Contains(script, "Start-Service") {
		t.Fatal("standalone update must not control a service")
	}
	if !strings.Contains(script, "Start-Process -FilePath $ExePath") || !strings.Contains(script, "Timed out waiting for application process to exit") {
		t.Fatal("standalone updater must wait with a deadline and restart the application")
	}
}

func TestActiveConfigurationIsPreservedBeforeInstallation(t *testing.T) {
	root := t.TempDir()
	app, stage := filepath.Join(root, "app"), filepath.Join(root, "stage")
	relative := filepath.Join("deployments", "config.yaml")
	for _, dir := range []string{app, stage} {
		if err := os.MkdirAll(filepath.Join(dir, "deployments"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, relative), []byte("operator config"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := preserveActiveUpdateConfig(stage, app, filepath.Join(app, relative)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(stage, relative)); !os.IsNotExist(err) {
		t.Fatal("release would replace active config")
	}
	if data, err := os.ReadFile(filepath.Join(app, relative)); err != nil || string(data) != "operator config" {
		t.Fatal("active config was changed")
	}
	outside := filepath.Join(root, "outside.yaml")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := preserveActiveUpdateConfig(stage, app, outside); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("external config touched")
	}
}
