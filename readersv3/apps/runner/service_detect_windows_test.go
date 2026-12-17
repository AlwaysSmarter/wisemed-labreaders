//go:build windows

package runner

import (
	"errors"
	"testing"
)

func prepareServiceIdentityTest(t *testing.T) {
	t.Helper()
	// Initialize Once normally; tests replace only the resulting state.
	currentRunsAsService()
	detected, pid, name, detectionErr, lookup := updateServiceDetected, updateServicePID, updateServiceName, updateServiceErr, lookupUpdateServiceName
	t.Cleanup(func() {
		updateServiceDetected, updateServicePID, updateServiceName, updateServiceErr, lookupUpdateServiceName = detected, pid, name, detectionErr, lookup
	})
	updateServiceDetected, updateServicePID, updateServiceName, updateServiceErr = true, 15704, "", nil
}

func TestServiceIdentityRetriesTransientSCMLookup(t *testing.T) {
	prepareServiceIdentityTest(t)
	calls := 0
	lookupUpdateServiceName = func(pid uint32) (string, error) {
		calls++
		if pid != 15704 {
			t.Fatalf("unexpected PID %d", pid)
		}
		if calls == 1 {
			return "", errors.New("SCM has not published the service PID yet")
		}
		return "wisemed-siui-bridge-local", nil
	}
	if !currentRunsAsService() || calls != 0 {
		t.Fatal("mode detection must not query SCM identity")
	}
	if _, err := currentUpdateServiceName(); err == nil {
		t.Fatal("expected initial lookup failure")
	}
	for i := 0; i < 2; i++ {
		name, err := currentUpdateServiceName()
		if err != nil || name != "wisemed-siui-bridge-local" {
			t.Fatalf("name=%q err=%v", name, err)
		}
	}
	if calls != 2 {
		t.Fatalf("lookup calls=%d; cache only successful resolution", calls)
	}
}

func TestNativeServiceUsesSCMNameBeforeStartingModules(t *testing.T) {
	prepareServiceIdentityTest(t)
	lookupUpdateServiceName = func(uint32) (string, error) {
		t.Fatal("native SCM identity must not require PID enumeration")
		return "", nil
	}
	rememberNativeServiceName([]string{"custom-installed-service", "extra argument"})
	rememberNativeServiceName(nil)
	rememberNativeServiceName([]string{""})
	name, err := currentUpdateServiceName()
	if err != nil || name != "custom-installed-service" {
		t.Fatalf("name=%q err=%v", name, err)
	}
}
