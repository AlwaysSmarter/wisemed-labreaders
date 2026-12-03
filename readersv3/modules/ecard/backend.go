package ecard

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

type backend interface {
	Call(context.Context, map[string]interface{}, func(string) (string, error)) (Reply, error)
	Close()
}
type processBackend struct {
	eventSink func(Reply)
	cmd       *exec.Cmd
	in        io.WriteCloser
	out       *bufio.Scanner
	close     sync.Once
	cancel    context.CancelFunc
	stopOnce  sync.Once
	stopDir   string
	stopFile  string
}

func newBackend(parent context.Context, id string, s Settings) (backend, error) {
	if runtime.GOOS != "windows" {
		return nil, errors.New("SDK requires Windows and .NET Framework 4.8")
	}
	dll := "Ceas.eCard.SDK.dll"
	if id == "thinkit-1.3.1.4" {
		dll = "titCeas.eCard.SDK.dll"
	}
	path := filepath.Join(s.SDKRoot, id, dll)
	if _, e := os.Stat(path); e != nil {
		return nil, errors.New("SDK payload missing")
	}
	ctx, cancel := context.WithCancel(parent)
	args := []string{path}
	if id == "cnas-wrapper-1.0.0.0" {
		args = append(args, "--cnas-wrapper")
	}
	cmd := exec.CommandContext(ctx, filepath.Join(s.HostDir, "ECardHost.exe"), args...)
	cmd.Dir = s.HostDir
	stopDir, e := os.MkdirTemp("", "wisemed-ecard-stop-")
	if e != nil {
		cancel()
		return nil, e
	}
	started := false
	defer func() {
		if !started {
			_ = os.RemoveAll(stopDir)
		}
	}()
	stopFile := filepath.Join(stopDir, "stop")
	cmd.Env = append(os.Environ(), "CEAS_UM_LOCAL=0", "WISEMED_ECARD_STOP_FILE="+stopFile)
	in, e := cmd.StdinPipe()
	if e != nil {
		cancel()
		return nil, e
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		cancel()
		return nil, e
	}
	cmd.Stderr = io.Discard
	if e = cmd.Start(); e != nil {
		cancel()
		return nil, e
	}
	started = true
	p := &processBackend{cmd: cmd, in: in, out: bufio.NewScanner(out), cancel: cancel, stopDir: stopDir, stopFile: stopFile}
	p.out.Buffer(make([]byte, 65536), 2<<20)
	return p, nil
}
func (p *processBackend) SetEventSink(sink func(Reply)) { p.eventSink = sink }

// Ask the SDK to stop first, so a keypad operation can release its reader.
// A stuck/native SDK still has a bounded fallback to process termination.
func (p *processBackend) stop() {
	p.stopOnce.Do(func() {
		if p.stopFile == "" || os.WriteFile(p.stopFile, nil, 0600) != nil {
			p.cancel()
			return
		}
		time.AfterFunc(1500*time.Millisecond, p.cancel)
	})
}
func (p *processBackend) Close() {
	p.close.Do(func() {
		p.stop()
		_ = p.in.Close()
		_ = p.cmd.Wait()
		p.cancel()
		if p.stopDir != "" {
			_ = os.RemoveAll(p.stopDir)
		}
	})
}
func (p *processBackend) Call(ctx context.Context, request map[string]interface{}, pin func(string) (string, error)) (Reply, error) {
	stop := context.AfterFunc(ctx, p.stop)
	defer stop()
	if e := json.NewEncoder(p.in).Encode(request); e != nil {
		return Reply{}, errors.New("host_write_failed")
	}
	for p.out.Scan() {
		var r Reply
		if e := json.Unmarshal(p.out.Bytes(), &r); e != nil {
			return Reply{}, errors.New("invalid_host_response")
		}
		if r.Event != "" && p.eventSink != nil {
			p.eventSink(r)
		}
		if r.Event == "pin" {
			v, e := pin(r.Prompt)
			if e != nil {
				return Reply{}, e
			}
			if e = json.NewEncoder(p.in).Encode(map[string]string{"value": v}); e != nil {
				return Reply{}, errors.New("pin_delivery_failed")
			}
			v = ""
			continue
		}
		if r.Event != "" {
			continue
		}
		if !r.OK && r.Message == "" {
			r.Message = errorDescription(r.Code, r.SDKCode)
		}
		return r, nil
	}
	return Reply{}, errors.New("host_exited_or_timed_out")
}
