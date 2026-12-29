package wisemedcron

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type scheduledAPI interface {
	CallScheduledAPI(context.Context, string, string, []byte, string) (int, error)
}

type Engine struct {
	wiseAPI    scheduledAPI
	mu         sync.Mutex
	db         *sql.DB
	data       snapshot
	settings   Settings
	active     map[string]context.CancelFunc
	fatal      error
	wg         sync.WaitGroup
	notifyBusy bool
}

func Open(s Settings) (*Engine, error) {
	defaults(&s)
	if s.Workers < 1 || s.Workers > 64 {
		return nil, errors.New("workers must be 1..64")
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", s.Path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	e := &Engine{db: db, settings: s, active: map[string]context.CancelFunc{}}
	fail := func(err error) (*Engine, error) { db.Close(); return nil, err }
	// Exclusive mode retains the file lock after commit: a second scheduler cannot recover live work.
	for _, q := range []string{"PRAGMA busy_timeout=1000", "PRAGMA journal_mode=DELETE", "PRAGMA locking_mode=EXCLUSIVE", "PRAGMA synchronous=FULL", "CREATE TABLE IF NOT EXISTS cron_state (id INTEGER PRIMARY KEY CHECK(id=1), body BLOB NOT NULL)"} {
		if _, err = db.Exec(q); err != nil {
			return fail(err)
		}
	}
	var b []byte
	err = db.QueryRow("SELECT body FROM cron_state WHERE id=1").Scan(&b)
	if err != nil && err != sql.ErrNoRows {
		return fail(err)
	}
	if len(b) > 0 {
		if err = json.Unmarshal(b, &e.data); err != nil {
			return fail(err)
		}
	}
	now := time.Now()
	for _, j := range e.data.Jobs {
		for i := range j.Steps {
			st := &j.Steps[i]
			if st.State == "running" {
				st.State = "unknown"
				st.Error = "service interrupted; external outcome unknown"
				st.Finished = &now
			}
		}
		e.settle(j, now)
	}
	for _, d := range e.data.Deliveries {
		if d.State == "sending" {
			d.State = "pending"
			d.Error = "interrupted delivery; retry uses same idempotency key"
		}
	}
	if err = e.save(); err != nil {
		return fail(err)
	}
	_ = os.Chmod(s.Path, 0600)
	return e, nil
}
func (e *Engine) Close() error { return e.db.Close() }
func (e *Engine) save() error {
	b, err := json.Marshal(e.data)
	if err == nil {
		_, err = e.db.Exec("INSERT INTO cron_state(id,body) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", b)
	}
	if err != nil {
		e.fatal = err
	}
	return err
}
func (e *Engine) Add(j Job, owner, client, ip string) (*Job, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.fatal != nil {
		return nil, e.fatal
	}
	if j.Key != "" {
		for _, old := range e.data.Jobs {
			if old.Owner == owner && old.Key == j.Key {
				return clone(old), nil
			}
		}
	}
	now := time.Now()
	if err := validate(&j, e.settings, now); err != nil {
		return nil, err
	}
	for _, st := range j.Steps {
		if st.Kind == "wisemed" && (e.wiseAPI == nil || owner != "token:"+client || e.settings.Tokens[client] == "") {
			return nil, errors.New("WiseMED API requires a configured API client")
		}
	}
	j.ID = uuid.NewString()
	j.Owner = owner
	j.Client = client
	j.IP = ip
	j.Created = now
	j.State = "queued"
	j.Finished = nil
	e.data.Jobs = append(e.data.Jobs, &j)
	e.audit(j.ID, owner, "created")
	if err := e.save(); err != nil {
		return nil, err
	}
	return clone(&j), nil
}
func (e *Engine) audit(id, actor, action string) {
	e.data.Audit = append(e.data.Audit, Audit{At: time.Now(), JobID: id, Actor: actor, Action: action})
}
func (e *Engine) Change(id, owner string, admin bool, action string, at time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.fatal != nil {
		return e.fatal
	}
	for _, j := range e.data.Jobs {
		if j.ID != id || (j.Owner != owner && !admin) {
			continue
		}
		if terminal(j.State) {
			return errors.New("job already terminal")
		}
		switch action {
		case "postpone":
			if j.State != "queued" || !at.After(time.Now()) {
				return errors.New("only queued jobs can be postponed to a future time")
			}
			j.Due = at
		case "cancel":
			now := time.Now()
			for i := range j.Steps {
				st := &j.Steps[i]
				if st.State == "queued" {
					st.State = "cancelled"
					st.Finished = &now
				}
				if cancel := e.active[j.ID+"/"+st.ID]; cancel != nil {
					cancel()
				}
			}
			j.State = "cancelling"
			e.settle(j, now)
		default:
			return errors.New("unknown action")
		}
		e.audit(id, owner, action)
		return e.save()
	}
	return errors.New("job not found")
}
func (e *Engine) View(owner string, admin bool) snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := snapshot{Jobs: []*Job{}, Deliveries: []*Delivery{}, Audit: []Audit{}}
	ids := map[string]bool{}
	for _, j := range e.data.Jobs {
		if admin || j.Owner == owner {
			out.Jobs = append(out.Jobs, j)
			ids[j.ID] = true
		}
	}
	for _, d := range e.data.Deliveries {
		if ids[d.JobID] {
			out.Deliveries = append(out.Deliveries, d)
		}
	}
	for _, a := range e.data.Audit {
		if ids[a.JobID] {
			out.Audit = append(out.Audit, a)
		}
	}
	return clone(out)
}
func (e *Engine) settle(j *Job, now time.Time) {
	if terminal(j.State) {
		return
	}
	for changed := true; changed; {
		changed = false
		for i := range j.Steps {
			st := &j.Steps[i]
			if st.State != "queued" {
				continue
			}
			for _, dep := range st.DependsOn {
				for _, other := range j.Steps {
					if other.ID == dep && terminal(other.State) && other.State != "success" {
						st.State = "blocked"
						st.Error = "dependency did not succeed"
						st.Finished = &now
						changed = true
					}
				}
			}
		}
	}
	state := "success"
	for _, st := range j.Steps {
		if !terminal(st.State) {
			return
		}
		if st.State == "error" || st.State == "blocked" {
			state = "error"
		}
	}
	for _, st := range j.Steps {
		if st.State == "unknown" {
			state = "unknown"
		}
	}
	if j.State == "cancelling" {
		state = "cancelled"
	}
	j.State = state
	j.Finished = &now
	e.audit(j.ID, "scheduler", state)
	if (state == "success" && !j.Notify.Success) || (state != "success" && !j.Notify.Error) {
		return
	}
	at, _ := noticeDue(j.Notify, now)
	for c, r := range j.Notify.Channels {
		e.data.Deliveries = append(e.data.Deliveries, &Delivery{ID: uuid.NewString(), JobID: j.ID, Owner: j.Owner, Channel: c, Recipient: r, Due: at, State: "pending"})
	}
}
func (e *Engine) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer e.wg.Wait()
	defer cancel()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			if err := e.dispatch(ctx); err != nil {
				return err
			}
		}
	}
}
func (e *Engine) dispatch(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.fatal != nil {
		return e.fatal
	}
	now := time.Now()
	for _, j := range e.data.Jobs {
		if terminal(j.State) || j.State == "cancelling" || j.Due.After(now) {
			continue
		}
		running := 0
		for _, st := range j.Steps {
			if st.State == "running" {
				running++
			}
		}
		for i := range j.Steps {
			if len(e.active) >= e.settings.Workers || running >= j.Parallelism {
				break
			}
			st := &j.Steps[i]
			if st.State != "queued" {
				continue
			}
			ready := true
			for _, dep := range st.DependsOn {
				for _, other := range j.Steps {
					if other.ID == dep && other.State != "success" {
						ready = false
					}
				}
			}
			if !ready {
				continue
			}
			st.State = "running"
			st.Started = &now
			j.State = "running"
			if err := e.save(); err != nil {
				return err
			}
			key := j.ID + "/" + st.ID
			work, cancel := context.WithTimeout(ctx, time.Duration(st.TimeoutSeconds)*time.Second)
			e.active[key] = cancel
			running++
			job := clone(*j)
			step := clone(*st)
			e.wg.Add(1)
			go func() {
				defer e.wg.Done()
				defer cancel()
				result := e.execute(work, job, step)
				e.mu.Lock()
				defer e.mu.Unlock()
				delete(e.active, key)
				for x := range j.Steps {
					if j.Steps[x].ID == result.ID {
						if j.State == "cancelling" {
							result.State = "cancelled"
							result.Error = "cancel requested; external effects may have occurred"
						} else if ctx.Err() != nil {
							result.State = "unknown"
							result.Error = "shutdown during execution; external outcome unknown"
						}
						j.Steps[x] = result
						break
					}
				}
				e.settle(j, time.Now())
				_ = e.save()
			}()
		}
	}
	if !e.notifyBusy {
		batch := []*Delivery{}
		var first *Delivery
		for _, d := range e.data.Deliveries {
			if d.State != "pending" || d.Due.After(now) {
				continue
			}
			if first == nil {
				first = d
			}
			if d.Owner == first.Owner && d.Channel == first.Channel && d.Recipient == first.Recipient && d.Due.Equal(first.Due) {
				batch = append(batch, d)
				if len(batch) >= 100 {
					break
				}
			}
		}
		if len(batch) > 0 {
			for _, d := range batch {
				d.State = "sending"
				d.Attempts++
			}
			if err := e.save(); err != nil {
				return err
			}
			e.notifyBusy = true
			payload := e.notificationPayload(batch)
			e.wg.Add(1)
			go func() {
				defer e.wg.Done()
				err := e.deliver(ctx, clone(batch), payload)
				e.mu.Lock()
				defer e.mu.Unlock()
				now := time.Now()
				for _, d := range batch {
					if err == nil {
						d.State = "sent"
						d.Sent = &now
						d.Error = ""
					} else {
						d.Error = err.Error()
						d.State = "pending"
						d.Due = now.Add(time.Duration(1<<min(d.Attempts, 10)) * time.Minute)
						if d.Attempts >= 8 {
							d.State = "failed"
						}
					}
				}
				e.notifyBusy = false
				_ = e.save()
			}()
		}
	}
	return nil
}
func (e *Engine) notificationPayload(ds []*Delivery) []byte {
	jobs := []map[string]any{}
	for _, d := range ds {
		for _, j := range e.data.Jobs {
			if j.ID == d.JobID {
				jobs = append(jobs, map[string]any{"delivery_id": d.ID, "job_id": j.ID, "name": j.Name, "client": j.Client, "state": j.State, "finished": j.Finished})
			}
		}
	}
	b, _ := json.Marshal(map[string]any{"channel": ds[0].Channel, "recipient": ds[0].Recipient, "jobs": jobs})
	return b
}
func (e *Engine) Health() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.fatal != nil {
		return fmt.Errorf("persistence failure: %w", e.fatal)
	}
	return nil
}
