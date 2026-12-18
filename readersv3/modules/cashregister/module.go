package cashregister

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"go.bug.st/serial"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"wisemed-labreaders/readersv3/core/config"
	"wisemed-labreaders/readersv3/core/module"
	"wisemed-labreaders/readersv3/shared/apibridge"
)

//go:embed dashboard.html
var dashboard []byte

//go:embed ui.js
var uiJS []byte

type Module struct {
	findMu   sync.Mutex
	findJobs map[string]*findJob
	rt       module.Runtime
	engine   *Engine
	mu       sync.Mutex
	tasks    sync.WaitGroup
	stopping bool
	ctx      context.Context
	cancel   context.CancelFunc
}

func New() module.Module     { return &Module{} }
func (m *Module) ID() string { return "cash-register" }
func (m *Module) Init(rt module.Runtime) error {
	m.rt = rt
	var settings struct {
		Path    string   `json:"path"`
		Devices []Device `json:"devices"`
	}
	b, err := json.Marshal(rt.ModuleSettings(m.ID()))
	if err != nil {
		return err
	}
	if err = json.Unmarshal(b, &settings); err != nil {
		return err
	}
	if settings.Path == "" {
		settings.Path = "./cash-register.db"
	}
	m.engine, err = Open(rt.ResolvePath(settings.Path), settings.Devices)
	if err != nil {
		return err
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	rt.RegisterService("cash-register", m)
	rt.Handle("/cash-register/ui.js", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		w.Write(uiJS)
	}))
	rt.Handle("/cash-register/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if owner, _ := m.identity(r); owner == "" {
			http.Redirect(w, r, "/settings/reader?cash_register_login=1", http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(dashboard)
	}))
	rt.Handle("/api/cash-register/", http.HandlerFunc(m.handle))
	rt.AddMenu(module.MenuEntry{ID: "cash-register", Group: "primary", Label: "Case de marcat", Path: "/cash-register/", Order: 1})
	return nil
}
func (m *Module) Start(ctx context.Context) error {
	go func() { <-ctx.Done(); m.cancel() }()
	m.engine.Run(m.ctx)
	m.mu.Lock()
	m.stopping = true
	m.mu.Unlock()
	m.tasks.Wait()
	m.engine.Close()
	return nil
}
func (m *Module) launch(fn func(context.Context)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping {
		return errors.New("service stopping")
	}
	m.tasks.Add(1)
	go func() {
		defer m.tasks.Done()
		ctx, cancel := context.WithTimeout(m.ctx, 10*time.Minute)
		defer cancel()
		fn(ctx)
	}()
	return nil
}
func (m *Module) identity(r *http.Request) (string, bool) {
	if p, ok := apibridge.PrincipalFrom(r.Context()); ok {
		return "wsm:" + p.TenantID + ":" + p.Subject, p.Admin
	}
	if v, ok := m.rt.Service("local-http-control"); ok {
		if guard, ok := v.(interface {
			SessionIdentity(*http.Request) (string, bool, bool)
		}); ok {
			user, admin, valid := guard.SessionIdentity(r)
			if valid {
				return "session:" + user, admin
			}
		}
	}
	return "", false
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("one JSON object required")
	}
	return nil
}
func (m *Module) handle(w http.ResponseWriter, r *http.Request) {
	owner, admin := m.identity(r)
	fail := func(code int, e error) { writeJSON(w, code, map[string]any{"error": e.Error()}) }
	if owner == "" {
		fail(401, errors.New("authentication required"))
		return
	}
	if r.Method != "GET" {
		if origin := r.Header.Get("Origin"); origin != "" {
			u, e := url.Parse(origin)
			if e != nil || u.Host != r.Host {
				fail(403, errors.New("same origin required"))
				return
			}
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			fail(415, errors.New("application/json required"))
			return
		}
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/cash-register/")
	if requested := r.URL.Query().Get("owner"); requested != "" {
		if !admin && requested != owner {
			fail(403, errors.New("administrator required for another owner's operation"))
			return
		}
		owner = requested
	}
	switch {
	case path == "find" && r.Method == "POST":
		if !admin {
			fail(403, errors.New("administrator required"))
			return
		}
		var req FindRequest
		if err := decode(w, r, &req); err != nil {
			fail(400, err)
			return
		}
		out, err := m.startFind(owner, req)
		if err != nil {
			fail(409, err)
			return
		}
		writeJSON(w, 202, out)
	case strings.HasPrefix(path, "find/"):
		if !admin {
			fail(403, errors.New("administrator required"))
			return
		}
		parts := strings.Split(path, "/")
		stop := len(parts) == 3 && parts[2] == "cancel" && r.Method == "POST"
		if !stop && !(len(parts) == 2 && r.Method == "GET") {
			http.NotFound(w, r)
			return
		}
		out, ok := m.findStatus(owner, parts[1], stop)
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, 200, out)
	case path == "models" && r.Method == "GET":
		writeJSON(w, 200, modelProfiles())
	case path == "devices" && r.Method == "GET":
		writeJSON(w, 200, m.engine.Status())
	case path == "devices" && r.Method == "PUT":
		if !admin {
			fail(403, errors.New("administrator required"))
			return
		}
		var settings []struct {
			Device
			ClearPassword bool `json:"clear_password"`
		}
		if err := decode(w, r, &settings); err != nil {
			fail(400, err)
			return
		}
		ds := make([]Device, len(settings))
		for i, setting := range settings {
			ds[i] = setting.Device
			if setting.ClearPassword {
				ds[i].Password = ""
			}
		}
		old := m.engine.Configs()
		for i := range ds {
			if ds[i].Password == "" && !settings[i].ClearPassword {
				for _, d := range old {
					if d.ID == ds[i].ID {
						ds[i].Password = d.Password
					}
				}
			}
		}
		err := m.engine.Configure(ds, func() error {
			return config.Update(m.rt.ConfigPath(), map[string]interface{}{"modules.cash-register.devices": ds})
		})
		if err != nil {
			fail(400, err)
			return
		}
		writeJSON(w, 200, m.engine.Status())
	case path == "ports" && r.Method == "GET":
		ports, err := serial.GetPortsList()
		if err != nil {
			fail(500, err)
			return
		}
		if ports == nil {
			ports = []string{}
		}
		writeJSON(w, 200, ports)
	case path == "test" && r.Method == "POST":
		if !admin {
			fail(403, errors.New("administrator required"))
			return
		}
		var d Device
		if err := decode(w, r, &d); err != nil {
			fail(400, err)
			return
		}
		out, err := m.engine.Test(r.Context(), d)
		if err != nil {
			writeJSON(w, 409, map[string]any{"error": err.Error(), "identity": out})
			return
		}
		writeJSON(w, 200, out)
	case strings.HasPrefix(path, "devices/") && r.Method == "POST":
		parts := strings.Split(path, "/")
		if len(parts) != 3 {
			http.NotFound(w, r)
			return
		}
		switch parts[2] {
		case "publish-product":
			if !admin {
				fail(403, errors.New("administrator required"))
				return
			}
			var request PublishRequest
			if err := decode(w, r, &request); err != nil {
				fail(400, err)
				return
			}
			out, err := m.engine.PublishProduct(r.Context(), parts[1], request)
			if err != nil {
				if out.Error == "" {
					out.Error = err.Error()
				}
				writeJSON(w, 409, out)
				return
			}
			writeJSON(w, 200, out)
		case "departments":
			out, err := m.engine.Departments(r.Context(), parts[1], m.rt.Logf)
			if err != nil {
				m.rt.Logf("cash-register device=%s action=departments error=%v", parts[1], err)
				fail(409, err)
				return
			}
			writeJSON(w, 200, out)
		case "catalog":
			var request struct {
				Start int `json:"start"`
				Limit int `json:"limit"`
			}
			if err := decode(w, r, &request); err != nil {
				fail(400, err)
				return
			}
			if request.Start == 0 {
				request.Start = 1
			}
			if request.Limit == 0 {
				request.Limit = 100
			}
			out, err := m.engine.Catalog(r.Context(), parts[1], request.Start, request.Limit)
			if err != nil {
				m.rt.Logf("cash-register device=%q action=catalog start=%d limit=%d error=%v", parts[1], request.Start, request.Limit, err)
			}
			if err != nil {
				fail(409, err)
				return
			}
			writeJSON(w, 200, out)
		case "match-services":
			if !admin {
				fail(403, errors.New("administrator required"))
				return
			}
			var request struct {
				Services []CashService `json:"services"`
			}
			if err := decode(w, r, &request); err != nil {
				fail(400, err)
				return
			}
			out, err := m.engine.MatchServices(r.Context(), parts[1], request.Services)
			if err != nil {
				fail(409, err)
				return
			}
			writeJSON(w, 200, out)
		case "test":
			out, err := m.engine.Probe(r.Context(), parts[1])
			if err != nil {
				writeJSON(w, 409, map[string]any{"error": err.Error(), "identity": out})
				return
			}
			writeJSON(w, 200, out)
		case "status":
			out, err := m.engine.FiscalStatus(r.Context(), parts[1])
			if err != nil {
				fail(409, err)
				return
			}
			writeJSON(w, 200, out)
		default:
			http.NotFound(w, r)
		}
	case path == "operations" && r.Method == "GET":
		out, err := m.engine.History(owner, admin)
		if err != nil {
			fail(500, err)
			return
		}
		writeJSON(w, 200, out)
	case (path == "receipts" || path == "receipts-plu") && r.Method == "POST":
		var receipt Receipt
		if err := decode(w, r, &receipt); err != nil {
			fail(400, err)
			return
		}
		for _, item := range receipt.Items {
			if (path == "receipts-plu") != (item.PLU != "") {
				fail(400, errors.New("use receipts-plu for PLU items and receipts for free-text items"))
				return
			}
		}
		out, err := m.submit(owner, receipt)
		if err != nil {
			fail(409, err)
			return
		}
		writeJSON(w, 202, out)
	case strings.HasPrefix(path, "operations/"):
		parts := strings.Split(path, "/")
		if len(parts) < 2 || !identifier.MatchString(parts[1]) {
			http.NotFound(w, r)
			return
		}
		if len(parts) == 2 && r.Method == "GET" {
			o, err := m.engine.Get(owner, parts[1])
			if err != nil {
				fail(404, err)
				return
			}
			writeJSON(w, 200, o)
			return
		}
		if len(parts) != 3 || r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
		var in struct {
			Confirm bool `json:"confirm"`
		}
		if err := decode(w, r, &in); err != nil {
			fail(400, err)
			return
		}
		if parts[2] == "cancel" && !in.Confirm {
			fail(400, errors.New("confirm:true required to cancel the open receipt"))
			return
		}
		if parts[2] != "recover" && parts[2] != "retry" && parts[2] != "cancel" {
			http.NotFound(w, r)
			return
		}
		result, err := m.action(owner, parts[1], parts[2])
		if err != nil {
			fail(409, err)
			return
		}
		writeJSON(w, 202, result)
	default:
		http.NotFound(w, r)
	}
}
func (m *Module) submit(owner string, r Receipt) (Operation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping {
		return Operation{}, errors.New("service stopping")
	}
	out, fresh, err := m.engine.Reserve(owner, r)
	if err != nil || !fresh {
		return out, err
	}
	m.tasks.Add(1)
	go func() {
		defer m.tasks.Done()
		ctx, cancel := context.WithTimeout(m.ctx, 10*time.Minute)
		defer cancel()
		result, err := m.engine.Print(ctx, owner, r)
		if err != nil {
			m.engine.MarkNotSent(owner, r.OperationID, err)
		}
		m.rt.Logf("cash-register operation=%s state=%s error=%v", r.OperationID, result.State, err)
	}()
	return out, nil
}
func (m *Module) action(owner, id, action string) (Operation, error) {
	// The durable state transition prevents duplicate asynchronous recovery requests.
	o, err := m.engine.BeginAction(owner, id, action)
	if err != nil || o.State == "completed" || o.State == "cancelled" {
		return o, err
	}
	err = m.launch(func(ctx context.Context) {
		var result Operation
		var err error
		if action == "cancel" {
			result, err = m.engine.Cancel(ctx, owner, id)
		} else {
			result, err = m.engine.Recover(ctx, owner, id)
		}
		if err != nil {
			m.engine.ActionFailed(owner, id, err)
		}
		m.rt.Logf("cash-register action=%s operation=%s state=%s error=%v", action, id, result.State, err)
	})
	if err != nil {
		m.engine.ActionFailed(owner, id, err)
	}
	return o, err
}
