package monitor

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

type detectedProcess struct {
	App     App
	Process Process
}

func discoverProcesses(ctx context.Context) ([]detectedProcess, error) {
	ps, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil, err
	}
	var result []detectedProcess
	var problems []error
	for _, p := range ps {
		exe, e := p.ExeWithContext(ctx)
		if e != nil {
			if name, err := p.NameWithContext(ctx); err == nil && knownExecutable(name) != "" {
				problems = append(problems, fmt.Errorf("nu pot verifica executabilul procesului %d (%s)", p.Pid, name))
			}
			continue
		}
		if knownExecutable(exe) == "" {
			continue
		}
		args, e := p.CmdlineSliceWithContext(ctx)
		if e != nil {
			problems = append(problems, fmt.Errorf("nu pot verifica argumentele procesului %d", p.Pid))
			continue
		}
		cwd, e := p.CwdWithContext(ctx)
		if e != nil || cwd == "" {
			cwd = filepath.Dir(exe)
		}
		a, ok := readApp(exe, ConfigFromArgs(args, cwd))
		if !ok {
			continue
		}
		created, e := p.CreateTimeWithContext(ctx)
		if e != nil {
			problems = append(problems, fmt.Errorf("nu pot verifica identitatea procesului %d", p.Pid))
			continue
		}
		result = append(result, detectedProcess{a, Process{PID: p.Pid, Created: created, Executable: exe}})
	}
	if ctx.Err() != nil {
		problems = append(problems, ctx.Err())
	}
	return result, errors.Join(problems...)
}

func verifiedProcess(ctx context.Context, a App, ref Process) (*process.Process, error) {
	p, err := process.NewProcessWithContext(ctx, ref.PID)
	if err != nil {
		return nil, err
	}
	exe, err := p.ExeWithContext(ctx)
	if err != nil {
		return nil, err
	}
	created, err := p.CreateTimeWithContext(ctx)
	if err != nil {
		return nil, err
	}
	if canonical(exe) != canonical(fallback(ref.Executable, a.Executable)) || created != ref.Created {
		return nil, fmt.Errorf("identitatea procesului %d s-a schimbat; operație anulată", ref.PID)
	}
	return p, nil
}

// Control always re-discovers the target before acting, and verifies PID creation
// time and executable before sending a signal. It never uses name-wide taskkill.
func Control(ctx context.Context, selected App, action string, roots []string) error {
	if action != "start" && action != "stop" && action != "restart" {
		return fmt.Errorf("comandă invalidă: %s", action)
	}
	apps, _ := Discover(ctx, roots)
	var a *App
	for i := range apps {
		if apps[i].Key() == selected.Key() {
			a = &apps[i]
			break
		}
	}
	if a == nil {
		return fmt.Errorf("aplicația nu mai este instalată")
	}
	if !a.Controllable() {
		return fmt.Errorf("starea aplicației nu poate fi verificată: %s", a.Details())
	}
	if a.Service != nil {
		return controlService(ctx, *a.Service, action)
	}
	if action == "start" && a.Running() {
		return nil
	}
	if action == "stop" || action == "restart" {
		for _, ref := range a.Processes {
			p, err := verifiedProcess(ctx, *a, ref)
			if err != nil {
				return err
			}
			if err = p.TerminateWithContext(ctx); err != nil {
				return fmt.Errorf("oprire proces: %w", err)
			}
			deadline := time.Now().Add(8 * time.Second)
			for time.Now().Before(deadline) {
				alive, _ := p.IsRunningWithContext(ctx)
				if !alive {
					break
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(150 * time.Millisecond):
				}
			}
			alive, _ := p.IsRunningWithContext(ctx)
			if alive {
				p, err = verifiedProcess(ctx, *a, ref)
				if err != nil {
					return err
				}
				if err = p.KillWithContext(ctx); err != nil {
					return err
				}
				for i := 0; i < 30; i++ {
					alive, _ = p.IsRunningWithContext(ctx)
					if !alive {
						break
					}
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(100 * time.Millisecond):
					}
				}
				if alive {
					return fmt.Errorf("procesul nu s-a oprit; restart anulat")
				}
			}
		}
	}
	if action == "start" || action == "restart" {
		cmd := exec.CommandContext(ctx, a.Executable, "-config", a.Config, "-headless")
		cmd.Dir = filepath.Dir(a.Executable)
		hideConsole(cmd)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("pornire: %w\n%s", err, out)
		}
	}
	return nil
}

func command(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	hideConsole(cmd)
	b, err := cmd.CombinedOutput()
	if err != nil {
		return b, fmt.Errorf("%s: %w: %s", name, err, b)
	}
	return b, nil
}
