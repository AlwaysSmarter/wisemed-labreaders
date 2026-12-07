package siui

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"wisemed-labreaders/readersv3/modules/htmlprintformatter"
)

// The runtime embeds only portable data, fonts and HTML/JS. No Crystal or Java.
//
//go:embed assets/reports/*.json assets/reports/*.js
var reportHTMLAssets embed.FS
var reportCatalogOnce sync.Once
var reportDefinitions map[string]json.RawMessage
var reportFonts map[string]string
var reportCatalogError error

type cnasReportInput struct {
	Data       map[string]any   `json:"data"`
	Rows       []map[string]any `json:"rows"`
	Subreports map[string]any   `json:"subreports"`
	Blank      bool             `json:"blank"`
	Strict     bool             `json:"strict"`
	Format     string           `json:"format"`
}

func loadReportDefinitions() error {
	reportCatalogOnce.Do(func() {
		b, e := reportHTMLAssets.ReadFile("assets/reports/reports.json")
		if e != nil {
			reportCatalogError = e
			return
		}
		if e = json.Unmarshal(b, &reportDefinitions); e != nil {
			reportCatalogError = e
			return
		}
		b, e = reportHTMLAssets.ReadFile("assets/reports/fonts.json")
		if e != nil {
			reportCatalogError = e
			return
		}
		reportCatalogError = json.Unmarshal(b, &reportFonts)
	})
	return reportCatalogError
}
func cnasReportHTML(id string, in cnasReportInput) (string, error) {
	if err := loadReportDefinitions(); err != nil {
		return "", err
	}
	def, ok := reportDefinitions[id]
	if !ok {
		return "", errors.New("unknown CNAS report")
	}
	if len(in.Rows) > 1000 {
		return "", errors.New("at most 1000 detail records")
	}
	if in.Rows == nil {
		in.Rows = []map[string]any{{}}
	}
	input, e := json.Marshal(in)
	if e != nil {
		return "", e
	}
	// Marshal once more to HTML-escape the trusted source definition as well.
	var normalized any
	if e = json.Unmarshal(def, &normalized); e != nil {
		return "", e
	}
	safeDef, e := json.Marshal(normalized)
	if e != nil {
		return "", e
	}
	var fontKeys []string
	for key := range reportFonts {
		parts := strings.Split(key, "|")
		if strings.Contains(string(def), `"Name":"`+parts[0]+`"`) {
			fontKeys = append(fontKeys, key)
		}
	}
	sort.Strings(fontKeys)
	var css strings.Builder
	for _, key := range fontKeys {
		css.WriteString(reportFonts[key])
	}
	formula, _ := reportHTMLAssets.ReadFile("assets/reports/formulas.js")
	metrics, _ := reportHTMLAssets.ReadFile("assets/reports/font-metrics.js")
	renderer, _ := reportHTMLAssets.ReadFile("assets/reports/renderer.js")
	return `<!doctype html><html lang="ro"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; font-src data:; img-src data:"><title>` + html.EscapeString(id) + `</title><style>` + css.String() + `</style></head><body><main id="report"></main><script type="application/json" id="cnas-definition">` + string(safeDef) + `</script><script type="application/json" id="cnas-input">` + string(input) + `</script><script>` + string(metrics) + "\n" + string(formula) + "\n" + string(renderer) + `
(async()=>{try{const def=JSON.parse(document.getElementById('cnas-definition').textContent);const input=JSON.parse(document.getElementById('cnas-input').textContent);await CnasReports.render(def,input.data,{target:document.getElementById('report'),rows:input.rows,subreports:input.subreports,blank:input.blank,strict:input.strict});}catch(e){window.printError=e.message;document.documentElement.dataset.reportError=e.message;document.getElementById('report').textContent=e.message;}})();</script></body></html>`, nil
}
func (m *Module) cnasReportsHTTP(w http.ResponseWriter, r *http.Request, route string) {
	w.Header().Set("Cache-Control", "no-store")
	if err := loadReportDefinitions(); err != nil {
		fail(w, 500, "report catalog unavailable")
		return
	}
	if route == "reports" && r.Method == "GET" {
		ids := make([]string, 0, len(reportDefinitions))
		for id := range reportDefinitions {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		respond(w, 200, map[string]any{"ok": true, "reports": ids, "crystal_required": false, "formats": []string{"html", "json", "pdf"}})
		return
	}
	id := strings.TrimPrefix(route, "reports/")
	if _, ok := reportDefinitions[id]; !ok {
		fail(w, 404, "unknown CNAS report")
		return
	}
	if r.Method != "POST" {
		fail(w, 405, "POST required")
		return
	}
	var in cnasReportInput
	if e := decodeLimit(w, r, &in, 8<<20); e != nil {
		fail(w, 400, e.Error())
		return
	}
	if in.Format != "" && in.Format != "html" && in.Format != "json" && in.Format != "pdf" {
		fail(w, 400, "format must be html, json or pdf")
		return
	}
	source, e := cnasReportHTML(id, in)
	if e != nil {
		fail(w, 400, e.Error())
		return
	}
	if in.Format == "json" {
		respond(w, 200, map[string]any{"ok": true, "report": id, "html": source, "crystal_required": false, "cnas_contacted": false, "legal_conformity_certified": false})
		return
	}
	if in.Format == "pdf" {
		select {
		case prescriptionRenderSlots <- struct{}{}:
			defer func() { <-prescriptionRenderSlots }()
		default:
			fail(w, 429, "renderer busy")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		renderer, err := htmlprintformatter.NewRenderer(ctx, htmlprintformatter.Settings{ChromePath: os.Getenv("CHROME_PATH"), MaxConcurrent: 1, MaxBodyBytes: 16 << 20, DefaultTimeoutMS: 45000}, func(string, ...interface{}) {})
		if err != nil {
			fail(w, 503, "PDF export requires Chrome/Chromium; standalone HTML needs only a browser")
			return
		}
		defer renderer.Close()
		_, pdf, err := renderer.RenderPDF(ctx, htmlprintformatter.Request{HTML: source, WaitForPrintReady: true}, id)
		if err != nil {
			fail(w, 422, "report rendering failed: "+err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `inline; filename="`+id+`.pdf"`)
		w.Write(pdf)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, source)
}
