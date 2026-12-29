package wisemedcron

import (
	"bytes"
	"context"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"wisemed-labreaders/readersv3/core/module"
	"wisemed-labreaders/readersv3/shared/apibridge"
	"wisemed-labreaders/readersv3/shared/appmeta"
)

//go:embed dashboard.html
var dashboard []byte

type Module struct {
	rt       module.Runtime
	engine   *Engine
	settings Settings
}

func New() module.Module     { return &Module{} }
func (m *Module) ID() string { return "wisemed-cron" }
func (m *Module) Init(rt module.Runtime) error {
	m.rt = rt
	b, err := json.Marshal(rt.ModuleSettings(m.ID()))
	if err != nil {
		return err
	}
	if err = json.Unmarshal(b, &m.settings); err != nil {
		return err
	}
	defaults(&m.settings)
	m.settings.Path = rt.ResolvePath(m.settings.Path)
	for alias, path := range m.settings.Scripts {
		m.settings.Scripts[alias] = rt.ResolvePath(path)
	}
	for client, token := range m.settings.Tokens {
		if client == "" || len(token) < 32 {
			return fmt.Errorf("cron tokens need named clients and >=32 characters")
		}
	}
	for c, endpoint := range m.settings.Channels {
		u, e := url.Parse(endpoint.URL)
		if e != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return fmt.Errorf("invalid channel endpoint %s", c)
		}
	}
	page := bytes.Replace(dashboard, []byte("{{version}}"), []byte(html.EscapeString(appmeta.CurrentVersion())), 1)
	rt.RegisterService("help-page-guard", m.requireLogin)
	rt.Handle("/cron/", m.requireLogin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})))
	rt.Handle("/api/cron/", http.HandlerFunc(m.handle))
	rt.AddMenu(module.MenuEntry{ID: "wisemed-cron", Group: "primary", Label: "Cron · coadă și statistici", Path: "/cron/", Order: 1})
	return nil
}
func (m *Module) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		owner, _, _, _ := m.identity(r)
		if !strings.HasPrefix(owner, "session:") {
			http.Redirect(w, r, "/settings/reader?cron_login=1", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (m *Module) Start(ctx context.Context) error {
	e, err := Open(m.settings)
	if err != nil {
		return err
	}
	svc, _ := m.rt.Service("wisemed-api")
	e.wiseAPI, _ = svc.(scheduledAPI)
	m.engine = e
	m.rt.RegisterService("wisemed-cron-engine", e)
	defer e.Close()
	return e.Run(ctx)
}

// Engine is published through Runtime's synchronized registry; handlers never race startup.
func (m *Module) getEngine() *Engine {
	v, ok := m.rt.Service("wisemed-cron-engine")
	if !ok {
		return nil
	}
	e, _ := v.(*Engine)
	return e
}
func (m *Module) identity(r *http.Request) (owner, client, ip string, admin bool) {
	if p, ok := apibridge.PrincipalFrom(r.Context()); ok {
		return "wsm:" + p.TenantID + ":" + p.Subject, p.Subject, p.SourceIP, false
	}
	ip, _, _ = net.SplitHostPort(r.RemoteAddr)
	if ip == "" {
		ip = r.RemoteAddr
	}
	auth := r.Header.Get("Authorization")
	if auth != "" {
		if !strings.HasPrefix(auth, "Bearer ") {
			return "", "", ip, false
		}
		token := strings.TrimPrefix(auth, "Bearer ")
		for c, t := range m.settings.Tokens {
			if subtle.ConstantTimeCompare([]byte(token), []byte(t)) == 1 {
				return "token:" + c, c, ip, false
			}
		}
		return "", "", ip, false
	}
	if svc, ok := m.rt.Service("local-http-control"); ok {
		if sessions, ok := svc.(interface {
			SessionIdentity(*http.Request) (string, bool, bool)
		}); ok {
			user, a, valid := sessions.SessionIdentity(r)
			if valid {
				return "session:" + user, user, ip, a
			}
		}
	}
	return "", "", ip, false
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return fmt.Errorf("one JSON object required")
	}
	return nil
}
func (m *Module) handle(w http.ResponseWriter, r *http.Request) {
	owner, client, ip, admin := m.identity(r)
	fail := func(code int, msg string) { writeJSON(w, code, map[string]any{"error": msg}) }
	if owner == "" {
		fail(401, "authentication required")
		return
	}
	if r.Method != "GET" {
		if origin := r.Header.Get("Origin"); origin != "" {
			u, e := url.Parse(origin)
			if e != nil || u.Host != r.Host {
				fail(403, "same origin required")
				return
			}
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			fail(415, "application/json required")
			return
		}
	}
	e := m.getEngine()
	if e == nil {
		fail(503, "scheduler starting")
		return
	}
	if err := e.Health(); err != nil {
		fail(503, err.Error())
		return
	}
	for _, key := range []string{"from", "to"} {
		if value := r.URL.Query().Get(key); value != "" {
			if _, err := time.Parse(time.RFC3339, value); err != nil {
				fail(400, "from/to must be RFC3339 timestamps")
				return
			}
		}
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/cron/")
	switch {
	case path == "jobs" && r.Method == "POST":
		var j Job
		if err := decode(w, r, &j); err != nil {
			fail(400, err.Error())
			return
		}
		out, err := e.Add(j, owner, client, ip)
		if err != nil {
			fail(400, err.Error())
			return
		}
		writeJSON(w, 201, out)
	case path == "jobs" && r.Method == "GET":
		view := e.View(owner, admin)
		jobs := []*Job{}
		for _, j := range view.Jobs {
			if filterJob(j, r) {
				summary := clone(j)
				for i := range summary.Steps {
					summary.Steps[i].Response = ""
					summary.Steps[i].Stderr = ""
					summary.Steps[i].Headers = nil
					summary.Steps[i].Body = ""
					summary.Steps[i].Args = nil
					summary.Steps[i].Params = nil
				}
				summary.Input = nil
				jobs = append(jobs, summary)
			}
		}
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if offset < 0 {
			offset = 0
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit < 1 || limit > 200 {
			limit = 100
		}
		if offset > len(jobs) {
			offset = len(jobs)
		}
		w.Header().Set("X-Total-Count", strconv.Itoa(len(jobs)))
		writeJSON(w, 200, jobs[offset:min(offset+limit, len(jobs))])
	case path == "stats" && r.Method == "GET":
		stats := map[string]map[string]int{"state": {}, "client": {}, "ip": {}, "hour": {}}
		for _, j := range e.View(owner, admin).Jobs {
			if !filterJob(j, r) {
				continue
			}
			stats["state"][j.State]++
			stats["client"][j.Client]++
			stats["ip"][j.IP]++
			stats["hour"][j.Created.UTC().Format("2006-01-02T15:00:00Z")]++
		}
		writeJSON(w, 200, stats)
	case path == "notifications" && r.Method == "GET":
		writeJSON(w, 200, e.View(owner, admin).Deliveries)
	case path == "audit" && r.Method == "GET":
		writeJSON(w, 200, e.View(owner, admin).Audit)
	case strings.HasPrefix(path, "jobs/"):
		parts := strings.Split(path, "/")
		if len(parts) == 4 && parts[2] == "steps" && r.Method == "GET" {
			for _, j := range e.View(owner, admin).Jobs {
				if j.ID == parts[1] {
					for _, st := range j.Steps {
						if st.ID == parts[3] {
							writeJSON(w, 200, st)
							return
						}
					}
				}
			}
			fail(404, "step not found")
			return
		}
		if len(parts) == 2 && r.Method == "GET" {
			for _, j := range e.View(owner, admin).Jobs {
				if j.ID == parts[1] {
					for i := range j.Steps {
						if len(j.Steps[i].Stderr) > 8192 {
							j.Steps[i].Stderr = j.Steps[i].Stderr[:8192]
							j.Steps[i].Truncated = true
						}
						if len(j.Steps[i].Response) > 8192 {
							j.Steps[i].Response = j.Steps[i].Response[:8192]
							j.Steps[i].Truncated = true
						}
					}
					writeJSON(w, 200, j)
					return
				}
			}
			fail(404, "job not found")
			return
		}
		if len(parts) == 3 && r.Method == "POST" {
			var in struct {
				At time.Time `json:"at"`
			}
			if err := decode(w, r, &in); err != nil {
				fail(400, err.Error())
				return
			}
			if err := e.Change(parts[1], owner, admin, parts[2], in.At); err != nil {
				fail(409, err.Error())
				return
			}
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
		fail(405, "unsupported method or action")
	default:
		fail(404, "unknown cron endpoint")
	}
}
func filterJob(j *Job, r *http.Request) bool {
	q := r.URL.Query()
	if v := q.Get("client"); v != "" && v != j.Client {
		return false
	}
	if v := q.Get("ip"); v != "" && v != j.IP {
		return false
	}
	if v := q.Get("state"); v != "" && v != j.State {
		return false
	}
	if v := q.Get("from"); v != "" {
		at, _ := time.Parse(time.RFC3339, v)
		if j.Created.Before(at) {
			return false
		}
	}
	if v := q.Get("to"); v != "" {
		at, _ := time.Parse(time.RFC3339, v)
		if j.Created.After(at) {
			return false
		}
	}
	return true
}
