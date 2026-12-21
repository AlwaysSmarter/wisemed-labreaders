package siui

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/makiuchi-d/gozxing"
	zx "github.com/makiuchi-d/gozxing/datamatrix"
)

func examplePrescriptionPDF(n int) prescriptionPDFInput {
	in := prescriptionPDFInput{prescriptionPrintInput: examplePrescription(), ProviderAddress: "CRAIOVA, Strada Testului nr. 1, DOLJ",
		Registration: &prescriptionPDFRegistration{"TEST-123", "20.12.2026"},
		Signature:    &prescriptionPDFSignature{"MEDIC FICTIV TEST", "CERTIFICAT-FICTIV-123", "01.01.2026", "EMITENT FICTIV TEST"},
	}
	in.ProviderName = "UNITATE FICTIVĂ - TEST"
	in.BarcodeXML = strings.Replace(in.BarcodeXML, `S="AMB" PT="SALARIAT"`, `S="1" PT="SAL" PP="+40000000000" PE="medic@example.test"`, 1)
	in.BarcodeXML = strings.Replace(in.BarcodeXML, `DT="CRONIC"`, `DT="2"`, 1)
	start := strings.Index(in.BarcodeXML, "<D ")
	end := strings.Index(in.BarcodeXML[start:], "/>") + start + 2
	drug := in.BarcodeXML[start:end]
	var rows strings.Builder
	in.DrugNames = nil
	for i := 0; i < n; i++ {
		row := strings.Replace(drug, `CN="1"`, `CN="`+string(rune('1'+i))+`"`, 1)
		row = strings.Replace(row, `DT="2"`, `DT="2" DO="G4" LP="100" IC="0" M="Justificare fictivă pentru verificarea tipăririi"`, 1)
		rows.WriteString(row)
		in.DrugNames = append(in.DrugNames, "MEDICAMENT FICTIV - SUBSTANȚĂ TEST / COMPRIMATE FILMATE / 400 MG + 100 MG")
	}
	in.BarcodeXML = in.BarcodeXML[:start] + rows.String() + in.BarcodeXML[end:]
	return in
}

func TestPrescriptionTemplateValidation(t *testing.T) {
	doc := openAPIDocument()
	path, ok := doc["paths"].(map[string]any)["/api/siui/prescription/pdf"]
	if !ok || path.(map[string]any)["post"].(map[string]any)["operationId"] != "renderPrescriptionPDF" {
		t.Fatal("PDF route missing from OpenAPI")
	}

	in := examplePrescriptionPDF(7)
	html, err := preparePrescriptionPDF(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{in.ProviderName, in.ProviderAddress, "drug-7-column-5", "Acest document a fost inregistrat cu numarul TEST-123/20.12.2026", "conform prevederilor legii 455/2001 si a HG 1259/2001", "furnizor de servicii de certificare acreditat conform legii.", "Acest document a fost imprimat folosind aplicatia WiseMED dezvoltata de thinkIT ring.", "printReady", "842pt 595pt", "left:251pt;top:74pt", "left:258pt;top:142pt"} {
		if !strings.Contains(html, value) {
			t.Fatalf("missing template data %q", value)
		}
	}
	if strings.Count(html, `alt="DataMatrix"`) != 2 {
		t.Fatal("both copies need a barcode")
	}
	for name, change := range map[string]func(*prescriptionPDFInput){
		"eight drugs":      func(x *prescriptionPDFInput) { *x = examplePrescriptionPDF(8) },
		"empty drugs":      func(x *prescriptionPDFInput) { *x = examplePrescriptionPDF(0) },
		"missing provider": func(x *prescriptionPDFInput) { x.ProviderName = "" },
		"missing address":  func(x *prescriptionPDFInput) { x.ProviderAddress = "" },
		"wrong positions":  func(x *prescriptionPDFInput) { x.BarcodeXML = strings.Replace(x.BarcodeXML, `CN="1"`, `CN="2"`, 1) },
		"missing dose": func(x *prescriptionPDFInput) {
			x.BarcodeXML = strings.Replace(x.BarcodeXML, `D="DATE FICTIVE"`, `D=""`, 1)
		},
		"partial registration": func(x *prescriptionPDFInput) { x.Registration.Date = "" },
		"partial certificate":  func(x *prescriptionPDFInput) { x.Signature.Issuer = "" },
		"unsupported format":   func(x *prescriptionPDFInput) { x.Format = "html" },
	} {
		t.Run(name, func(t *testing.T) {
			x := examplePrescriptionPDF(1)
			change(&x)
			if _, err := preparePrescriptionPDF(context.Background(), x); err == nil {
				t.Fatal("accepted invalid request")
			}
		})
	}
	in = examplePrescriptionPDF(1)
	in.ProviderName = `<script>alert("test")</script>`
	html, err = preparePrescriptionPDF(context.Background(), in)
	if err != nil || strings.Contains(html, in.ProviderName) {
		t.Fatal("unescaped input", err)
	}
	in = examplePrescriptionPDF(1)
	in.Registration = nil
	in.Signature = nil
	html, err = preparePrescriptionPDF(context.Background(), in)
	if err != nil || strings.Contains(html, "CERTIFICAT-FICTIV") || strings.Contains(html, `data-field="registration"`) {
		t.Fatal("invented CNAS/signing metadata", err)
	}
}

func TestPrescriptionPDFEndpointGuards(t *testing.T) {
	_, rt := serviceTestModule(t, &operationBackend{t: t})
	for _, tc := range []struct {
		method, auth, body string
		status             int
	}{
		{"POST", "", `{}`, 401},
		{"GET", "test-local-session", ``, 405},
		{"POST", "test-local-session", `{`, 400},
		{"POST", "test-local-session", `{}`, 400},
	} {
		r := httptest.NewRequest(tc.method, "/api/siui/prescription/pdf", strings.NewReader(tc.body))
		r.Header.Set("Authorization", tc.auth)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		rt.mux.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.method, w.Code, w.Body.String())
		}
	}
}

func TestPrescriptionTemplatePDFRender(t *testing.T) {
	if os.Getenv("CNAS_RENDER_PDF_TEST") != "1" {
		t.Skip("requires Chrome/Chromium; set CNAS_RENDER_PDF_TEST=1")
	}
	_, rt := serviceTestModule(t, &operationBackend{t: t})
	for _, n := range []int{1, 7} {
		in := examplePrescriptionPDF(n)
		body, _ := json.Marshal(in)
		r := httptest.NewRequest("POST", "/api/siui/prescription/pdf", bytes.NewReader(body))
		r.Header.Set("Authorization", "test-local-session")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		rt.mux.ServeHTTP(w, r)
		if w.Code != 200 || !bytes.HasPrefix(w.Body.Bytes(), []byte("%PDF-")) {
			t.Fatalf("%d drugs: %d %s", n, w.Code, w.Body.String())
		}
		if w.Header().Get("Content-Type") != "application/pdf" || !strings.Contains(w.Header().Get("Content-Disposition"), "inline") || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("incorrect PDF headers")
		}
		dir := t.TempDir()
		if value := os.Getenv("CNAS_PRESCRIPTION_PDF_OUTPUT"); value != "" {
			dir = value
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		name := "prescription-" + string(rune('0'+n))
		path := filepath.Join(dir, name+".pdf")
		if err := os.WriteFile(path, w.Body.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".json"), body, 0600); err != nil {
			t.Fatal(err)
		}
		// Decode the DataMatrix from the *printed PDF*, not the input PNG. This catches
		// clipping, rotation, scaling and insufficient resolution on either copy.
		if tool, err := exec.LookPath("pdftoppm"); err == nil {
			// At 300 dpi the 87pt code occupies 363px. Crop generously around each copy.
			for _, x := range []string{"1350", "3020"} {
				out := filepath.Join(dir, name+"-barcode-"+x)
				cmd := exec.Command(tool, "-f", "1", "-singlefile", "-r", "300", "-x", x, "-y", "140", "-W", "410", "-H", "410", "-png", path, out)
				if b, err := cmd.CombinedOutput(); err != nil {
					t.Fatal(err, string(b))
				}
				b, err := os.ReadFile(out + ".png")
				if err != nil {
					t.Fatal(err)
				}
				img, err := png.Decode(bytes.NewReader(b))
				if err != nil {
					t.Fatal(err)
				}
				bitmap, _ := gozxing.NewBinaryBitmapFromImage(img)
				decoded, err := zx.NewDataMatrixReader().Decode(bitmap, nil)
				if err != nil {
					t.Fatalf("%s %s barcode: %v", name, x, err)
				}
				raw := []byte(decoded.GetText())
				z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
				if err != nil {
					t.Fatal(err)
				}
				if len(z.File) != 1 {
					t.Fatal("unexpected barcode ZIP contents")
				}
				f, err := z.File[0].Open()
				if err != nil {
					t.Fatal(err)
				}
				xml, err := io.ReadAll(f)
				f.Close()
				if err != nil || string(xml) != in.BarcodeXML {
					t.Fatal("printed barcode does not contain exact input XML", err)
				}
			}
		} else {
			t.Log("pdftoppm unavailable; printed-barcode check skipped")
		}
	}
	// An unprintable value must fail explicitly, never produce a clipped PDF.
	in := examplePrescriptionPDF(1)
	in.ProviderName = strings.Repeat("LONG NAME ", 100)
	body, _ := json.Marshal(in)
	r := httptest.NewRequest("POST", "/api/siui/prescription/pdf", bytes.NewReader(body))
	r.Header.Set("Authorization", "test-local-session")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	rt.mux.ServeHTTP(w, r)
	if w.Code != 422 {
		t.Fatalf("overflow: %d %s", w.Code, w.Body.String())
	}
}
