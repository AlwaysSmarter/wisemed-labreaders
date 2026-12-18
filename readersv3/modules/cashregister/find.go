package cashregister

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

type FindRequest struct {
	Port       string `json:"port"`
	Exhaustive bool   `json:"exhaustive"`
	TimeoutMS  int    `json:"timeout_ms,omitempty"`
}
type FindMatch struct {
	Type          string `json:"type"`
	BaudRate      int    `json:"baud_rate"`
	DataBits      int    `json:"data_bits"`
	Parity        string `json:"parity"`
	StopBits      string `json:"stop_bits"`
	Serial        string `json:"serial,omitempty"`
	ReportedModel string `json:"reported_model,omitempty"`
	DeviceError   string `json:"device_error,omitempty"`
}
type FindStatus struct {
	ID      string      `json:"id"`
	Port    string      `json:"port"`
	State   string      `json:"state"`
	Tried   int         `json:"tried"`
	Total   int         `json:"total"`
	Current *FindMatch  `json:"current,omitempty"`
	Matches []FindMatch `json:"matches"`
	Error   string      `json:"error,omitempty"`
}
type findJob struct {
	status FindStatus
	owner  string
	cancel context.CancelFunc
}

func findCandidates(port string, timeout int) []Device {
	out := []Device{}
	seen := map[string]bool{}
	add := func(baud, bits int, parity, stop string) {
		for _, kind := range []string{"datecs-ro", "daisy-ro"} {
			key := fmt.Sprintf("%d/%d/%s/%s/%s", baud, bits, parity, stop, kind)
			if seen[key] {
				continue
			}
			seen[key] = true
			model := "dp25-ro-2018"
			if kind == "daisy-ro" {
				model = "daisy-compact-m-ro"
			}
			out = append(out, Device{Type: kind, Model: model, Port: port, BaudRate: baud, DataBits: bits, Parity: parity, StopBits: stop, TimeoutMS: timeout, Encoding: "windows-1250", Enabled: true})
		}
	}
	rates := []int{9600, 115200, 19200, 38400, 57600, 4800, 2400, 1200}
	for _, baud := range rates {
		add(baud, 8, "none", "1")
	}
	for _, baud := range rates {
		for _, bits := range []int{8, 7, 6, 5} {
			for _, parity := range []string{"none", "even", "odd"} {
				for _, stop := range []string{"1", "2", "1.5"} {
					add(baud, bits, parity, stop)
				}
			}
		}
	}
	return out
}
func findMatch(d Device) FindMatch {
	return FindMatch{Type: d.Type, BaudRate: d.BaudRate, DataBits: d.DataBits, Parity: d.Parity, StopBits: d.StopBits}
}
func probeFind(ctx context.Context, c *client, d Device) (FindMatch, bool) {
	out := findMatch(d)
	c.daisy = d.Type == "daisy-ro"
	data := "\t"
	statusLen := 8
	if c.daisy {
		data = ""
		statusLen = 6
	}
	// Two independently sequenced, checksum-validated replies are required.
	for attempt := 0; attempt < 2; attempt++ {
		r, err := c.wireCommand(ctx, 90, data)
		if len(r.status) != statusLen || len(r.fields) == 0 {
			return out, false
		}
		serial, model := "", ""
		if c.daisy {
			raw, _ := daisyRaw(r)
			parts := strings.Split(raw, ",")
			if len(parts) == 5 && strings.TrimSpace(parts[3]) == "9" {
				serial = strings.TrimSpace(parts[4])
			}
		} else if len(r.fields) >= 8 {
			serial = r.fields[7]
			model = r.fields[1]
		}
		if attempt > 0 && out.Serial != "" && serial != out.Serial {
			return out, false
		}
		out.Serial = serial
		out.ReportedModel = model
		if err != nil {
			out.DeviceError = err.Error()
		}
	}
	return out, true
}
func (e *Engine) claimFindPort(port string) (func(), error) {
	if !e.mu.TryLock() {
		return nil, fmt.Errorf("device operations are active; retry discovery when idle")
	}
	defer e.mu.Unlock()
	if e.closed {
		return nil, fmt.Errorf("service stopped")
	}
	if e.findPorts == nil {
		e.findPorts = map[string]bool{}
	}
	for p := range e.findPorts {
		if samePort(p, port) {
			return nil, fmt.Errorf("discovery already running on this port")
		}
	}
	if len(e.findPorts) >= 4 {
		return nil, fmt.Errorf("maximum four simultaneous port scans")
	}
	for _, d := range e.devices {
		if samePort(d.config.Port, port) {
			var n int
			if err := e.db.QueryRow(`SELECT count(*) FROM cash_operations WHERE device=? AND state IN ('queued','sending','unknown','recovering','cancelling','retrying')`, d.config.ID).Scan(&n); err != nil {
				return nil, err
			}
			if n > 0 {
				return nil, fmt.Errorf("finish or recover the receipt before scanning this port")
			}
		}
	}
	e.findPorts[port] = true
	for _, d := range e.devices {
		if samePort(d.config.Port, port) {
			d.finding = true
			if d.client != nil {
				d.client.port.Close()
				d.client = nil
			}
		}
	}
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		delete(e.findPorts, port)
		for _, d := range e.devices {
			if samePort(d.config.Port, port) {
				d.finding = false
			}
		}
	}, nil
}
func (m *Module) startFind(owner string, req FindRequest) (FindStatus, error) {
	req.Port = strings.TrimSpace(req.Port)
	if req.Port == "" || !validText(req.Port, 256) {
		return FindStatus{}, fmt.Errorf("serial port is required")
	}
	if req.TimeoutMS == 0 {
		req.TimeoutMS = 600
	}
	if req.TimeoutMS < 250 || req.TimeoutMS > 2000 {
		return FindStatus{}, fmt.Errorf("timeout_ms must be 250..2000")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping || m.ctx.Err() != nil {
		return FindStatus{}, fmt.Errorf("service stopping")
	}
	release, err := m.engine.claimFindPort(req.Port)
	if err != nil {
		return FindStatus{}, err
	}
	idBytes := make([]byte, 16)
	if _, err = rand.Read(idBytes); err != nil {
		release()
		return FindStatus{}, err
	}
	candidates := findCandidates(req.Port, req.TimeoutMS)
	ctx, cancel := context.WithTimeout(m.ctx, 30*time.Minute)
	job := &findJob{owner: owner, cancel: cancel, status: FindStatus{ID: hex.EncodeToString(idBytes), Port: req.Port, State: "running", Total: len(candidates), Matches: []FindMatch{}}}
	m.findMu.Lock()
	if m.findJobs == nil {
		m.findJobs = map[string]*findJob{}
	}
	if len(m.findJobs) >= 32 {
		for id, old := range m.findJobs {
			if old.status.State != "running" {
				delete(m.findJobs, id)
				break
			}
		}
	}
	m.findJobs[job.status.ID] = job
	initial := job.status
	m.findMu.Unlock()
	m.tasks.Add(1)
	go func() {
		defer m.tasks.Done()
		defer cancel()
		final := "not_found"
		lastError := ""
		for _, d := range candidates {
			if ctx.Err() != nil {
				final = "cancelled"
				break
			}
			current := findMatch(d)
			m.findMu.Lock()
			job.status.Current = &current
			m.findMu.Unlock()
			c, err := m.engine.open(d)
			matched := false
			var result FindMatch
			if err == nil {
				attemptCtx, stop := context.WithTimeout(ctx, time.Duration(req.TimeoutMS*2+200)*time.Millisecond)
				result, matched = probeFind(attemptCtx, c, d)
				stop()
				c.port.Close()
			} else {
				lastError = err.Error()
			}
			m.findMu.Lock()
			job.status.Tried++
			if matched {
				job.status.Matches = append(job.status.Matches, result)
			}
			m.findMu.Unlock()
			if matched {
				final = "found"
				if !req.Exhaustive {
					break
				}
			}
		}
		if ctx.Err() != nil {
			final = "cancelled"
		}
		release()
		m.findMu.Lock()
		job.status.State = final
		job.status.Current = nil
		if final == "not_found" {
			job.status.Error = lastError
		}
		m.findMu.Unlock()
	}()
	return initial, nil
}
func (m *Module) findStatus(owner, id string, cancel bool) (FindStatus, bool) {
	m.findMu.Lock()
	defer m.findMu.Unlock()
	job := m.findJobs[id]
	if job == nil || job.owner != owner {
		return FindStatus{}, false
	}
	if cancel {
		job.cancel()
	}
	s := job.status
	s.Matches = append([]FindMatch{}, s.Matches...)
	return s, true
}
