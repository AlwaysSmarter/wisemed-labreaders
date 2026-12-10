package main

import (
	"strings"
	"testing"
)

func TestCronServiceAndInstallerIdentity(t *testing.T) {
	app := appInfo{ID: "wisemed-cron", BinaryName: "wisemed-cron", ServiceName: serviceNameForApp("wisemed-cron"), SupportsHeadless: true}
	m := runtimeManifest{App: app}
	if app.ServiceName != "wisemed-cron" {
		t.Fatal(app.ServiceName)
	}
	if s := renderSystemdService(m); !strings.Contains(s, "User=wisemed-cron") || strings.Contains(s, "-headless") {
		t.Fatal(s)
	}
	if !strings.Contains(renderLinuxInstallHelper(app), "useradd --system") {
		t.Fatal("missing service account")
	}
	if strings.Contains(renderWixSource(m), "B220-wisemed-cron") || strings.Contains(renderWixBundleSource(m), "94D8-wisemed-cron") {
		t.Fatal("invalid installer UUID")
	}
}
