package cashregister

import (
	"context"
	"fmt"
	"testing"
)

func TestFindBothProtocols(t *testing.T) {
	candidates := findCandidates("COM9", 600)
	if len(candidates) != 576 {
		t.Fatal(len(candidates))
	}
	seen := map[string]bool{}
	for _, d := range candidates {
		k := fmt.Sprint(findMatch(d))
		if seen[k] {
			t.Fatal("duplicate", k)
		}
		seen[k] = true
	}
	for _, kind := range []string{"datecs-ro", "daisy-ro"} {
		t.Run(kind, func(t *testing.T) {
			d := testDevice()
			d.Type = kind
			var c *client
			var calls map[int]int
			if kind == "daisy-ro" {
				sim := newDaisyEmulator()
				c, _ = sim.connect(d)
				calls = sim.calls
			} else {
				sim := newEmulator()
				c, _ = sim.open(d)
				calls = sim.calls
			}
			result, ok := probeFind(context.Background(), c, d)
			if !ok || result.Type != kind || result.Serial == "" {
				t.Fatalf("%+v %v", result, ok)
			}
			if calls[90] != 2 || len(calls) != 1 {
				t.Fatal("only identification permitted", calls)
			}
		})
	}
}
func TestFindAsyncAndPortReservation(t *testing.T) {
	e, _, _ := newTestEngine(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := &Module{engine: e, ctx: ctx}
	sim := newDaisyEmulator()
	e.open = func(d Device) (*client, error) {
		if d.Type != "daisy-ro" || d.BaudRate != 19200 {
			return nil, fmt.Errorf("unsupported")
		}
		return sim.connect(d)
	}
	s, err := m.startFind("owner", FindRequest{Port: "COM3"})
	if err != nil {
		t.Fatal(err)
	}
	m.tasks.Wait()
	s, ok := m.findStatus("owner", s.ID, false)
	if !ok || s.State != "found" || len(s.Matches) != 1 || s.Matches[0].BaudRate != 19200 || s.Matches[0].Type != "daisy-ro" {
		t.Fatalf("%+v", s)
	}
	if _, ok = m.findStatus("other", s.ID, false); ok {
		t.Fatal("owner isolation")
	}
	release, err := e.claimFindPort("COM3")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.claimFindPort("COM3"); err == nil {
		t.Fatal("duplicate scan")
	}
	if _, _, err = e.Reserve("owner", testReceipt()); err == nil {
		t.Fatal("receipt during scan")
	}
	release()
	if _, _, err = e.Reserve("owner", testReceipt()); err != nil {
		t.Fatal(err)
	}
	if release, err = e.claimFindPort("COM3"); err == nil {
		release()
		t.Fatal("pending receipt scan")
	}
}

func TestFindCancellation(t *testing.T) {
	e, _, _ := newTestEngine(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := &Module{engine: e, ctx: ctx}
	entered := make(chan struct{})
	resume := make(chan struct{})
	e.open = func(Device) (*client, error) { close(entered); <-resume; return nil, fmt.Errorf("cancelled") }
	s, err := m.startFind("owner", FindRequest{Port: "COM4"})
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	m.findStatus("owner", s.ID, true)
	close(resume)
	m.tasks.Wait()
	s, _ = m.findStatus("owner", s.ID, false)
	if s.State != "cancelled" {
		t.Fatal(s)
	}
	release, err := e.claimFindPort("COM4")
	if err != nil {
		t.Fatal(err)
	}
	release()
}
