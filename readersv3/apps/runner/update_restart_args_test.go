package runner

import (
	"reflect"
	"strings"
	"testing"
)

func TestUpdatePreservesStandaloneLaunchMode(t *testing.T) {
	got := updateRestartArgs([]string{"-config", "relative.yaml", "-headless-child", "-showlog", "--reconfigure", "-installservice=true"}, "C:\\WiseMED App\\config.yaml")
	want := []string{"-config", "C:\\WiseMED App\\config.yaml", "-headless-child", "-showlog"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%q", got)
	}
	script := windowsArchiveUpdateScript("stage", "app", "exe", "config", "log", "", "", 123, "reader", "2", got...)
	if !strings.Contains(script, `"-headless-child" "-showlog"`) || strings.Contains(script, "Start-Service") {
		t.Fatal("standalone arguments not preserved")
	}
	if got := windowsRestartCommandLine([]string{`a"b`, `C:\path\`, ""}); got != `"a\"b" "C:\path\\" ""` {
		t.Fatalf("unsafe command line %s", got)
	}
}
func TestSystemdCgroupServiceIdentity(t *testing.T) {
	for _, tc := range []struct{ data, want string }{
		{"0::/system.slice/wisemed-siui-bridge.service", "wisemed-siui-bridge.service"},
		{"1:name=systemd:/system.slice/custom.service/child", "custom.service"},
		{"0::/user.slice/user-1000.slice/user@1000.service/app.slice/wisemed-reader.service", "wisemed-reader.service"},
		{"0::/user.slice/user-1000.slice/user@1000.service/app.slice/terminal.scope", ""},
		{"0::/docker/123", ""},
	} {
		if got := systemdUnitFromCgroup(tc.data); got != tc.want {
			t.Fatalf("%q -> %q", tc.data, got)
		}
	}
}
func TestUnixManagedRestartUsesServiceManager(t *testing.T) {
	for _, service := range []unixUpdateService{
		{kind: "systemd", name: "custom-reader.service"},
		{kind: "systemd", name: "custom-reader.service", user: true},
		{kind: "launchd", name: "eu.wisemed.reader", domain: "system", plist: "/Library/LaunchDaemons/eu.wisemed.reader.plist"},
	} {
		stop, start := service.stopCommand(), service.startCommand()
		if !strings.Contains(stop, service.name) || !strings.Contains(start, service.name) || strings.Contains(start, "nohup") {
			t.Fatalf("invalid lifecycle %s %s", stop, start)
		}
		if service.user && (!strings.Contains(stop, "--user") || !strings.Contains(start, "--user")) {
			t.Fatal("lost user-service identity")
		}
	}
}
