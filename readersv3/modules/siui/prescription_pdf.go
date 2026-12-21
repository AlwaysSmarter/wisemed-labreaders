package siui

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"wisemed-labreaders/readersv3/modules/htmlprintformatter"
)

// The background is prepared from SABLON_PE.pdf, not reconstructed from the
// completed patient example. Embed it so every bridge installation has the same
// template without access to the developer's filesystem or external resources.
//
//go:embed assets/prescription/background.svg
var prescriptionPDFBackground []byte

// Non-barcode fields supplement the authoritative PEBarcode XML. Clinical data
// (patient, drugs, doses, dates, categories, series/number) always come from XML.
// Registration/signature metadata are supplied by the calling workflow; this
// renderer neither signs nor allocates a prescription nor contacts CNAS.
type prescriptionPDFInput struct {
	prescriptionPrintInput
	ProviderAddress string                       `json:"provider_address"`
	Registration    *prescriptionPDFRegistration `json:"registration,omitempty"`
	Signature       *prescriptionPDFSignature    `json:"signature,omitempty"`
}
type prescriptionPDFRegistration struct {
	Number string `json:"number"`
	Date   string `json:"date"`
}
type prescriptionPDFSignature struct {
	Signer   string `json:"signer"`
	Serial   string `json:"serial"`
	IssuedAt string `json:"issued_at"`
	Issuer   string `json:"issuer"`
}
type prescriptionPDFField struct {
	X, Y, W, H, Size float64
	Text, Name       string
}
type prescriptionPDFMark struct{ X, Y float64 }
type prescriptionPDFView struct {
	Background, Barcode template.URL
	Fields              []prescriptionPDFField
	Marks               []prescriptionPDFMark
}

// addField creates both copies from the very same value. Field widths/heights
// are bounded; the browser fitting pass rejects overflow instead of truncating
// a drug name, identifier, dosage or any other clinical information.
func (v *prescriptionPDFView) addField(name, text string, x, y, w, h, size float64) {
	for _, offset := range []float64{0, 401} {
		v.Fields = append(v.Fields, prescriptionPDFField{x + offset, y, w, h, size, text, name})
	}
}
func (v *prescriptionPDFView) mark(x, y float64) {
	for _, offset := range []float64{0, 401} {
		v.Marks = append(v.Marks, prescriptionPDFMark{x + offset, y})
	}
}
func prescriptionPDFDate(s string) string {
	if t, e := time.Parse("2006-01-02", s); e == nil {
		return t.Format("02.01.2006")
	}
	return s
}

func preparePrescriptionPDF(ctx context.Context, in prescriptionPDFInput) (string, error) {
	if in.Format != "" && in.Format != "pdf" {
		return "", errors.New("prescription/pdf supports only format=pdf")
	}
	if strings.TrimSpace(in.ProviderName) == "" || strings.TrimSpace(in.PhysicianName) == "" || strings.TrimSpace(in.ProviderAddress) == "" {
		return "", errors.New("provider_name, provider_address and physician_name are required")
	}
	// Reuse XSD validation and the established ZIP -> DataMatrix encoder. The exact
	// supplied XML bytes are encoded, with no reinterpretation or regeneration.
	result, err := preparePrescriptionPrint(ctx, in.prescriptionPrintInput)
	if err != nil {
		return "", err
	}
	root, err := parseXML([]byte(in.BarcodeXML))
	if err != nil {
		return "", err
	}
	pd := root.child("PD")
	drugs := []node{}
	for _, d := range root.Children {
		if d.XMLName.Local == "D" {
			drugs = append(drugs, d)
		}
	}
	if len(drugs) > 7 {
		return "", errors.New("a prescription PDF permits at most 7 medications")
	}
	for i, d := range drugs {
		if d.attr("CN") != strconv.Itoa(i+1) {
			return "", errors.New("drug CN positions must be sequential, starting at 1")
		}
		for _, key := range []string{"D", "Q", "TD"} {
			if strings.TrimSpace(d.attr(key)) == "" {
				return "", fmt.Errorf("drug %d: %s required for printing", i+1, key)
			}
		}
	}
	if utf8.RuneCountInString(pd.attr("CD")) > 20 {
		return "", errors.New("CID exceeds the 20 identifier boxes in the template")
	}
	if in.Registration != nil && (strings.TrimSpace(in.Registration.Number) == "" || strings.TrimSpace(in.Registration.Date) == "") {
		return "", errors.New("registration requires number and date")
	}
	if in.Signature != nil {
		for _, value := range []string{in.Signature.Signer, in.Signature.Serial, in.Signature.IssuedAt, in.Signature.Issuer} {
			if strings.TrimSpace(value) == "" {
				return "", errors.New("signature requires signer, serial, issued_at and issuer")
			}
		}
	}
	v := prescriptionPDFView{
		Background: template.URL("data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(prescriptionPDFBackground)),
		Barcode:    template.URL("data:image/png;base64," + result["barcode_png_base64"].(string)),
	}
	v.addField("series-number", "Serie: "+root.attr("SC")+"    Nr. "+root.attr("SN"), 26, 39, 219, 10, 8)
	v.addField("provider", in.ProviderName, 26, 58, 219, 9, 7)
	v.addField("provider-address", "Adresa: "+in.ProviderAddress, 26, 67, 219, 9, 7)
	v.addField("provider-fiscal-code", "CUI "+root.attr("CC")+"     ROMÂNIA", 26, 76, 219, 9, 7)
	v.addField("contract", "CAS - Contract/convenție   "+root.attr("OU")+"/"+root.attr("CN"), 26, 85, 219, 9, 7)
	v.addField("physician-phone", pd.attr("PP"), 170, 94, 76, 7, 6)
	v.addField("physician-email", pd.attr("PE"), 176, 102, 70, 7, 6)
	// Numeric source values are defined in CommonReportingTypesPE.xsd.
	switch strings.ToUpper(pd.attr("S")) {
	case "0", "5", "MF":
		v.mark(251, 62)
	case "1", "AMB", "CLIN":
		v.mark(251, 74)
	case "2", "SPITAL", "INT":
		v.mark(251, 86)
	default:
		v.mark(251, 98)
	}
	v.addField("medical-register", "FO/RC "+pd.attr("MR"), 197, 144, 58, 9, 7)
	v.addField("patient-last-name", pd.attr("LN"), 97, 155, 157, 9, 7)
	v.addField("patient-first-name", pd.attr("FN"), 97, 164, 157, 9, 7)
	for i, c := range []rune(pd.attr("CD")) {
		v.addField("patient-cid", string(c), 55+float64(i)*10.06, 180, 7.8, 10, 9)
	}
	v.addField("patient-birth-date", prescriptionPDFDate(pd.attr("BD")), 72, 198, 181, 9, 7)
	switch strings.ToUpper(pd.attr("SX")) {
	case "1", "M":
		v.mark(83, 213)
	case "2", "F":
		v.mark(130, 213)
	}
	country := pd.attr("CT")
	if country == "ROM" {
		country = "RO"
	}
	// Replace both preprinted citizenship letters together; foreign citizenship
	// must not accidentally leave the original R/O visible below the new value.
	letters := []rune(country)
	if len(letters) > 0 {
		v.addField("patient-country-first", string(letters[0]), 220, 212, 14, 9, 7)
		v.addField("patient-country-rest", string(letters[1:]), 239, 212, 14, 9, 7)
	}
	category := strings.ToUpper(pd.attr("PT"))
	// Canonical PersonState codes from the bundled CNAS nomenclature; readable
	// aliases remain accepted for compatibility with the earlier preview input.
	aliases := map[string]string{"SAL": "SALARIAT", "COASIG": "COASIGURAT", "PENS": "PENSIONAR",
		"GRAV": "GRAVIDA", "VET": "VETERAN", "REV": "REVOLUTIONAR", "HAND": "HANDICAP",
		"AJSOC": "AJUTOR_SOCIAL", "SOM": "SOMAJ", "LIBER": "LIBER_PROFESIONIST",
		"ACORD": "ACORD_INTERNATIONAL", "PCTR": "PERSONAL_CONTRACTUAL", "PENS600": "PENSIONAR90"}
	if canonical, ok := aliases[category]; ok {
		category = canonical
	}
	categories := map[string]prescriptionPDFMark{
		"SALARIAT": {258, 142}, "COASIGURAT": {258, 151}, "LIBER_PROFESIONIST": {258, 160},
		"COPIL": {258, 169}, "ELEV": {258, 178}, "STUDENT": {258, 178}, "GRAVIDA": {258, 194},
		"PENSIONAR": {258, 203}, "VETERAN": {258, 212}, "PENSIONAR90": {258, 221},
		"REVOLUTIONAR": {330, 142}, "HANDICAP": {330, 151}, "PNS": {330, 160},
		"AJUTOR_SOCIAL": {330, 169}, "SOMAJ": {330, 178}, "PERSONAL_CONTRACTUAL": {330, 187},
		"CE": {330, 196}, "ACORD_INTERNATIONAL": {330, 205},
	}
	if mark, ok := categories[category]; ok {
		v.mark(mark.X, mark.Y)
	} else {
		// No guessed numeric/category mappings: preserve unrecognized nomenclature
		// codes under Other, so a rendering endpoint never changes patient status.
		v.mark(330, 214)
		v.addField("other-patient-category", pd.attr("PT"), 337, 223, 78, 6, 5.5)
	}
	if pd.attr("NA") != "" {
		v.addField("insured-pns", pd.attr("NA"), 356, 160, 59, 7, 6)
	}
	v.addField("pns", pd.attr("N"), 52, 233, 363, 7, 6.5)
	v.addField("prescription-date", prescriptionPDFDate(root.attr("ID")), 87, 246, 158, 8, 7)
	bounds := []float64{24, 35.49, 52.31, 67.48, 82.66, 265.22, 291.88, 349.31, 375.98, 393.21, 417}
	reasons := []string{}
	for i, d := range drugs {
		name := d.attr("AS") + " / " + d.attr("C") + " / " + d.attr("PF")
		if len(in.DrugNames) > i && strings.TrimSpace(in.DrugNames[i]) != "" {
			name = in.DrugNames[i]
		}
		// The supplied template has two lines for the diagnosis/category. Prefer
		// ICD10 when present, otherwise CIM10; both remain in the exact barcode XML.
		diagnosis := d.attr("DC")
		if diagnosis == "" {
			diagnosis = d.attr("CM")
		}
		if d.attr("DO") != "" {
			diagnosis += "\n" + d.attr("DO")
		}
		typ := d.attr("DT")
		switch strings.ToUpper(typ) {
		case "2", "CRONIC":
			typ = "Cr"
		case "0", "ACUT":
			typ = "Ac"
		case "1", "SUBACUT":
			typ = "Sa"
		case "3", "PREVENTIE":
			typ = "Pr"
		}
		treatment := ""
		switch d.attr("IC") {
		case "0":
			treatment = "C"
		case "1":
			treatment = "I"
		}
		list := d.attr("LT")
		if d.attr("DO") != "" {
			list += "-" + d.attr("DO")
		}
		values := []string{strconv.Itoa(i + 1), diagnosis, typ, treatment, name, d.attr("D"), d.attr("Q"), d.attr("TD"), d.attr("LP"), list}
		for j, value := range values {
			v.addField(fmt.Sprintf("drug-%d-column-%d", i+1, j+1), value, bounds[j]+1, 277+float64(i)*14.357, bounds[j+1]-bounds[j]-2, 12.35, 6)
		}
		if d.attr("M") != "" {
			reasons = append(reasons, strconv.Itoa(i+1)+". "+d.attr("M"))
		}
	}
	// The source has a short single-line justification box. Keep that row and use
	// the large unused lower section for longer/multiple justifications, never cut.
	v.addField("justification", strings.Join(reasons, "; "), 35.5, 390, 310, 8, 6)
	v.addField("physician", in.PhysicianName+" / "+root.attr("PS"), 26, 409, 300, 9, 7)
	if len(strings.Join(reasons, "; ")) > 120 {
		for i := range v.Fields {
			if v.Fields[i].Name == "justification" {
				v.Fields[i].Text = "Detalii justificare mai jos."
			}
		}
		v.addField("justification-details", strings.Join(reasons, "\n"), 26, 435, 388, 65, 6.5)
	}
	// Preserve the supplied template wording and 6pt footer typography. Only
	// existing workflow metadata may populate assertions of registration/signing.
	if in.Registration != nil {
		v.addField("registration", "Acest document a fost inregistrat cu numarul "+in.Registration.Number+"/"+in.Registration.Date+" în Sistemul Informatic pentru Prescriptia Electronica al CNAS.", 24, 529, 392, 6.5, 6)
	}
	if in.Signature != nil {
		v.addField("signature-metadata", "Acest document a fost generat si semnat electronic conform prevederilor legii 455/2001 si a HG 1259/2001 de catre: "+in.Signature.Signer+" cu certificatul numarul "+in.Signature.Serial+" din data "+in.Signature.IssuedAt+" emis de "+in.Signature.Issuer+" furnizor de servicii de certificare acreditat conform legii.", 24, 535, 392, 18.5, 6)
	}
	v.addField("software", "Acest document a fost imprimat folosind aplicatia WiseMED dezvoltata de thinkIT ring.", 24, 554, 392, 7, 6)
	var out bytes.Buffer
	if err := prescriptionPDFHTML.Execute(&out, v); err != nil {
		return "", err
	}
	return out.String(), nil
}

func (m *Module) prescriptionPDFHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		fail(w, 405, "POST required")
		return
	}
	var in prescriptionPDFInput
	if err := decode(w, r, &in); err != nil {
		fail(w, 400, err.Error())
		return
	}
	// Share the global render limit with the existing prescription preview, so
	// callers cannot bypass the resource bound by alternating endpoint names.
	select {
	case prescriptionRenderSlots <- struct{}{}:
		defer func() { <-prescriptionRenderSlots }()
	default:
		fail(w, 429, "renderer busy")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	source, err := preparePrescriptionPDF(ctx, in)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	renderer, err := htmlprintformatter.NewRenderer(ctx, htmlprintformatter.Settings{ChromePath: os.Getenv("CHROME_PATH"), MaxConcurrent: 1, MaxBodyBytes: 4 << 20, DefaultTimeoutMS: 30000}, func(string, ...interface{}) {})
	if err != nil {
		fail(w, 503, "PDF renderer unavailable; install Chrome/Chromium or configure CHROME_PATH")
		return
	}
	defer renderer.Close()
	_, pdf, err := renderer.RenderPDF(ctx, htmlprintformatter.Request{HTML: source, WaitForPrintReady: true}, "prescription")
	if err != nil {
		fail(w, 422, "prescription PDF rendering failed; check field lengths and renderer availability")
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="prescription.pdf"`)
	w.Write(pdf)
}

var prescriptionPDFHTML = template.Must(template.New("prescription-pdf").Parse(`<!doctype html><html lang="ro"><head><meta charset="utf-8"><title>Prescripție medicală electronică</title><meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'; script-src 'unsafe-inline'"><style>
@page{size:842pt 595pt;margin:0}*{box-sizing:border-box}html,body{margin:0;padding:0;width:842pt;height:595pt;font-family:Arial,sans-serif;color:#000}main{position:relative;width:842pt;height:595pt;overflow:hidden}.background{position:absolute;inset:0;width:842pt;height:595pt}.field{position:absolute;line-height:1.04;white-space:pre-wrap;overflow-wrap:anywhere;background:transparent}.barcode{position:absolute;top:37pt;width:87pt;height:87pt;image-rendering:pixelated}.mark{position:absolute;width:4pt;height:4pt}.grid{position:absolute;top:276pt;width:393pt;height:100.5pt;pointer-events:none}
</style></head><body><main><img class="background" src="{{.Background}}" alt="Șablon prescripție"><img class="barcode" style="left:328pt" src="{{.Barcode}}" alt="DataMatrix"><img class="barcode" style="left:729pt" src="{{.Barcode}}" alt="DataMatrix">
<svg class="grid" style="left:24pt" viewBox="0 0 393 100.5" preserveAspectRatio="none"><path d="M0 0H393V100.5H0Z M11.49 0V100.5 M28.31 0V100.5 M43.48 0V100.5 M58.66 0V100.5 M241.22 0V100.5 M267.88 0V100.5 M325.31 0V100.5 M351.98 0V100.5 M369.21 0V100.5 M0 14.357H393 M0 28.714H393 M0 43.071H393 M0 57.428H393 M0 71.785H393 M0 86.142H393" fill="none" stroke="black" stroke-width="0.5"/></svg>
<svg class="grid" style="left:425pt" viewBox="0 0 393 100.5" preserveAspectRatio="none"><path d="M0 0H393V100.5H0Z M11.49 0V100.5 M28.31 0V100.5 M43.48 0V100.5 M58.66 0V100.5 M241.22 0V100.5 M267.88 0V100.5 M325.31 0V100.5 M351.98 0V100.5 M369.21 0V100.5 M0 14.357H393 M0 28.714H393 M0 43.071H393 M0 57.428H393 M0 71.785H393 M0 86.142H393" fill="none" stroke="black" stroke-width="0.5"/></svg>
{{range .Fields}}<div class="field" data-field="{{.Name}}" style="left:{{.X}}pt;top:{{.Y}}pt;width:{{.W}}pt;height:{{.H}}pt;font-size:{{.Size}}pt">{{.Text}}</div>{{end}}
{{range .Marks}}<svg class="mark" style="left:{{.X}}pt;top:{{.Y}}pt" viewBox="0 0 4 4"><path d="M0 0L4 4M0 4L4 0" stroke="black" stroke-width="0.6"/></svg>{{end}}
</main><script>
(async()=>{try{await document.fonts.ready;for(const e of document.querySelectorAll('.field')){let size=parseFloat(getComputedStyle(e).fontSize);const min=5.5*96/72;while((e.scrollWidth>e.clientWidth+1||e.scrollHeight>e.clientHeight+1)&&size>min){size=Math.max(min,size-0.2);e.style.fontSize=size+'px';}if(e.scrollWidth>e.clientWidth+1||e.scrollHeight>e.clientHeight+1)throw new Error('Text exceeds template field: '+e.dataset.field);}window.printReady=true;}catch(e){window.printError=e.message;}})();
</script></body></html>`))

// Keep the public contract next to the renderer so template additions cannot
// silently become undocumented API-only fields. Authentication is inherited
// from the bridge dispatcher and the OpenAPI document's global security.
func addPrescriptionPDFOpenAPI(paths map[string]any) {
	properties := map[string]any{}
	for _, name := range []string{"barcode_xml", "provider_name", "provider_address", "physician_name"} {
		properties[name] = map[string]any{"type": "string"}
	}
	properties["barcode_xml"].(map[string]any)["description"] = "Complete PEBarcode.xsd P XML; exact bytes are ZIP-compressed into DataMatrix ECC200. 1..7 drugs; CN positions 1..N; dose, quantity and treatment days required."
	properties["drug_names"] = map[string]any{"type": "array", "maxItems": 7, "items": map[string]any{"type": "string"}, "description": "Optional display names in the same order as XML drugs; when present, count must match."}
	properties["format"] = map[string]any{"type": "string", "enum": []string{"pdf"}, "default": "pdf"}
	for name, fields := range map[string][]string{"registration": {"number", "date"}, "signature": {"signer", "serial", "issued_at", "issuer"}} {
		nested := map[string]any{}
		for _, field := range fields {
			nested[field] = map[string]any{"type": "string"}
		}
		properties[name] = map[string]any{"type": "object", "additionalProperties": false, "required": fields, "properties": nested, "description": "Optional existing workflow metadata. All members required when provided. Rendering does not verify or create CNAS registration/signatures."}
	}
	paths["/api/siui/prescription/pdf"] = map[string]any{"post": map[string]any{
		"operationId": "renderPrescriptionPDF", "tags": []string{"prescription"}, "summary": "Generate a two-copy prescription PDF using SABLON_PE",
		"description": "Authenticated rendering only, on any bridge with Chrome/Chromium. Embedded vector template, A4 landscape, two identical copies with DataMatrix. Does not allocate, sign or submit a prescription. XML values are authoritative; text is escaped and overflowing values are rejected, never truncated.",
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"barcode_xml", "provider_name", "provider_address", "physician_name"}, "properties": properties}}}},
		"responses": map[string]any{
			"200": map[string]any{"description": "Inline PDF, Cache-Control: no-store", "content": map[string]any{"application/pdf": map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}}}},
			"400": map[string]string{"description": "Invalid XML, fields, row count or barcode capacity"}, "401": map[string]string{"description": "Authentication required"},
			"422": map[string]string{"description": "Text does not fit or rendering failed"}, "429": map[string]string{"description": "Renderer busy"}, "503": map[string]string{"description": "Chrome/Chromium unavailable"},
		},
	}}
}
