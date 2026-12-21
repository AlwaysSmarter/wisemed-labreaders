package siuidata

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"wisemed-labreaders/readersv3/core/module"
)

//go:embed price_match.html
var priceMatchPage string

func (m *Module) registerPriceMatch() {
	m.priceMatches = &priceMatchStore{jobs: map[string]*priceMatchJob{}}
	if m.priceAI == nil {
		m.priceAI = defaultPriceAI()
	}
	m.rt.Handle("/siui-data-match-prices", http.HandlerFunc(m.priceMatchHTTP))
	m.rt.Handle("/siui-data-match-prices/", http.HandlerFunc(m.priceMatchHTTP))
	m.rt.AddMenu(module.MenuEntry{ID: "siui-data-match-prices", Group: "core", Label: "Sincronizare servicii medicale", Path: "/siui-data-match-prices", Order: 6})
}

func (m *Module) priceMatchHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !m.internalBrowser(r) {
		failure(w, 403, "sesiune locală de administrator necesară")
		return
	}
	if r.Method != "GET" {
		u, e := url.Parse(r.Header.Get("Origin"))
		if !m.requestHTTPS(r) || r.Header.Get("X-SIUI-Internal") != "1" || (r.Header.Get("Origin") != "" && (e != nil || u.Host != r.Host || u.Scheme != "https")) {
			failure(w, 403, "cerere HTTPS internă necesară")
			return
		}
	}
	path := strings.TrimPrefix(r.URL.Path, "/siui-data-match-prices")
	if path == "" && r.Method == "GET" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, priceMatchPage)
		return
	}
	actor, _, _ := m.guard.SessionIdentity(r)
	if path == "/upload" && r.Method == "POST" {
		m.priceUpload(w, r, actor)
		return
	}
	if path == "/jobs" && r.Method == "GET" {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if offset < 0 {
			offset = 0
		}
		jobs, e := m.listPriceJobs(r.Context(), actor, offset)
		if e != nil {
			failure(w, 503, "lista proceselor salvate nu este disponibilă")
			return
		}
		output(w, 200, jobs)
		return
	}
	m.priceMatches.Lock()
	j := m.priceMatches.jobs[r.URL.Query().Get("id")]
	if j != nil && j.owner == actor && path == "/job" && r.Method == "GET" && r.URL.Query().Get("reload") == "1" {
		j.mu.Lock()
		idle := j.State != "running"
		j.mu.Unlock()
		if idle {
			delete(m.priceMatches.jobs, j.ID)
			j = nil
		}
	}
	if j == nil {
		loaded, e := m.loadPriceJob(r.Context(), r.URL.Query().Get("id"), actor)
		if e == nil {
			m.evictPriceJob()
			if len(m.priceMatches.jobs) < 8 {
				j = loaded
				m.priceMatches.jobs[j.ID] = j
			}
		}
	}
	m.priceMatches.Unlock()
	if j == nil || j.owner != actor {
		failure(w, 404, "procesul nu este disponibil: verificați istoricul, conexiunea sau o procesare activă în altă instanță")
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	switch {
	case path == "/job" && r.Method == "GET":
		output(w, 200, j)
	case (path == "/start" || path == "/resume") && r.Method == "POST":
		m.startPriceMatch(w, r, j)
	case path == "/cancel" && r.Method == "POST":
		if j.cancel != nil {
			j.cancel()
		}
		output(w, 200, map[string]bool{"ok": true})
	case path == "/points" && r.Method == "POST":
		if j.State != "complete" {
			failure(w, 409, "așteptați finalizarea procesării")
			return
		}
		var req struct {
			Revision    int    `json:"revision"`
			PointsField string `json:"pointsField"`
		}
		if e := decodeDiagnosisJSON(w, r, &req); e != nil {
			failure(w, 400, "variantă de punctaj invalidă")
			return
		}
		if req.Revision != j.Revision {
			failure(w, 409, "tabelul s-a modificat; reîncărcați")
			return
		}
		if e := priceApplyPoints(j, req.PointsField); e != nil {
			failure(w, 400, e.Error())
			return
		}
		if !m.persistPriceEdit(w, j) {
			return
		}
		output(w, 200, j)
	case path == "/review" && r.Method == "POST":
		if j.State != "complete" && j.State != "cancelled" && j.State != "failed" {
			failure(w, 409, "așteptați finalizarea procesării")
			return
		}
		var req struct {
			Revision    int    `json:"revision"`
			Ignore      bool   `json:"ignore"`
			Index       int    `json:"index"`
			Code        string `json:"code"`
			PointsField string `json:"pointsField"`
		}
		if e := decodeDiagnosisJSON(w, r, &req); e != nil || req.Index < 0 || req.Index >= len(j.Rows) || !validPointsField(req.PointsField) {
			failure(w, 400, "selecție invalidă")
			return
		}
		if req.Revision != j.Revision {
			failure(w, 409, "tabelul s-a modificat; reîncărcați")
			return
		}
		row := j.Rows[req.Index]
		row.PointsField = req.PointsField
		c := priceEffectiveContext(j, row)
		if req.Code != "" && !req.Ignore {
			s, ok := priceServiceByCode(j, req.Code)
			if !ok || !priceAllowed(s, c) {
				failure(w, 400, "codul nu este permis pentru specialitate/pachet")
				return
			}
			if _, _, e := priceValues(s, c); e != nil {
				failure(w, 400, e.Error())
				return
			}
		}
		if row.Status == "pending" {
			j.Processed++
		}
		row.Code = req.Code
		row.Status = "manual"
		if row.Code == "" {
			row.Status = "rejected"
		}
		if req.Ignore {
			row.Status = "ignored"
			row.Code = j.Rows[req.Index].Code
		}
		row.Reason += " · Selecție revizuită manual."
		j.Rows[req.Index] = row
		j.Revision++
		if !m.persistPriceEdit(w, j) {
			return
		}
		output(w, 200, j)
	case path == "/export" && r.Method == "POST":
		if j.State != "complete" {
			failure(w, 409, "exportul necesită procesare completă")
			return
		}
		var req struct {
			Kind     string `json:"kind"`
			Revision int    `json:"revision"`
			Reviewed bool   `json:"reviewed"`
		}
		if e := decodeDiagnosisJSON(w, r, &req); e != nil || !req.Reviewed || (req.Kind != "matched" && req.Kind != "missing") {
			failure(w, 400, "confirmați revizuirea tabelului")
			return
		}
		if req.Revision != j.Revision {
			failure(w, 409, "tabelul s-a modificat; reîncărcați")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		db, e := m.database(ctx)
		var current, day string
		if e == nil {
			e = db.QueryRow(ctx, `SELECT i.id::text,i.as_of::text FROM siui_data_active a JOIN siui_data_imports i ON i.id=a.import_id WHERE a.catalogue_type='CLIN'`).Scan(&current, &day)
		}
		if e != nil || current != j.Snapshot || day != j.AsOf {
			failure(w, 409, "catalogul s-a schimbat; reluați potrivirea cu versiunea curentă")
			return
		}
		data, e := priceExport(j, req.Kind)
		if e != nil {
			failure(w, 400, e.Error())
			return
		}
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", `attachment; filename="CLIN_`+req.Kind+`.xlsx"`)
		w.Write(data)
	default:
		failure(w, 405, "rută sau metodă neacceptată")
	}
}
func (m *Module) priceUpload(w http.ResponseWriter, r *http.Request, owner string) {
	r.Body = http.MaxBytesReader(w, r.Body, 17<<20)
	if e := r.ParseMultipartForm(1 << 20); e != nil {
		failure(w, 400, "fișier .xlsx de maximum 16 MB necesar")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	threshold, e := strconv.ParseFloat(r.FormValue("threshold"), 64)
	if e != nil || math.IsNaN(threshold) || math.IsInf(threshold, 0) || threshold < 1 || threshold > 100 {
		failure(w, 400, "prag între 1 și 100 necesar")
		return
	}
	file, header, e := r.FormFile("file")
	if e != nil {
		failure(w, 400, "selectați fișierul de prețuri WiseMED")
		return
	}
	defer file.Close()
	if header.Size > 16<<20 || !strings.HasSuffix(strings.ToLower(header.Filename), ".xlsx") {
		failure(w, 400, "fișier .xlsx de maximum 16 MB necesar")
		return
	}
	data, e := io.ReadAll(io.LimitReader(file, (16<<20)+1))
	if e != nil || len(data) > 16<<20 {
		failure(w, 400, "fișier prea mare sau invalid")
		return
	}
	j := &priceMatchJob{ID: uuid.NewString(), Filename: header.Filename, persistent: true, State: "uploaded", Threshold: threshold, owner: owner, created: time.Now(), Rows: []priceRow{}, Contexts: []priceContext{}}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if e = m.priceCatalogue(ctx, j); e != nil {
		failure(w, 503, e.Error())
		return
	}
	if e = readPriceWorkbook(data, j); e != nil {
		failure(w, 400, e.Error())
		return
	}
	m.priceMatches.Lock()
	defer m.priceMatches.Unlock()
	m.evictPriceJob()
	if len(m.priceMatches.jobs) >= 8 {
		failure(w, 409, "maximum 8 procese active simultan")
		return
	}
	if e = m.savePriceJob(j); e != nil {
		failure(w, 503, "fișierul nu a putut fi salvat în baza de date")
		return
	}
	m.priceMatches.jobs[j.ID] = j
	output(w, 200, j)
}
func (m *Module) startPriceMatch(w http.ResponseWriter, r *http.Request, j *priceMatchJob) {
	if j.State != "uploaded" && j.State != "cancelled" && j.State != "failed" {
		failure(w, 409, "procesul nu poate fi pornit în starea curentă")
		return
	}
	resume := j.State != "uploaded"
	var req struct {
		Contexts []priceContext `json:"contexts"`
	}
	if e := decodeDiagnosisJSON(w, r, &req); e != nil || (!resume && len(req.Contexts) != len(j.Contexts)) {
		failure(w, 400, "verificați specialitățile și punctajele")
		return
	}
	if resume {
		req.Contexts = j.Contexts
	}
	seen := map[string]bool{}
	updated := make([]priceContext, len(j.Contexts))
	for _, c := range req.Contexts {
		original, ok := priceContextByKey(j, c.Key)
		valid := c.Specialty == ""
		for _, sp := range j.Specialties {
			if sp.Code == c.Specialty {
				valid = true
			}
		}
		if !ok || seen[c.Key] || !valid || !validPointsField(c.PointsField) {
			failure(w, 400, "specialitate sau variantă invalidă")
			return
		}
		seen[c.Key] = true
		original.Specialty = c.Specialty
		original.WiseSpecialty = c.WiseSpecialty
		if len(j.WiseSpecialties) > 0 && c.WiseSpecialty != "" {
			found := false
			for _, name := range j.WiseSpecialties {
				if name == c.WiseSpecialty {
					found = true
				}
			}
			if !found {
				failure(w, 400, "specializarea WiseMED trebuie selectată din fișier")
				return
			}
		}
		original.PointsField = c.PointsField
		original.IncludeConsults = c.IncludeConsults
		original.Ignore = c.Ignore
		idx, _ := strconv.Atoi(c.Key)
		updated[idx] = original
	}
	m.cfgMu.RLock()
	cfg := m.cfg
	m.cfgMu.RUnlock()
	unlock := func() {}
	if j.persistent {
		db, e := m.database(r.Context())
		var snapshot, day string
		if e == nil {
			e = db.QueryRow(r.Context(), `SELECT i.id::text,i.as_of::text FROM siui_data_active a JOIN siui_data_imports i ON i.id=a.import_id WHERE a.catalogue_type='CLIN'`).Scan(&snapshot, &day)
		}
		if e != nil || snapshot != j.Snapshot || day != j.AsOf {
			failure(w, 409, "catalogul s-a schimbat sau nu este disponibil; încărcați un proces cu versiunea curentă înainte de evaluare")
			return
		}
		unlock, e = m.lockPriceJob(r.Context(), j.ID)
		if e != nil {
			failure(w, 409, e.Error())
			return
		}
	}
	m.workMu.Lock()
	if m.closing || m.running >= 2 {
		m.workMu.Unlock()
		unlock()
		failure(w, 409, "serverul procesează deja alte loturi")
		return
	}
	m.running++
	m.workWG.Add(1)
	m.workMu.Unlock()
	j.Contexts = updated
	j.State = "running"
	j.Error = ""
	j.Model = cfg.AIModel
	j.Revision++
	if e := m.savePriceJob(j); e != nil {
		j.State = "failed"
		j.Error = "Salvarea procesului a eșuat; reîncărcați procesul salvat."
		unlock()
		m.finishWork()
		failure(w, 503, j.Error)
		return
	}
	ctx, cancel := context.WithTimeout(m.workCtx, 90*time.Minute)
	j.cancel = cancel
	go func() { defer unlock(); defer cancel(); m.runPriceMatch(ctx, j, cfg) }()
	output(w, 202, map[string]string{"id": j.ID, "state": j.State})
}

// Called with the store lock. Eviction removes only the memory copy.
func (m *Module) evictPriceJob() {
	if len(m.priceMatches.jobs) < 8 {
		return
	}
	for id, j := range m.priceMatches.jobs {
		j.mu.Lock()
		idle := j.State != "running"
		j.mu.Unlock()
		if idle {
			delete(m.priceMatches.jobs, id)
			return
		}
	}
}
func (m *Module) persistPriceEdit(w http.ResponseWriter, j *priceMatchJob) bool {
	if e := m.savePriceJob(j); e != nil {
		j.State = "failed"
		j.Error = "Modificarea nu a putut fi salvată. Redeschideți procesul salvat."
		failure(w, 503, j.Error)
		return false
	}
	return true
}
