//go:build windows

package runner

import (
	"golang.org/x/sys/windows/svc"
	"testing"
	"time"
)

func TestWindowsServiceStopDoesNotWaitForever(t *testing.T) {
	old := emitUpdateEvent
	defer func() { emitUpdateEvent = old }()
	logged := false
	emitUpdateEvent = func(id int, _ string) { logged = id == serviceStopTimedOut }
	service := windowsService{stopTimeout: 20 * time.Millisecond}
	status := make(chan svc.Status, 4)
	started := time.Now()
	specific, code := service.waitForStop(make(chan error), status)
	if time.Since(started) > time.Second || specific || code != 0 || !logged {
		t.Fatal("stalled shutdown not bounded or explicit stop would trigger recovery")
	}
	if state := <-status; state.State != svc.StopPending || state.WaitHint == 0 || state.CheckPoint == 0 {
		t.Fatal(state)
	}
}

func TestWindowsServiceStopCompletesNormally(t *testing.T) {
	old := emitUpdateEvent
	defer func() { emitUpdateEvent = old }()
	emitUpdateEvent = func(int, string) { t.Error("clean shutdown logged timeout") }
	done := make(chan error, 1)
	done <- nil
	service := windowsService{stopTimeout: time.Second}
	specific, code := service.waitForStop(done, make(chan svc.Status, 4))
	if specific || code != 0 {
		t.Fatal("clean shutdown failed")
	}
}
