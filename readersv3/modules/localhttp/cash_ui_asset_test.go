package localhttp

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestCashUISharedAssetBoundary(t *testing.T) {
	standalone, err := os.ReadFile("../cashregister/ui.js")
	if err != nil {
		t.Fatal(err)
	}
	shared, err := os.ReadFile("ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	expected := strings.TrimSpace(string(standalone)) + "\n\nfunction installCashControls()"
	if !strings.Contains(string(shared), expected) {
		t.Fatal("cash UI must match standalone asset and preserve the following installCashControls declaration")
	}
}

func TestSharedLoginInBrowser(t *testing.T) {
	nodePath := os.Getenv("CASH_UI_NODE_PATH")
	if nodePath == "" {
		t.Skip("set CASH_UI_NODE_PATH to node_modules containing playwright")
	}
	cmd := exec.Command("node", "testdata/login-browser.cjs")
	cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("login browser regression: %v\n%s", err, output)
	} else {
		t.Log(string(output))
	}
}
