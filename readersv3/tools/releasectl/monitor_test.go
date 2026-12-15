package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMonitorScaffoldingIsDesktopUtility(t *testing.T) {
	root := t.TempDir()
	if e := writeMonitorScaffolding(root, appInfo{ID: "wisemed-monitor"}); e != nil {
		t.Fatal(e)
	}
	e := filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if strings.HasSuffix(p, ".service") || strings.HasSuffix(p, ".winsw.xml") || strings.Contains(p, "LaunchDaemons") {
			t.Fatalf("monitor must not be a service: %s", p)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
}
func TestMonitorPureGoTargets(t *testing.T) {
	for _, goos := range []string{"windows", "linux"} {
		env, e := monitorBuildEnv(goos, "amd64")
		if e != nil || len(env) != 1 || env[0] != "CGO_ENABLED=0" {
			t.Fatalf("%v %v", env, e)
		}
	}
}

func TestMonitorLinuxInstallWithSpecialPath(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	root := t.TempDir()
	data := filepath.Join(root, "data with spaces $value %quote")
	config := filepath.Join(root, "config")
	runtimeDir := filepath.Join(root, "runtime")
	if err = os.MkdirAll(filepath.Join(runtimeDir, "deployments"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"wisemed-monitor", "wisemed-monitor.png", "deployments/config.install.yaml"} {
		if err = os.WriteFile(filepath.Join(runtimeDir, name), []byte("fixture"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []struct{ name, body string }{{"install.sh", monitorLinuxInstall}, {"uninstall.sh", monitorLinuxUninstall}} {
		path := filepath.Join(root, step.name)
		if err = os.WriteFile(path, []byte(step.body), 0755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bash, path)
		cmd.Env = append(os.Environ(), "XDG_DATA_HOME="+data, "XDG_CONFIG_HOME="+config)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", step.name, err, output)
		}
		desktop := filepath.Join(data, "applications", "wisemed-monitor.desktop")
		if step.name == "install.sh" {
			b, e := os.ReadFile(desktop)
			if e != nil {
				t.Fatal(e)
			}
			if !strings.Contains(string(b), `\$value %%quote`) {
				t.Fatalf("desktop command is not escaped: %s", b)
			}
		} else if _, e := os.Stat(desktop); !os.IsNotExist(e) {
			t.Fatal("desktop entry was not removed")
		}
	}
}
