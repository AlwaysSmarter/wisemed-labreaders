package wisemedcron

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func openTest(t *testing.T, s Settings) *Engine {
	t.Helper()
	if s.Path == "" {
		s.Path = filepath.Join(t.TempDir(), "cron.db")
	}
	e, err := Open(s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return e
}
func job(target string) Job {
	return Job{Name: "test", Steps: []Step{{ID: "first", Kind: "http", Target: target}}}
}
func runTest(t *testing.T, e *Engine) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}
func awaitJob(t *testing.T, e *Engine, id string) *Job {
	t.Helper()
	end := time.Now().Add(5 * time.Second)
	for time.Now().Before(end) {
		for _, j := range e.View("a", false).Jobs {
			if j.ID == id && terminal(j.State) {
				return j
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timeout")
	return nil
}
func TestCascadeAndParallelLimit(t *testing.T) {
	var active, maxActive atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := maxActive.Load(); n > old; old = maxActive.Load() {
			if maxActive.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
		if r.URL.Path == "/finish" && r.URL.Query().Get("id") != "42" {
			t.Error("missing dependency result")
		}
		w.Write([]byte(`{"id":42}`))
	}))
	defer server.Close()
	e := openTest(t, Settings{Workers: 2, AllowedOrigins: []string{server.URL}})
	j := job(server.URL)
	j.Steps = append(j.Steps, Step{ID: "second", Kind: "http", Target: server.URL}, Step{ID: "third", Kind: "http", Target: server.URL + "/finish?id={{steps.first.json.id}}", DependsOn: []string{"first", "second"}})
	out, err := e.Add(j, "a", "client", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	runTest(t, e)
	got := awaitJob(t, e, out.ID)
	if got.State != "success" || got.Steps[2].State != "success" {
		t.Fatalf("%+v", got)
	}
	if maxActive.Load() != 2 {
		t.Fatalf("max concurrency %d", maxActive.Load())
	}
}
func TestIsolationIdempotencyAndActions(t *testing.T) {
	e := openTest(t, Settings{AllowedOrigins: []string{"https://example.org"}})
	j := job("https://example.org")
	j.Key = "same"
	j.Schedule = Schedule{Mode: "at", At: time.Now().Add(time.Hour)}
	a, err := e.Add(j, "a", "client", "ip")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := e.Add(j, "a", "client", "ip")
	if a.ID != b.ID {
		t.Fatal("not idempotent")
	}
	if len(e.View("b", false).Jobs) != 0 {
		t.Fatal("owner isolation")
	}
	if e.Change(a.ID, "b", false, "cancel", time.Time{}) == nil {
		t.Fatal("cross-owner mutation")
	}
	if err = e.Change(a.ID, "a", false, "postpone", time.Now().Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = e.Change(a.ID, "a", false, "cancel", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if e.View("a", false).Jobs[0].State != "cancelled" {
		t.Fatal("cancel failed")
	}
}
func TestRecoveryAndSingleInstance(t *testing.T) {
	s := Settings{Path: filepath.Join(t.TempDir(), "cron.db"), AllowedOrigins: []string{"https://example.org"}}
	e, err := Open(s)
	if err != nil {
		t.Fatal(err)
	}
	j := job("https://example.org")
	j.Steps = append(j.Steps, Step{ID: "next", Kind: "http", Target: "https://example.org", DependsOn: []string{"first"}})
	_, err = e.Add(j, "a", "client", "ip")
	if err != nil {
		t.Fatal(err)
	}
	if other, err := Open(s); err == nil {
		other.Close()
		t.Fatal("second instance admitted")
	}
	e.data.Jobs[0].State = "running"
	e.data.Jobs[0].Steps[0].State = "running"
	if err = e.save(); err != nil {
		t.Fatal(err)
	}
	e.Close()
	e, err = Open(s)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	got := e.View("a", false).Jobs[0]
	if got.State != "unknown" || got.Steps[1].State != "blocked" {
		t.Fatalf("recovery %+v", got)
	}
}
func TestValidationAndSchedule(t *testing.T) {
	s := Settings{Workers: 4, AllowedOrigins: []string{"https://example.org"}}
	j := job("https://example.org")
	j.Steps[0].DependsOn = []string{"first"}
	if validate(&j, s, time.Now()) == nil {
		t.Fatal("cycle accepted")
	}
	j = job("https://evil.org")
	if validate(&j, s, time.Now()) == nil {
		t.Fatal("origin accepted")
	}
	now := time.Date(2026, 12, 8, 10, 2, 0, 0, time.UTC)
	at, err := due(Schedule{Mode: "batch", Minutes: 5}, now)
	if err != nil || at.Minute() != 5 {
		t.Fatal(at, err)
	}
	at, err = noticeDue(Notice{Mode: "morning", Morning: "08:30", Timezone: "Europe/Bucharest"}, now)
	if err != nil || at.Day() != 9 || at.Hour() != 8 {
		t.Fatal(at, err)
	}
}
func TestNotificationsAndFailureBlocking(t *testing.T) {
	var deliveries atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]any
		if json.NewDecoder(r.Body).Decode(&p) != nil || p["recipient"] != "test" || r.Header.Get("Idempotency-Key") == "" {
			t.Error("bad notification")
		}
		deliveries.Add(1)
		w.WriteHeader(204)
	}))
	defer provider.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "failed", 500) }))
	defer server.Close()
	e := openTest(t, Settings{AllowedOrigins: []string{server.URL}, Channels: map[string]Endpoint{"email": {URL: provider.URL}}})
	j := job(server.URL)
	j.Notify = Notice{Error: true, Channels: map[string]string{"email": "test"}}
	j.Steps = append(j.Steps, Step{ID: "next", Kind: "http", Target: server.URL, DependsOn: []string{"first"}})
	out, err := e.Add(j, "a", "client", "ip")
	if err != nil {
		t.Fatal(err)
	}
	runTest(t, e)
	got := awaitJob(t, e, out.ID)
	if got.State != "error" || got.Steps[1].State != "blocked" {
		t.Fatal(got)
	}
	end := time.Now().Add(time.Second)
	for deliveries.Load() == 0 && time.Now().Before(end) {
		time.Sleep(10 * time.Millisecond)
	}
	if deliveries.Load() != 1 {
		t.Fatal("notification not delivered")
	}
}
func TestTemplatesAndLimits(t *testing.T) {
	j := Job{Input: map[string]any{"name": "a&b"}, Steps: []Step{{ID: "a", Response: `{"id":"a b"}`}}}
	st := Step{DependsOn: []string{"a"}}
	out, err := resolve("?x={{input.name}}&y={{steps.a.json.id}}", j, st, true)
	if err != nil || out != "?x=a%26b&y=a+b" {
		t.Fatal(out, err)
	}
	if _, err = resolve("{{input.missing}}", j, st, false); err == nil {
		t.Fatal("missing value accepted")
	}
	var b limitedBuffer
	_, _ = b.Write([]byte(strings.Repeat("x", responseLimit+100)))
	if !b.truncated || b.b.Len() != responseLimit {
		t.Fatal("response unbounded")
	}
}

func TestPHPParametersAndRunningCancellation(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("PHP unavailable")
	}
	path := filepath.Join(t.TempDir(), "test.php")
	if err = os.WriteFile(path, []byte("<?php echo json_encode(array_slice($argv,1));"), 0600); err != nil {
		t.Fatal(err)
	}
	e := openTest(t, Settings{PHP: php, Scripts: map[string]string{"test": path}})
	j := Job{Name: "PHP args", Input: map[string]any{"value": "hello; $(false)"}, Steps: []Step{{ID: "php", Kind: "php", Target: "test", Args: []string{"{{input.value}}"}}}}
	out, err := e.Add(j, "a", "client", "ip")
	if err != nil {
		t.Fatal(err)
	}
	runTest(t, e)
	got := awaitJob(t, e, out.ID)
	if got.State != "success" || got.Steps[0].Response != `["hello; $(false)"]` {
		t.Fatal(got)
	}
}
func TestCancelActiveHTTP(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done() }))
	defer server.Close()
	e := openTest(t, Settings{AllowedOrigins: []string{server.URL}})
	out, err := e.Add(job(server.URL), "a", "client", "ip")
	if err != nil {
		t.Fatal(err)
	}
	runTest(t, e)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("not started")
	}
	if err = e.Change(out.ID, "a", false, "cancel", time.Time{}); err != nil {
		t.Fatal(err)
	}
	got := awaitJob(t, e, out.ID)
	if got.State != "cancelled" {
		t.Fatal(got)
	}
}
