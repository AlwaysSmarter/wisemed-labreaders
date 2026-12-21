package siui

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"wisemed-labreaders/readersv3/core/config"
	"wisemed-labreaders/readersv3/core/module"
	"wisemed-labreaders/readersv3/shared/apibridge"
)

type sessionGuard interface {
	RequireSession(http.Handler) http.Handler
	SessionIdentity(*http.Request) (string, bool, bool)
}
type Module struct {
	testTokenUntil    time.Time
	dashboardMu       sync.Mutex
	dashboardChecks   []endpointCheck
	dashboardChecked  time.Time
	dashboardChecking bool
	dashboardKey      [32]byte
	history           *historySync
	ocspSession       ocspSession
	ready             chan struct{}
	jwtKey            []byte
	calls             chan serviceWork
	rt                module.Runtime
	guard             sessionGuard
	db                *sql.DB
	mu                sync.Mutex
	cfg               settings
	pending           int
	checking          bool
	nativeSupported   bool
	queue             chan work
	factory           func(settings) backend
}

func New() module.Module     { return &Module{} }
func (m *Module) ID() string { return "siui" }
func value(v any) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}
func (m *Module) Init(rt module.Runtime) error {
	m.rt = rt
	s := rt.ModuleSettings(m.ID())
	base := value(s["base_url"])
	if base == "" {
		base = DefaultBaseURL
	}
	if e := validateBase(base); e != nil {
		return e
	}
	store := value(s["certificate_store"])
	if store == "" {
		store = "CurrentUser"
	}
	if store != "CurrentUser" && store != "LocalMachine" {
		return errors.New("invalid certificate_store")
	}
	database := value(s["database"])
	if database == "" {
		database = "./siui-jobs.db"
	}
	m.cfg = settings{AllowRevokedServerCertificate: value(s["allow_revoked_server_certificate"]) == "true", Username: value(s["username"]), Licence: value(s["licence"]), Thumbprint: value(s["certificate_thumbprint"]), Store: store, BaseURL: base, Database: rt.ResolvePath(database), AllowInvalidServerCertificateDate: value(s["allow_invalid_server_certificate_date"]) == "true"}
	if fiscal, cas := value(s["fiscal_code"]), value(s["cas_code"]); fiscal != "" && cas != "" {
		username, err := cnasUsername(fiscal, cas)
		if err != nil {
			return err
		}
		m.cfg.Username = username
	}
	m.cfg.EInvoiceBaseURL = value(s["einvoice_base_url"])
	if m.cfg.EInvoiceBaseURL == "" {
		m.cfg.EInvoiceBaseURL = m.cfg.BaseURL
	}
	if err := validateBase(m.cfg.EInvoiceBaseURL); err != nil {
		return err
	}
	m.cfg.DocMedBaseURL = value(s["docmed_base_url"])
	if m.cfg.DocMedBaseURL == "" {
		m.cfg.DocMedBaseURL = DefaultDocMedBaseURL
	}
	if err := validateBase(m.cfg.DocMedBaseURL); err != nil {
		return fmt.Errorf("docmed_base_url: %w", err)
	}
	m.cfg.PEBaseURL = value(s["pe_base_url"])
	if m.cfg.PEBaseURL == "" {
		m.cfg.PEBaseURL = DefaultPEBaseURL
	}
	if err := validateBase(m.cfg.PEBaseURL); err != nil {
		return err
	}
	if b, err := json.Marshal(s["certificate_profiles"]); err == nil {
		if err = json.Unmarshal(b, &m.cfg.Profiles); err != nil {
			return errors.New("invalid certificate_profiles")
		}
	}
	m.cfg.PKCS11Module = value(s["pkcs11_module"])
	m.cfg.pin = &pinVault{path: filepath.Join(filepath.Dir(m.cfg.Database), "siui-token-pins.json"), logf: rt.Logf}
	// Migrate legacy shared credentials once, preserving existing per-certificate values.
	for i := range m.cfg.Profiles {
		p := &m.cfg.Profiles[i]
		if p.PKCS11Module == "" {
			p.PKCS11Module = m.cfg.PKCS11Module
		}
		if p.Username == "" {
			p.Username = m.cfg.Username
			p.Licence = m.cfg.Licence
		}
	}
	m.cfg.saveActiveProfile()
	for i := range m.cfg.Profiles {
		p := &m.cfg.Profiles[i]
		if p.WSS == nil && profileKey(p.Store, p.Thumbprint) == profileKey(m.cfg.Store, m.cfg.Thumbprint) {
			p.WSS = cloneWSS(rt.ModuleSettings("wisemed-ws"))
			if svc, ok := rt.Service("reader-config"); ok {
				if identity, ok := svc.(map[string]interface{}); ok {
					p.WSS["client_id"] = identity["analyzer_code"]
				}
			}
		}
	}
	rt.RegisterService("siui-certificate-profiles", m)
	m.jwtKey = make([]byte, 32)
	if _, err := rand.Read(m.jwtKey); err != nil {
		return err
	}
	m.calls = make(chan serviceWork, 20)
	svc, ok := rt.Service("local-http-control")
	m.guard, _ = svc.(sessionGuard)
	if !ok || m.guard == nil {
		return errors.New("SIUI requires the shared authenticated HTTP service")
	}
	m.ready = make(chan struct{})
	m.queue = make(chan work, 20)
	if m.factory == nil {
		m.factory = func(s settings) backend { return nativeBackend{cfg: s, logf: rt.Logf} }
		m.nativeSupported = (runtime.GOOS == "windows" || runtime.GOOS == "darwin" || runtime.GOOS == "linux")
	}
	m.initHistory()
	rt.Handle("/api/siui/", m.authenticate(m.testTokenHandler(m.profileHandler(http.HandlerFunc(m.handle)))))
	rt.AddMenu(module.MenuEntry{ID: "siui", Group: "settings", Label: "CNAS", Path: "/settings/siui", Order: 35})
	return nil
}
func (m *Module) Start(ctx context.Context) error {
	if e := os.MkdirAll(filepath.Dir(m.cfg.Database), 0700); e != nil {
		return e
	}
	lock, e := os.OpenFile(m.cfg.Database+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer lock.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if e = lockFile(lock); e == nil {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("another SIUI instance is using this database")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(100 * time.Millisecond):
		}
	}
	m.db, e = openJobs(m.cfg.Database)
	if e != nil {
		return e
	}
	defer m.db.Close()
	// A missing token must not prevent the application from starting.
	_ = m.reloadCertificates("startup")
	historyCtx, historyCancel := context.WithCancel(ctx)
	historyDone := make(chan struct{})
	go func() { defer close(historyDone); m.historyWorker(historyCtx) }()
	defer func() { historyCancel(); <-historyDone }()
	close(m.ready)
	callbackTicker := time.NewTicker(time.Second)
	defer callbackTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-callbackTicker.C:
			m.deliverCallback(ctx)
		case job := <-m.calls:
			m.runServiceWork(ctx, job)
		case job := <-m.queue:
			if ctx.Err() != nil {
				return nil
			}
			_, e := m.db.Exec(`UPDATE siui_jobs SET status='running',updated_at=? WHERE id=?`, time.Now().UTC().Format(time.RFC3339Nano), job.ID)
			if e != nil {
				m.rt.Logf("SIUI job state write failed")
				m.finished()
				continue
			}
			_, _ = m.db.Exec(`UPDATE siui_history_outbox SET started_at=? WHERE call_id=?`, time.Now().UTC().Format(time.RFC3339Nano), job.ID)
			m.rt.Logf("SIUI validation started job=%s", job.ID)
			callCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
			c := client{cfg: job.Config, backend: m.factory(job.Config), logf: m.rt.Logf, session: &m.ocspSession, operation: "validate", callID: job.ID}
			result, submitted, err := c.validate(callCtx, job.XML)
			cancel()
			state, message, encoded := "completed", "", ""
			if err != nil {
				state = "failed"
				if submitted {
					state = "unknown"
				}
				message = err.Error()
			} else {
				b, _ := json.Marshal(result)
				encoded = string(b)
			}
			_, e = m.db.Exec(`UPDATE siui_jobs SET status=?,updated_at=?,error=?,result=? WHERE id=?`, state, time.Now().UTC().Format(time.RFC3339Nano), message, encoded, job.ID)
			if e != nil {
				m.rt.Logf("SIUI result persistence failed job=%s", job.ID)
			} else {
				_, _ = m.db.Exec(`UPDATE siui_history_outbox SET completed_at=? WHERE call_id=?`, time.Now().UTC().Format(time.RFC3339Nano), job.ID)
				m.rt.Logf("SIUI validation finished job=%s status=%s", job.ID, state)
			}
			m.finished()
		}
	}
}
func (m *Module) finished() { m.mu.Lock(); m.pending--; m.mu.Unlock() }
func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, message string) {
	respond(w, status, map[string]any{"ok": false, "error": message})
}
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	return decodeLimit(w, r, v, 2*maxData)
}
func decodeLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return errors.New("application/json required")
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return errors.New("invalid or oversized JSON")
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return errors.New("one JSON object required")
	}
	return nil
}
func (m *Module) handle(w http.ResponseWriter, r *http.Request) {
	subject, admin, ok := m.guard.SessionIdentity(r)
	if c, yes := r.Context().Value(apiIdentityKey{}).(apiClaims); yes {
		subject, admin, ok = c.Subject, c.Admin, true
	}
	if !ok {
		fail(w, 401, "authentication required")
		return
	}
	owner := "local:" + subject
	if c, ok := r.Context().Value(apiIdentityKey{}).(apiClaims); ok && c.Owner != "" {
		owner = c.Owner
	}
	if p, remote := apibridge.PrincipalFrom(r.Context()); remote {
		owner = "wsm:" + strconv.Quote(p.TenantID) + ":" + strconv.Quote(p.Subject)
		admin = p.Admin
	} else if r.Method != "GET" {
		if origin := r.Header.Get("Origin"); origin != "" {
			u, e := url.Parse(origin)
			scheme := "http"
			if r.TLS != nil {
				scheme = "https"
			}
			if e != nil || u.Host != r.Host || u.Scheme != scheme {
				fail(w, 403, "origin rejected")
				return
			}
		}
	}
	route := strings.TrimPrefix(r.URL.Path, "/api/siui/")
	if strings.HasPrefix(route, "validations") {
		select {
		case <-m.ready:
		default:
			fail(w, 503, "SIUI worker is starting")
			return
		}
	}
	switch {
	case route == "profiles":
		m.profilesHTTP(w, r, admin)
	case route == "dashboard":
		m.dashboardHTTP(w, r, owner, admin)
	case route == "downloads/storage":
		m.downloadStorageHTTP(w, r, admin)
	case route == "dashboard/checks":
		m.dashboardChecksHTTP(w, r, admin)
	case route == "operations" || strings.HasPrefix(route, "operations/"):
		m.operationsHTTP(w, r, route, owner, admin)
	case route == "auth/token" && r.Method == "POST":
		m.tokenHTTP(w, r, subject, owner, admin)
	case route == "catalog" && r.Method == "GET":
		m.mu.Lock()
		fiscal, cas := splitUsername(m.requestSettings(r).Username)
		m.mu.Unlock()
		respond(w, 200, map[string]any{"ok": true, "operations": operations(), "insurance_houses": insuranceHouses(), "docmed_defaults": map[string]string{"providerCode": fiscal, "providerInsuranceHouse": cas, "insuranceHouseCode": cas}})
	case route == "openapi.json" && r.Method == "GET":
		respond(w, 200, openAPIDocument(m.rt.ReaderID()))
	case route == "reports" || strings.HasPrefix(route, "reports/"):
		m.cnasReportsHTTP(w, r, route)
	case route == "prescription/pdf":
		m.prescriptionPDFHTTP(w, r)
	case strings.HasPrefix(route, "prescription/"):
		m.prescriptionPrintHTTP(w, r, route)
	case strings.HasPrefix(route, "invoice/"):
		m.invoiceHTTP(w, r, route, admin)
	case route == "report/package":
		m.reportPackageHTTP(w, r, admin)
	case strings.HasPrefix(route, "tratament/") || strings.HasPrefix(route, "docmed/") || strings.HasPrefix(route, "facturare/") || strings.HasPrefix(route, "general/") || strings.HasPrefix(route, "clinice/") || strings.HasPrefix(route, "calls/"):
		m.serviceHTTP(w, r, route, owner, admin)
	case route == "status" && r.Method == "GET":
		m.mu.Lock()
		cfg, pending := m.requestSettings(r), m.pending
		m.mu.Unlock()
		respond(w, 200, map[string]any{"ok": true, "platform": runtime.GOOS, "native_supported": (runtime.GOOS == "windows" || runtime.GOOS == "darwin" || runtime.GOOS == "linux"), "configured": cfg.Username != "" && cfg.Thumbprint != "" && cfg.Licence != "", "pending": pending, "report_types": []string{"CLIN", "PARA"}, "report_type": "PARA", "request_type": "RQ_PARA_SRV"})
	case route == "ocsp-test" && r.Method == "POST":
		m.ocspHTTP(w, r)
	case route == "personalization" && r.Method == "POST":
		if !admin {
			fail(w, 403, "administrator required")
			return
		}
		m.personalizationHTTP(w, r)
	case route == "insured" && r.Method == "POST":
		m.insuredHTTP(w, r)
	case route == "token-pin":
		if !admin {
			fail(w, 403, "administrator required")
			return
		}
		m.tokenPINHTTP(w, r)
	case route == "settings":
		if !admin {
			fail(w, 403, "administrator required")
			return
		}
		m.settingsHTTP(w, r)
	case route == "certificates/refresh" && r.Method == "POST":
		if err := m.reloadCertificates("login"); err != nil {
			fail(w, 503, err.Error())
			return
		}
		respond(w, 200, map[string]any{"ok": true})
	case route == "certificates" && r.Method == "GET":
		if !admin {
			fail(w, 403, "administrator required")
			return
		}
		store := r.URL.Query().Get("store")
		if store == "" {
			m.mu.Lock()
			store = m.cfg.Store
			m.mu.Unlock()
		}
		m.mu.Lock()
		certCfg := m.requestSettings(r)
		m.mu.Unlock()
		certCfg.Store = store
		list, e := discoveryCertificates(certCfg)
		if e != nil {
			fail(w, 503, e.Error())
			return
		}
		if err := m.rememberCertificateMetadata(store, list); err != nil {
			fail(w, 500, "cannot save certificate display metadata")
			return
		}
		respond(w, 200, map[string]any{"ok": true, "certificates": list})
	case route == "validations" && r.Method == "POST":
		var in struct {
			OperationID string `json:"operation_id"`
			XML         string `json:"xml"`
		}
		if e := decode(w, r, &in); e != nil {
			fail(w, 400, e.Error())
			return
		}
		if _, e := requestIDs(in.XML); e != nil {
			fail(w, 400, e.Error())
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		requestCfg := m.requestSettings(r)
		if requestCfg.Username == "" || requestCfg.Thumbprint == "" || requestCfg.Licence == "" {
			fail(w, 409, "select the CNAS certificate and configure username and licence first")
			return
		}
		if m.checking {
			fail(w, 409, "an insured lookup is using the token; retry after it completes")
			return
		}
		// Reservation and queue admission share a lock with configuration changes.
		job, created, e := insertJob(m.db, owner, in.OperationID, in.XML)
		if e != nil {
			fail(w, 409, e.Error())
			return
		}
		if created {
			_, _ = m.db.Exec(`UPDATE siui_history_outbox SET source_ip=? WHERE call_id=?`, r.RemoteAddr, job.ID)
			_ = m.saveOperationSource(m.db, r, job.ID)
			select {
			case m.queue <- work{job.ID, in.XML, requestCfg}:
				m.pending++
			default:
				if _, err := m.db.Exec(`UPDATE siui_jobs SET status='failed',error='Local queue full; nothing sent to CNAS' WHERE id=?`, job.ID); err != nil {
					m.rt.Logf("SIUI queue rejection state persistence failed job=%s", job.ID)
				}
				if _, err := m.db.Exec(`UPDATE siui_history_outbox SET completed_at=? WHERE call_id=?`, time.Now().UTC().Format(time.RFC3339Nano), job.ID); err != nil {
					m.rt.Logf("SIUI queue rejection history persistence failed job=%s", job.ID)
				}
				fail(w, 503, "local queue full; nothing sent to CNAS")
				return
			}
		}
		status := http.StatusAccepted
		if !created {
			status = http.StatusOK
		}
		respond(w, status, map[string]any{"ok": true, "duplicate": !created, "job": job})
	case route == "validations" && r.Method == "GET":
		rows, e := m.db.Query(`SELECT id,operation_id,status,created_at,updated_at FROM siui_jobs WHERE owner=? ORDER BY created_at DESC LIMIT 50`, owner)
		if e != nil {
			fail(w, 500, "cannot read validation history")
			return
		}
		defer rows.Close()
		jobs := []Job{}
		for rows.Next() {
			var j Job
			if e = rows.Scan(&j.ID, &j.OperationID, &j.Status, &j.CreatedAt, &j.UpdatedAt); e != nil {
				fail(w, 500, "cannot read validation history")
				return
			}
			jobs = append(jobs, j)
		}
		if rows.Err() != nil {
			fail(w, 500, "cannot read validation history")
			return
		}
		respond(w, 200, map[string]any{"ok": true, "jobs": jobs})
	case strings.HasPrefix(route, "validations/") && r.Method == "GET":
		job, e := readJob(m.db, owner, strings.TrimPrefix(route, "validations/"))
		if e == sql.ErrNoRows {
			fail(w, 404, "validation not found")
			return
		}
		if e != nil {
			fail(w, 500, "cannot read validation")
			return
		}
		respond(w, 200, map[string]any{"ok": true, "job": job})
	default:
		fail(w, 405, "unsupported route or method")
	}
}

// Short values are fully masked to avoid revealing an entire secret.
func licenceHint(licence string) string {
	chars := []rune(licence)
	if len(chars) == 0 {
		return ""
	}
	if len(chars) <= 6 {
		return "••••••"
	}
	return string(chars[:3]) + "…" + string(chars[len(chars)-3:])
}

func (m *Module) settingsHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	selected := m.requestSettings(r)
	if r.Method == "GET" {
		fiscal, cas := splitUsername(selected.Username)
		respond(w, 200, map[string]any{"ok": true, "settings": map[string]any{"pkcs11_module": selected.PKCS11Module, "licence_configured": selected.Licence != "", "licence_hint": licenceHint(selected.Licence), "username": selected.Username, "fiscal_code": fiscal, "cas_code": cas, "certificate_profiles": publicProfiles(selected.Profiles), "pe_base_url": selected.PEBaseURL, "docmed_base_url": selected.DocMedBaseURL, "docmed_endpoints": selected.docMedEndpoints(), "einvoice_base_url": selected.EInvoiceBaseURL, "base_url": selected.BaseURL, "allow_invalid_server_certificate_date": selected.AllowInvalidServerCertificateDate, "allow_revoked_server_certificate": selected.AllowRevokedServerCertificate, "certificate_store": selected.Store, "certificate_thumbprint": selected.Thumbprint}})
		return
	}
	if r.Method != "PUT" {
		fail(w, 405, "method not allowed")
		return
	}
	if m.pending > 0 {
		fail(w, 409, "wait for queued validations before changing the certificate")
		return
	}
	var in struct {
		PKCS11Module                      *string `json:"pkcs11_module"`
		DocMedBaseURL                     *string `json:"docmed_base_url"`
		EInvoiceBaseURL                   *string `json:"einvoice_base_url"`
		AllowRevokedServerCertificate     *bool   `json:"allow_revoked_server_certificate"`
		FiscalCode                        *string `json:"fiscal_code"`
		CASCode                           *string `json:"cas_code"`
		PEBaseURL                         *string `json:"pe_base_url"`
		AllowInvalidServerCertificateDate *bool   `json:"allow_invalid_server_certificate_date"`
		Username                          string  `json:"username"`
		Licence                           *string `json:"licence"`
		BaseURL                           string  `json:"base_url"`
		Store                             string  `json:"certificate_store"`
		Thumbprint                        string  `json:"certificate_thumbprint"`
	}
	if e := decode(w, r, &in); e != nil {
		fail(w, 400, e.Error())
		return
	}
	if key := apibridge.CertificateFrom(r.Context()); key != "" && profileKey(in.Store, in.Thumbprint) != key {
		fail(w, 400, "certificate does not match receiving WSS connection")
		return
	}
	peBase := selected.PEBaseURL
	if in.PEBaseURL != nil {
		peBase = *in.PEBaseURL
	}
	invoiceBase := selected.EInvoiceBaseURL
	if invoiceBase == "" {
		invoiceBase = selected.BaseURL
	}
	if in.EInvoiceBaseURL != nil {
		invoiceBase = *in.EInvoiceBaseURL
	}
	docmedBase := selected.DocMedBaseURL
	if in.DocMedBaseURL != nil {
		docmedBase = *in.DocMedBaseURL
	}
	for _, origin := range []struct{ field, address string }{
		{"base_url", in.BaseURL}, {"pe_base_url", peBase}, {"einvoice_base_url", invoiceBase}, {"docmed_base_url", docmedBase},
	} {
		if validateBase(origin.address) != nil {
			fail(w, 400, origin.field+" must be an HTTPS origin (host and optional port, without a service path)")
			return
		}
		if !selected.acceptsOrigin(origin.address) {
			fail(w, 400, origin.field+": address or port is not allowed; use official SIUI/SIPE/DocMed HTTPS origins on port 443 (legacy siui.ro origins also accept 444), or configure custom CNAS origins locally in config.yaml")
			return
		}
	}
	if in.FiscalCode != nil || in.CASCode != nil {
		if in.FiscalCode == nil || in.CASCode == nil {
			fail(w, 400, "fiscal_code and cas_code must be supplied together")
			return
		}
		var err error
		in.Username, err = cnasUsername(*in.FiscalCode, *in.CASCode)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
	}
	if in.Username == "" || strings.ContainsAny(in.Username, ":\r\n") {
		fail(w, 400, "invalid CNAS username")
		return
	}
	if in.Store != "CurrentUser" && in.Store != "LocalMachine" {
		fail(w, 400, "invalid certificate store")
		return
	}
	licence := selected.Licence
	if in.Licence != nil && strings.TrimSpace(*in.Licence) != "" {
		licence = strings.TrimSpace(*in.Licence)
		if len(licence) > 4096 || strings.ContainsAny(licence, "\r\n") {
			fail(w, 400, "invalid CNAS licence")
			return
		}
	}
	// Saving general settings is possible before a Windows token is selected.
	knownProfile := false
	for _, p := range selected.Profiles {
		if profileKey(p.Store, p.Thumbprint) == profileKey(in.Store, in.Thumbprint) {
			knownProfile = true
			if p.Licence != "" && (in.Licence == nil || strings.TrimSpace(*in.Licence) == "") {
				licence = p.Licence
			}
			break
		}
	}
	if in.Thumbprint != "" && !knownProfile && (in.Thumbprint != selected.Thumbprint || in.Store != selected.Store) {
		certCfg := selected
		certCfg.Store = in.Store
		certs, e := discoveryCertificates(certCfg)
		if e != nil {
			fail(w, 400, e.Error())
			return
		}
		found := false
		for _, c := range certs {
			if strings.EqualFold(c.Thumbprint, strings.ReplaceAll(in.Thumbprint, " ", "")) {
				in.Thumbprint = c.Thumbprint
				found = true
				break
			}
		}
		if !found {
			fail(w, 400, "select a certificate from the configured store")
			return
		}
	}
	cfg, e := config.Load(m.rt.ConfigPath())
	if e != nil {
		fail(w, 500, "cannot load configuration")
		return
	}
	s := cfg.ModuleSettings("siui")
	s["username"] = in.Username
	s["licence"] = licence
	delete(s, "licence_file")
	allowRevoked := selected.AllowRevokedServerCertificate
	if in.AllowRevokedServerCertificate != nil {
		allowRevoked = *in.AllowRevokedServerCertificate
	}
	s["allow_revoked_server_certificate"] = allowRevoked
	allowInvalidDate := selected.AllowInvalidServerCertificateDate
	if in.AllowInvalidServerCertificateDate != nil {
		allowInvalidDate = *in.AllowInvalidServerCertificateDate
	}
	s["allow_invalid_server_certificate_date"] = allowInvalidDate
	next := selected
	next.Profiles = append([]certificateProfile(nil), selected.Profiles...)
	next.Store = in.Store
	next.Thumbprint = in.Thumbprint
	next.BaseURL = in.BaseURL
	next.PEBaseURL = peBase
	next.EInvoiceBaseURL = invoiceBase
	next.DocMedBaseURL = docmedBase
	next.AllowInvalidServerCertificateDate = allowInvalidDate
	next.AllowRevokedServerCertificate = allowRevoked
	if in.PKCS11Module != nil {
		next.PKCS11Module = strings.TrimSpace(*in.PKCS11Module)
	}
	s["pkcs11_module"] = next.PKCS11Module
	next.Username = in.Username
	next.Licence = licence
	next.saveActiveProfile()
	s["certificate_profiles"] = next.Profiles
	s["pe_base_url"] = peBase
	s["einvoice_base_url"] = invoiceBase
	s["docmed_base_url"] = docmedBase
	fiscal, cas := splitUsername(in.Username)
	if _, err := cnasUsername(fiscal, cas); err == nil {
		s["fiscal_code"] = fiscal
		s["cas_code"] = cas
	} else {
		delete(s, "fiscal_code")
		delete(s, "cas_code")
	}
	s["base_url"] = in.BaseURL
	s["certificate_store"] = in.Store
	s["certificate_thumbprint"] = in.Thumbprint
	cfg.Modules["siui"] = s
	if e = os.Chmod(m.rt.ConfigPath(), 0600); e != nil {
		fail(w, 500, "cannot protect configuration")
		return
	}
	if e = cfg.Save(); e != nil {
		fail(w, 500, "cannot save configuration")
		return
	}
	m.cfg.PKCS11Module = next.PKCS11Module
	m.cfg.Profiles = next.Profiles
	m.cfg.PEBaseURL = peBase
	m.cfg.EInvoiceBaseURL = invoiceBase
	m.cfg.DocMedBaseURL = docmedBase
	m.cfg.Username = in.Username
	m.cfg.Licence = licence
	m.cfg.AllowInvalidServerCertificateDate = allowInvalidDate
	m.cfg.AllowRevokedServerCertificate = allowRevoked
	m.cfg.BaseURL = in.BaseURL
	m.cfg.Store = in.Store
	m.cfg.Thumbprint = in.Thumbprint
	m.rt.Logf("SIUI configuration updated; allow_invalid_server_certificate_date=%t; certificate reference saved without export", allowInvalidDate)
	respond(w, 200, map[string]any{"ok": true, "licence_hint": licenceHint(m.cfg.Licence)})
}
