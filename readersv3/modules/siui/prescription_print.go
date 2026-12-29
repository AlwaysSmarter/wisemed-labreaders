package siui

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"strings"
	"time"

	"wisemed-labreaders/readersv3/modules/htmlprintformatter"
)

// This endpoint only renders. It never allocates numbers, signs, or contacts CNAS.
type prescriptionPrintInput struct {
	BarcodeXML    string   `json:"barcode_xml"`
	ProviderName  string   `json:"provider_name"`
	PhysicianName string   `json:"physician_name"`
	DrugNames     []string `json:"drug_names"`
	Format        string   `json:"format"`
}
type prescriptionPrintRow struct{ Position, Code, Diagnosis, List, Name, Dose, Quantity, Days string }
type prescriptionPrintView struct {
	Provider, Physician, Series, Number, Date, Stencil, Contract, House, CUI string
	Patient, CID, Address, Category, Country, Days, Source, Mode             string
	Rows                                                                     []prescriptionPrintRow
	Barcode                                                                  template.URL
}

var prescriptionRenderSlots = make(chan struct{}, 2)

func preparePrescriptionPrint(ctx context.Context, in prescriptionPrintInput) (map[string]any, error) {
	// Diagnose missing source mappings before the generic XSD guard. Report only
	// field labels and row positions, never patient or medication values.
	if err := prescriptionPrintFields([]byte(in.BarcodeXML)); err != nil {
		return nil, err
	}
	if err := validateSchema(ctx, "PEBarcode.xsd", []byte(in.BarcodeXML)); err != nil {
		return nil, err
	}
	root, err := parseXML([]byte(in.BarcodeXML))
	if err != nil {
		return nil, err
	}
	if root.XMLName.Space != "http://www.cnas.ro/pel/1.0" || root.XMLName.Local != "P" {
		return nil, errors.New("a complete P prescription is required; preprinted O forms are not prescriptions")
	}
	for _, k := range []string{"SC", "SN", "PS", "CC", "CN", "CT", "OU", "ID"} {
		if strings.TrimSpace(root.attr(k)) == "" {
			return nil, fmt.Errorf("missing prescription field %s", k)
		}
	}
	pd := root.child("PD")
	if pd.XMLName.Local == "" {
		return nil, errors.New("PD prescription details required")
	}
	for _, k := range []string{"CD", "FN", "LN", "CT", "MR", "S", "PT"} {
		if strings.TrimSpace(pd.attr(k)) == "" {
			return nil, fmt.Errorf("missing prescription details %s", k)
		}
	}
	rows := []prescriptionPrintRow{}
	for _, d := range root.Children {
		if d.XMLName.Local == "D" {
			for _, k := range []string{"AS", "C", "PF", "LT"} {
				if strings.TrimSpace(d.attr(k)) == "" {
					return nil, fmt.Errorf("missing drug field %s", k)
				}
			}
			name := d.attr("AS") + " / " + d.attr("C") + " / " + d.attr("PF")
			if len(in.DrugNames) > len(rows) && in.DrugNames[len(rows)] != "" {
				name = in.DrugNames[len(rows)]
			}
			rows = append(rows, prescriptionPrintRow{d.attr("CN"), d.attr("CD"), d.attr("DC") + " " + d.attr("CM"), d.attr("LT"), name, d.attr("D"), d.attr("Q"), d.attr("TD")})
		}
	}
	if len(rows) == 0 || len(rows) > 7 {
		return nil, errors.New("prescription must contain 1..7 drug rows")
	}
	if len(in.DrugNames) != 0 && len(in.DrugNames) != len(rows) {
		return nil, errors.New("drug_names must match drug rows")
	}
	packed, err := invoiceZIP("prescription.xml", []byte(in.BarcodeXML))
	if err != nil {
		return nil, err
	}
	png, err := invoiceBarcode(packed)
	if err != nil {
		return nil, errors.New("prescription exceeds DataMatrix capacity; nothing was truncated")
	}
	v := prescriptionPrintView{Provider: in.ProviderName, Physician: in.PhysicianName, Series: root.attr("SC"), Number: root.attr("SN"), Date: root.attr("ID"), Stencil: root.attr("PS"), Contract: root.attr("CN"), House: root.attr("OU"), CUI: root.attr("CC"), Patient: pd.attr("LN") + " " + pd.attr("FN"), CID: pd.attr("CD"), Address: pd.attr("FA"), Category: pd.attr("PT"), Country: pd.attr("CT"), Days: pd.attr("DT"), Source: pd.attr("S"), Mode: pd.attr("RO"), Rows: rows, Barcode: template.URL("data:image/png;base64," + png)}
	var html bytes.Buffer
	if err := prescriptionPrintTemplate.Execute(&html, v); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "barcode_xml": in.BarcodeXML, "barcode_zip_base64": base64.StdEncoding.EncodeToString(packed), "barcode_png_base64": png, "barcode_format": "DataMatrix ECC200", "html": html.String(), "cnas_contacted": false, "signed": false, "layout_verified_against_rpt": false, "layout_status": "preview_only_no_electronic_rpt_reference"}, nil
}
func (m *Module) prescriptionPrintHTTP(w http.ResponseWriter, r *http.Request, route string) {
	w.Header().Set("Cache-Control", "no-store")
	if route != "prescription/barcode" && route != "prescription/preview" {
		fail(w, 404, "unknown prescription rendering endpoint")
		return
	}
	if r.Method != "POST" {
		fail(w, 405, "POST required")
		return
	}
	var in prescriptionPrintInput
	if err := decode(w, r, &in); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if in.Format != "" && in.Format != "json" && in.Format != "pdf" && in.Format != "html" && in.Format != "png" {
		fail(w, 400, "format must be json, html, pdf or png")
		return
	}
	if (route == "prescription/barcode" && in.Format != "" && in.Format != "json" && in.Format != "png") || (route == "prescription/preview" && in.Format == "png") {
		fail(w, 400, "barcode supports json/png; preview supports json/html/pdf")
		return
	}
	result, err := preparePrescriptionPrint(r.Context(), in)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	if route == "prescription/barcode" {
		if in.Format == "png" {
			data, err := base64.StdEncoding.DecodeString(result["barcode_png_base64"].(string))
			if err != nil {
				fail(w, 500, "barcode encoding failed")
				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.Write(data)
			return
		}
		delete(result, "html")
		respond(w, 200, result)
		return
	}
	if in.Format == "html" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, result["html"])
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
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		renderer, e := htmlprintformatter.NewRenderer(ctx, htmlprintformatter.Settings{ChromePath: os.Getenv("CHROME_PATH"), MaxConcurrent: 1, MaxBodyBytes: 4 << 20, DefaultTimeoutMS: 30000}, func(string, ...interface{}) {})
		if e != nil {
			fail(w, 503, "PDF renderer unavailable; install Chrome/Chromium or configure CHROME_PATH")
			return
		}
		defer renderer.Close()
		_, pdf, e := renderer.RenderPDF(ctx, htmlprintformatter.Request{HTML: result["html"].(string)}, "prescription-preview")
		if e != nil {
			fail(w, 500, "prescription PDF rendering failed")
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `inline; filename="prescription-preview.pdf"`)
		w.Write(pdf)
		return
	}
	respond(w, 200, result)
}

var prescriptionPrintTemplate = template.Must(template.New("prescription").Parse(`<!doctype html><html lang="ro"><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'"><style>
@page {size:A4 portrait;margin:12mm}*{box-sizing:border-box}body{font:11px Arial,sans-serif;color:#111;margin:0}main{width:186mm;margin:auto}h1{text-align:center;font-size:17px;margin:12px 0 4px}h2{font-size:12px;margin:0;padding:5px;background:#eee;border-bottom:1px solid}section{border:1px solid;margin:9px 0}.line{padding:5px 7px;display:flex;gap:14px}.line span{flex:1;overflow-wrap:anywhere}table{border-collapse:collapse;width:100%;table-layout:fixed}th,td{border:1px solid;padding:5px;overflow-wrap:anywhere;vertical-align:top}th{font-size:10px;background:#eee}tr{break-inside:avoid}.barcode{image-rendering:pixelated;width:45mm;height:45mm}.bottom{display:flex;justify-content:space-between;margin-top:12px;break-inside:avoid}.notice{border:2px solid #444;text-align:center;padding:6px;font-weight:bold}.small{font-size:9px;color:#444}.sign{border-top:1px dotted;margin-top:40px;padding-top:5px}footer{margin-top:15px;font-size:9px;text-align:center}</style></head><body><main>
<div class="notice">PREVIZUALIZARE TEHNICĂ — NU SE UTILIZEAZĂ LA ELIBERARE</div>
<h1>PRESCRIPȚIE MEDICALĂ ELECTRONICĂ</h1><div style="text-align:center">Componenta prescriere · Seria <b>{{.Series}}</b> · Număr <b>{{.Number}}</b> · Data {{.Date}}</div>
<section><h2>1. Furnizor / medic prescriptor</h2><div class="line"><span>Unitatea medicală: <b>{{.Provider}}</b></span><span>CUI: {{.CUI}}</span></div><div class="line"><span>Contract: {{.Contract}}</span><span>Casa de asigurări: {{.House}}</span></div><div class="line"><span>Medic: {{.Physician}}</span><span>Parafă: {{.Stencil}}</span><span>Sursă: {{.Source}}</span></div></section>
<section><h2>2. Datele pacientului</h2><div class="line"><span>Nume și prenume: <b>{{.Patient}}</b></span><span>CID: {{.CID}}</span></div><div class="line"><span>Adresa: {{.Address}}</span></div><div class="line"><span>Categoria: {{.Category}}</span><span>Țara: {{.Country}}</span><span>Zile tratament: {{.Days}}</span></div></section>
<h2>3. Medicamente prescrise</h2><table><colgroup><col style="width:5%"><col style="width:12%"><col style="width:9%"><col style="width:34%"><col style="width:18%"><col style="width:12%"><col style="width:10%"></colgroup><thead><tr><th>Nr.</th><th>Diagnostic</th><th>Listă</th><th>DCI / medicament / concentrație / formă</th><th>Doză zilnică</th><th>Cantitate</th><th>Zile</th></tr></thead><tbody>{{range .Rows}}<tr><td>{{.Position}}</td><td>{{.Diagnosis}}</td><td>{{.List}}</td><td>{{.Name}}<br><span class="small">{{.Code}}</span></td><td>{{.Dose}}</td><td>{{.Quantity}}</td><td>{{.Days}}</td></tr>{{end}}</tbody></table>
<div class="bottom"><div><img class="barcode" src="{{.Barcode}}" alt="DataMatrix prescripție"><div class="small">PEBarcode XML · ZIP · DataMatrix ECC200</div></div><div style="width:75mm"><div>Data prescrierii: {{.Date}}</div><div class="sign">Semnătura și parafa medicului</div><div class="small">Generarea acestui preview nu semnează, nu validează și nu raportează rețeta la CNAS.</div></div></div>
<footer>Layout tehnic provizoriu. Șablonul RPT furnizat este pentru formular pretipărit; layout-ul electronic nu este certificat.</footer></main></body></html>`))
