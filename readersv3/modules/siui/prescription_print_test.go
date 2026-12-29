package siui

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/makiuchi-d/gozxing"
	zx "github.com/makiuchi-d/gozxing/datamatrix"
	"image/png"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func examplePrescription() prescriptionPrintInput {
	return prescriptionPrintInput{ProviderName: "UNITATE FICTIVĂ — TEST", PhysicianName: "MEDIC TEST", DrugNames: []string{"MEDICAMENT FICTIV — NUMAI TEST"}, BarcodeXML: `<?xml version="1.0" encoding="UTF-8"?><P xmlns="http://www.cnas.ro/pel/1.0" SC="TEST" SN="1" PS="TEST" CC="00000000" CN="TEST" CT="CLIN" OU="CAS-DJ" ID="2026-12-07"><PD S="AMB" PT="SALARIAT" TY="E" CD="00000000000000000000" FN="TEST" LN="PACIENT FICTIV" CT="ROM" AC="false" MR="TEST-1" DT="30" RO="0" IT="0" SX="1" BD="1990-01-01" FP="false"/><D CD="TEST" DC="000" DT="CRONIC" LT="A" CN="1" BP="false" AS="SUBSTANȚĂ TEST" C="TEST" PF="TEST" D="DATE FICTIVE" Q="30" TC="2" IT="0" TD="30"/></P>`}
}
func TestPrescriptionBarcodeRoundtrip(t *testing.T) {
	in := examplePrescription()
	result, err := preparePrescriptionPrint(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := base64.StdEncoding.DecodeString(result["barcode_png_base64"].(string))
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	bitmap, _ := gozxing.NewBinaryBitmapFromImage(img)
	decoded, err := zx.NewDataMatrixReader().Decode(bitmap, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(decoded.GetText())
	packed, _ := base64.StdEncoding.DecodeString(result["barcode_zip_base64"].(string))
	if !bytes.Equal(raw, packed) {
		t.Fatal("DataMatrix changed binary ZIP bytes")
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != 1 {
		t.Fatal("one XML required")
	}
	f, _ := zr.File[0].Open()
	xml, _ := io.ReadAll(f)
	f.Close()
	if string(xml) != in.BarcodeXML {
		t.Fatal("XML changed")
	}
	if result["layout_verified_against_rpt"] != false || result["cnas_contacted"] != false {
		t.Fatal("false certification")
	}
	if dir := os.Getenv("CNAS_PREVIEW_OUTPUT"); dir != "" {
		os.MkdirAll(dir, 0755)
		for name, body := range map[string][]byte{"prescription-preview.html": []byte(result["html"].(string)), "prescription-datamatrix.png": data, "prescription-barcode.xml": xml} {
			if err := os.WriteFile(filepath.Join(dir, name), body, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
func TestPrescriptionRejectUnresolvedAndUnsafeInput(t *testing.T) {
	for _, xml := range []string{strings.Replace(examplePrescription().BarcodeXML, `MR="TEST-1"`, `MR="???"`, 1), strings.Replace(examplePrescription().BarcodeXML, `<PD`, `<wm:UnresolvedMapping xmlns:wm="urn:wisemed:cnas:unresolved"/><PD`, 1), strings.Replace(examplePrescription().BarcodeXML, `Q="30"`, `Q="invalid"`, 1), `<!DOCTYPE P [<!ENTITY x SYSTEM "file:///etc/passwd">]>` + examplePrescription().BarcodeXML} {
		if _, err := preparePrescriptionPrint(context.Background(), prescriptionPrintInput{BarcodeXML: xml}); err == nil {
			t.Fatal("accepted unsafe XML")
		}
	}
	in := examplePrescription()
	in.ProviderName = `<script>alert(1)</script>`
	r, err := preparePrescriptionPrint(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r["html"].(string), in.ProviderName) {
		t.Fatal("HTML injection")
	}
}

func TestPrescriptionMissingFieldsAreActionable(t *testing.T) {
	in := examplePrescription()
	in.BarcodeXML = strings.Replace(in.BarcodeXML, `MR="TEST-1"`, `MR="???"`, 1)
	in.BarcodeXML = strings.Replace(in.BarcodeXML, `CT="ROM"`, `CT="???"`, 1)
	in.BarcodeXML = strings.Replace(in.BarcodeXML, `BP="false"`, `BP="???"`, 1)
	// Row numbers come from document order, not a possibly invalid CN value.
	in.BarcodeXML = strings.Replace(in.BarcodeXML, `</P>`, `<D AS="X" C="X" PF="X" LT="A" TM="???" CN="PRIVATE-VALUE"/></P>`, 1)
	_, err := preparePrescriptionPrint(context.Background(), in)
	if err == nil {
		t.Fatal("accepted missing mappings")
	}
	for _, want := range []string{"numar_registru_cons", "Cetățenia pacientului [PD.CT]", "Medicamentul 1: Prescriere conform protocolului", "Medicamentul 2: Numărul lunilor"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q: %v", want, err)
		}
	}
	for _, secret := range []string{"PRIVATE-VALUE", "PACIENT FICTIV", "SUBSTANȚĂ TEST", "00000000000000000000"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatal("diagnostic exposed a source value")
		}
	}
	for _, replacement := range []string{`MR=" "`, ""} {
		in = examplePrescription()
		in.BarcodeXML = strings.Replace(in.BarcodeXML, `MR="TEST-1"`, replacement, 1)
		_, err = preparePrescriptionPrint(context.Background(), in)
		if err == nil || !strings.Contains(err.Error(), "[PD.MR]") {
			t.Fatalf("missing field not identified: %v", err)
		}
	}
}
func TestPrescriptionEndpoints(t *testing.T) {
	_, rt := serviceTestModule(t, &operationBackend{t: t})
	body, _ := json.Marshal(examplePrescription())
	for _, path := range []string{"barcode", "preview"} {
		req := httptest.NewRequest("POST", "/api/siui/prescription/"+path, bytes.NewReader(body))
		req.Header.Set("Authorization", "test-local-session")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		rt.mux.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatal(path, w.Code, w.Body.String())
		}
	}
}

func TestPrescriptionPDF(t *testing.T) {
	if os.Getenv("CNAS_RENDER_PDF_TEST") != "1" {
		t.Skip("requires an installed Chrome/Chromium")
	}
	_, rt := serviceTestModule(t, &operationBackend{t: t})
	in := examplePrescription()
	in.Format = "pdf"
	body, _ := json.Marshal(in)
	req := httptest.NewRequest("POST", "/api/siui/prescription/preview", bytes.NewReader(body))
	req.Header.Set("Authorization", "test-local-session")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	rt.mux.ServeHTTP(w, req)
	if w.Code != 200 || !bytes.HasPrefix(w.Body.Bytes(), []byte("%PDF-")) {
		t.Fatal(w.Code, w.Body.String())
	}
	if dir := os.Getenv("CNAS_PREVIEW_OUTPUT"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, "prescription-preview.pdf"), w.Body.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
