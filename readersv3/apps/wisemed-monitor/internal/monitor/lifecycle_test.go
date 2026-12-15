//go:build !windows

package monitor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Exercise the real discovery and signal path with an isolated fake reader,
// without starting or stopping any installed WiseMED application.
func TestStandaloneStartRestartStop(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("Go compiler unavailable")
	}
	exe, cfg := fixture(t, "reader:\n  label: Monitor lifecycle fixture\nmodules:\n  local-http:\n    enabled: false\n")
	source := filepath.Join(filepath.Dir(exe), "helper.go")
	const helper = `package main
import("flag";"os";"os/exec";"time")
func main(){cfg:=flag.String("config","","");headless:=flag.Bool("headless",false,"");flag.Parse();if *headless{cmd:=exec.Command(os.Args[0],"-config",*cfg);if cmd.Start()!=nil{os.Exit(1)};return};for{time.Sleep(time.Second)}}
`
	if err = os.WriteFile(source, []byte(helper), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(goTool, "build", "-o", exe, source)
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("helper build: %v %s", e, b)
	}
	app, _ := readApp(exe, cfg)
	roots := []string{filepath.Dir(exe)}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	current := func() []Process {
		ps, e := discoverProcesses(ctx)
		if e != nil {
			t.Fatal(e)
		}
		var refs []Process
		for _, p := range ps {
			if canonical(p.App.Executable) == canonical(exe) {
				refs = append(refs, p.Process)
			}
		}
		return refs
	}
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		ps, _ := discoverProcesses(cleanupCtx)
		for _, p := range ps {
			if canonical(p.App.Executable) == canonical(exe) {
				if proc, e := verifiedProcess(cleanupCtx, p.App, p.Process); e == nil {
					_ = proc.KillWithContext(cleanupCtx)
				}
			}
		}
	})
	if err = Control(ctx, app, "start", roots); err != nil {
		t.Fatal(err)
	}
	before := current()
	if len(before) != 1 {
		t.Fatalf("expected one helper process: %+v", before)
	}
	if err = Control(ctx, app, "start", roots); err != nil {
		t.Fatal(err)
	}
	if ps := current(); len(ps) != 1 || ps[0].PID != before[0].PID {
		t.Fatalf("Start duplicated the process: %+v", ps)
	}
	if err = Control(ctx, app, "restart", roots); err != nil {
		t.Fatal(err)
	}
	after := current()
	if len(after) != 1 || after[0].PID == before[0].PID {
		t.Fatalf("Restart did not replace the process: %+v", after)
	}
	if err = Control(ctx, app, "stop", roots); err != nil {
		t.Fatal(err)
	}
	if ps := current(); len(ps) != 0 {
		t.Fatalf("Stop left a running process: %+v", ps)
	}
}
