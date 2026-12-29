// Package wisemedcron implements a durable, single-instance job scheduler.
package wisemedcron

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"
)

type Schedule struct {
	Mode    string    `json:"mode"`
	At      time.Time `json:"at,omitempty"`
	Minutes int       `json:"minutes,omitempty"`
}
type Notice struct {
	Success  bool              `json:"success"`
	Error    bool              `json:"error"`
	Mode     string            `json:"mode"`
	Minutes  int               `json:"minutes,omitempty"`
	Morning  string            `json:"morning,omitempty"`
	Timezone string            `json:"timezone,omitempty"`
	Channels map[string]string `json:"channels"`
}

// Routes are relative to the configured API. No absolute URL, query,
// parent traversal, escaping or header override is accepted from jobs.
var apiRoute = regexp.MustCompile(`^(/[a-zA-Z0-9_-]+)+$`)

type Step struct {
	Params         json.RawMessage   `json:"params,omitempty"`
	Stderr         string            `json:"stderr,omitempty"`
	ID             string            `json:"id"`
	DependsOn      []string          `json:"depends_on,omitempty"`
	Kind           string            `json:"kind"`
	Target         string            `json:"target"`
	Method         string            `json:"method,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	Body           string            `json:"body,omitempty"`
	Args           []string          `json:"args,omitempty"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
	State          string            `json:"state"`
	Started        *time.Time        `json:"started,omitempty"`
	Finished       *time.Time        `json:"finished,omitempty"`
	Response       string            `json:"response,omitempty"`
	StatusCode     int               `json:"status_code,omitempty"`
	Error          string            `json:"error,omitempty"`
	Truncated      bool              `json:"truncated,omitempty"`
}
type Job struct {
	ID          string         `json:"id"`
	Key         string         `json:"idempotency_key,omitempty"`
	Name        string         `json:"name"`
	Client      string         `json:"client"`
	Owner       string         `json:"owner"`
	IP          string         `json:"ip"`
	Created     time.Time      `json:"created"`
	Due         time.Time      `json:"due"`
	Finished    *time.Time     `json:"finished,omitempty"`
	State       string         `json:"state"`
	Input       map[string]any `json:"input,omitempty"`
	Schedule    Schedule       `json:"schedule"`
	Notify      Notice         `json:"notify"`
	Steps       []Step         `json:"steps"`
	Parallelism int            `json:"parallelism,omitempty"`
}
type Delivery struct {
	ID        string     `json:"id"`
	JobID     string     `json:"job_id"`
	Owner     string     `json:"owner"`
	Channel   string     `json:"channel"`
	Recipient string     `json:"recipient"`
	Due       time.Time  `json:"due"`
	State     string     `json:"state"`
	Attempts  int        `json:"attempts"`
	Error     string     `json:"error,omitempty"`
	Sent      *time.Time `json:"sent,omitempty"`
}
type Audit struct {
	At     time.Time `json:"at"`
	JobID  string    `json:"job_id"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
}
type snapshot struct {
	Jobs       []*Job      `json:"jobs"`
	Deliveries []*Delivery `json:"deliveries"`
	Audit      []Audit     `json:"audit"`
}
type Endpoint struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}
type Settings struct {
	Path           string              `json:"path"`
	Workers        int                 `json:"workers"`
	Tokens         map[string]string   `json:"tokens"`
	AllowedOrigins []string            `json:"allowed_origins"`
	Scripts        map[string]string   `json:"scripts"`
	PHP            string              `json:"php"`
	Channels       map[string]Endpoint `json:"channels"`
}

func defaults(s *Settings) {
	if s.Path == "" {
		s.Path = "./cron.db"
	}
	if s.Workers == 0 {
		s.Workers = 4
	}
	if s.PHP == "" {
		s.PHP = "php"
	}
}
func terminal(s string) bool {
	return s == "success" || s == "error" || s == "cancelled" || s == "unknown" || s == "blocked"
}
func clone[T any](v T) T { b, _ := json.Marshal(v); var out T; _ = json.Unmarshal(b, &out); return out }
func due(s Schedule, now time.Time) (time.Time, error) {
	switch s.Mode {
	case "", "immediate":
		return now, nil
	case "at":
		if s.At.IsZero() {
			return now, fmt.Errorf("at requires RFC3339 timestamp")
		}
		return s.At, nil
	case "batch":
		if s.Minutes < 1 || s.Minutes > 10080 {
			return now, fmt.Errorf("minutes must be 1..10080")
		}
		d := time.Duration(s.Minutes) * time.Minute
		return now.UTC().Truncate(d).Add(d), nil
	}
	return now, fmt.Errorf("invalid schedule mode")
}
func noticeDue(n Notice, now time.Time) (time.Time, error) {
	switch n.Mode {
	case "", "immediate":
		return now, nil
	case "batch":
		return due(Schedule{Mode: "batch", Minutes: n.Minutes}, now)
	case "morning":
		loc, e := time.LoadLocation(n.Timezone)
		if e != nil {
			return now, e
		}
		h, e := time.Parse("15:04", n.Morning)
		if e != nil {
			return now, e
		}
		d := now.In(loc).AddDate(0, 0, 1)
		return time.Date(d.Year(), d.Month(), d.Day(), h.Hour(), h.Minute(), 0, 0, loc), nil
	}
	return now, fmt.Errorf("invalid notification mode")
}
func (s Settings) validateTarget(target string) error {
	u, e := url.Parse(target)
	if e != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("invalid HTTP target")
	}
	for _, v := range s.AllowedOrigins {
		if strings.TrimRight(v, "/") == u.Scheme+"://"+u.Host {
			return nil
		}
	}
	return fmt.Errorf("HTTP origin not allowed")
}
func validate(j *Job, s Settings, now time.Time) error {
	if strings.TrimSpace(j.Name) == "" || len(j.Name) > 256 || len(j.Key) > 256 {
		return fmt.Errorf("name required (max 256); key max 256")
	}
	if len(j.Steps) < 1 || len(j.Steps) > 100 {
		return fmt.Errorf("steps must be 1..100")
	}
	if j.Parallelism == 0 {
		j.Parallelism = s.Workers
	}
	if j.Parallelism < 1 || j.Parallelism > s.Workers {
		return fmt.Errorf("parallelism must be 1..workers")
	}
	var e error
	j.Due, e = due(j.Schedule, now)
	if e != nil {
		return e
	}
	if _, e = noticeDue(j.Notify, now); e != nil {
		return e
	}
	for c, r := range j.Notify.Channels {
		if r == "" || s.Channels[c].URL == "" {
			return fmt.Errorf("unconfigured channel or empty recipient: %s", c)
		}
	}
	ids := map[string]int{}
	for i := range j.Steps {
		st := &j.Steps[i]
		if st.ID == "" || len(st.ID) > 64 || strings.ContainsAny(st.ID, ". /{}") {
			return fmt.Errorf("invalid step id")
		}
		if _, ok := ids[st.ID]; ok {
			return fmt.Errorf("duplicate step")
		}
		ids[st.ID] = i
		if len(st.Target) > 8192 {
			return fmt.Errorf("target too long")
		}
		switch st.Kind {
		case "http":
			if e = s.validateTarget(st.Target); e != nil {
				return e
			}
			if st.Method == "" {
				st.Method = "GET"
			}
			switch st.Method {
			case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD":
			default:
				return fmt.Errorf("invalid method")
			}
		case "wisemed":
			if !apiRoute.MatchString(st.Target) || len(st.Headers) != 0 || len(st.Args) != 0 || st.Body != "" || len(st.Params) == 0 || st.Params[0] != '{' || !json.Valid(st.Params) {
				return fmt.Errorf("invalid WiseMED API route or parameters")
			}
			switch st.Method {
			case "POST", "PUT", "PATCH", "DELETE":
			default:
				return fmt.Errorf("unsupported WiseMED API method")
			}
		case "php":
			if s.Scripts[st.Target] == "" {
				return fmt.Errorf("unknown script alias")
			}
		default:
			return fmt.Errorf("kind must be http, php or wisemed")
		}
		if st.TimeoutSeconds == 0 {
			st.TimeoutSeconds = 60
		}
		if st.TimeoutSeconds < 1 || st.TimeoutSeconds > 3600 {
			return fmt.Errorf("timeout must be 1..3600")
		}
		st.State = "queued"
		st.Started = nil
		st.Finished = nil
		st.Response = ""
		st.Stderr = ""
		st.Error = ""
		st.StatusCode = 0
		st.Truncated = false
	}
	colors := map[string]int{}
	var visit func(string) error
	visit = func(id string) error {
		i, ok := ids[id]
		if !ok {
			return fmt.Errorf("missing dependency %s", id)
		}
		if colors[id] == 1 {
			return fmt.Errorf("dependency cycle")
		}
		if colors[id] == 2 {
			return nil
		}
		colors[id] = 1
		for _, d := range j.Steps[i].DependsOn {
			if e := visit(d); e != nil {
				return e
			}
		}
		colors[id] = 2
		return nil
	}
	for id := range ids {
		if e := visit(id); e != nil {
			return e
		}
	}
	return nil
}
