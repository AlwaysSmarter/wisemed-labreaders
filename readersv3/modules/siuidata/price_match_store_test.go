package siuidata

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

type priceCountingAI struct{ calls atomic.Int32 }

func (p *priceCountingAI) ProposePrice(context.Context, settings, string, string, []priceService) (priceProposal, int64, error) {
	p.calls.Add(1)
	return priceProposal{Reason: "Fără echivalent"}, 10, nil
}
func TestPricePersistentRestart(t *testing.T) {
	cfg := testPostgresSettings(t)
	cfg.AIAPIKey = "test"
	cfg.AIWorkers = 1
	m, _ := newTestModule(t, cfg)
	ai := &priceCountingAI{}
	m.priceAI = ai
	j := priceTestJob(t)
	j.ID = uuid.NewString()
	j.owner = "operator"
	j.created = time.Now()
	j.Filename = "prices.xlsx"
	j.persistent = true
	j.State = "running"
	j.Rows[0].Name = "Consult neurologie inițial"
	j.Rows[2].Name = "Ecografie particulară"
	if e := m.savePriceJob(j); e != nil {
		t.Fatal(e)
	}
	if e := m.matchPriceRows(context.Background(), j, cfg, []int{0}); e != nil {
		t.Fatal(e)
	}
	if ai.calls.Load() != 1 {
		t.Fatal("expected one initial call")
	}
	// A crash after saving the AI answer but before updating the row must
	// reuse the answer rather than bill the same pending row again.
	c0 := priceEffectiveContext(j, j.Rows[1])
	if _, _, _, e := m.cachedPriceProposal(context.Background(), j, cfg, j.Rows[1].Name, c0, priceCandidates(j, c0)); e != nil {
		t.Fatal(e)
	}
	// New module has no in-memory jobs. Simulate an interrupted persisted run.
	restarted, _ := newTestModule(t, cfg)
	resumedAI := &priceCountingAI{}
	restarted.priceAI = resumedAI
	loaded, e := restarted.loadPriceJob(context.Background(), j.ID, j.owner)
	if e != nil {
		t.Fatal(e)
	}
	if loaded.State != "cancelled" || loaded.Processed != 1 || !reflect.DeepEqual(j.original, loaded.original) {
		t.Fatal("checkpoint not restored")
	}
	if _, e = restarted.loadPriceJob(context.Background(), j.ID, "other-owner"); e == nil {
		t.Fatal("cross-owner load allowed")
	}
	unlock, e := restarted.lockPriceJob(context.Background(), j.ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.lockPriceJob(context.Background(), j.ID); e == nil {
		t.Fatal("duplicate processor allowed")
	}
	unlock()
	loaded.State = "running"
	restarted.workMu.Lock()
	restarted.running++
	restarted.workWG.Add(1)
	restarted.workMu.Unlock()
	restarted.runPriceMatch(context.Background(), loaded, cfg)
	if loaded.State != "complete" || loaded.Processed != 3 || resumedAI.calls.Load() != 1 {
		t.Fatalf("resume state=%s processed=%d paid=%d", loaded.State, loaded.Processed, resumedAI.calls.Load())
	}
	// Same inputs in a different workbook reuse all cached proposals.
	next := priceTestJob(t)
	next.Rows[0].Name = j.Rows[0].Name
	next.Rows[2].Name = j.Rows[2].Name
	next.ID = uuid.NewString()
	next.owner = j.owner
	next.created = time.Now()
	next.Filename = "second.xlsx"
	next.persistent = true
	next.State = "running"
	if e = m.savePriceJob(next); e != nil {
		t.Fatal(e)
	}
	m.workMu.Lock()
	m.running++
	m.workWG.Add(1)
	m.workMu.Unlock()
	m.runPriceMatch(context.Background(), next, cfg)
	if next.State != "complete" || ai.calls.Load() != 2 || next.Tokens != 0 {
		t.Fatalf("cache missed: state=%s calls=%d tokens=%d", next.State, ai.calls.Load(), next.Tokens)
	}
	loaded.Rows[0].Status = "manual"
	loaded.Rows[0].Code = "1C"
	loaded.Revision++
	if e = restarted.savePriceJob(loaded); e != nil {
		t.Fatal(e)
	}
	saved, e := m.loadPriceJob(context.Background(), loaded.ID, j.owner)
	if e != nil {
		t.Fatal(e)
	}
	if saved.Rows[0].Status != "manual" || saved.Rows[0].Code != "1C" {
		t.Fatal("manual edit lost")
	}
	if _, e = priceExport(saved, "matched"); e != nil {
		t.Fatal("restored workbook export", e)
	}
	summaries, e := m.listPriceJobs(context.Background(), j.owner, 0)
	if e != nil || len(summaries) != 2 {
		t.Fatal("history", summaries, e)
	}
	other, e := m.listPriceJobs(context.Background(), "other-owner", 0)
	if e != nil || len(other) != 0 {
		t.Fatal("history leaked")
	}
	stale, e := m.loadPriceJob(context.Background(), loaded.ID, j.owner)
	if e != nil {
		t.Fatal(e)
	}
	if e = m.savePriceJob(saved); e != nil {
		t.Fatal(e)
	}
	if e = m.savePriceJob(stale); e == nil {
		t.Fatal("stale overwrite accepted")
	}
	// Context changes must not reuse a semantically different evaluation.
	c := loaded.Contexts[0]
	key := priceCacheKey(loaded, cfg, "x", c, loaded.Services)
	c.Specialty = "OTHER"
	if priceCacheKey(loaded, cfg, "x", c, loaded.Services) == key {
		t.Fatal("specialty omitted")
	}
	c = loaded.Contexts[0]
	cfg.AIReasoningEffort = "high"
	if priceCacheKey(loaded, cfg, "x", c, loaded.Services) == key {
		t.Fatal("effort omitted")
	}
}

func TestPriceIgnoredExport(t *testing.T) {
	for _, group := range []bool{false, true} {
		j := priceTestJob(t)
		ai := &priceCountingAI{}
		m := &Module{priceAI: ai, running: 1}
		m.workWG.Add(1)
		if group {
			j.Contexts[0].Ignore = true
		} else {
			j.Rows[1].Status = "ignored"
			j.Processed = 1
		}
		j.State = "running"
		m.runPriceMatch(context.Background(), j, defaultSettings())
		if group && (ai.calls.Load() != 0 || len(priceMissingServices(j)) != 0) {
			t.Fatal("ignored group evaluated")
		}
		if j.State != "complete" || j.Processed != len(j.Rows) {
			t.Fatal("ignored progress")
		}
		raw, e := priceExport(j, "matched")
		if e != nil {
			t.Fatal(e)
		}
		original, e := openPriceWorkbook(j.original)
		if e != nil {
			t.Fatal(e)
		}
		defer original.Close()
		exported, e := openPriceWorkbook(raw)
		if e != nil {
			t.Fatal(e)
		}
		defer exported.Close()
		before, _ := original.GetRows(j.sheet)
		after, _ := exported.GetRows(j.sheet)
		if !reflect.DeepEqual(before[2], after[2]) {
			t.Fatalf("ignored row changed: %v / %v", before[2], after[2])
		}
		if group && !reflect.DeepEqual(before, after) {
			t.Fatal("ignored group changed")
		}
	}
}

func TestPriceConcurrentCache(t *testing.T) {
	cfg := testPostgresSettings(t)
	cfg.AIAPIKey = "test"
	m, _ := newTestModule(t, cfg)
	ai := &priceCountingAI{}
	m.priceAI = ai
	j := priceTestJob(t)
	j.persistent = true
	j.owner = "operator"
	c := priceEffectiveContext(j, j.Rows[1])
	candidates := priceCandidates(j, c)
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			_, _, _, err := m.cachedPriceProposal(context.Background(), j, cfg, j.Rows[1].Name, c, candidates)
			results <- err
		}()
	}
	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if ai.calls.Load() != 1 {
		t.Fatalf("identical concurrent requests billed %d times", ai.calls.Load())
	}
}
