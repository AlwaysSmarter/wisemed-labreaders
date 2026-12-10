package history

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestRequestFilesPreservePayload(t *testing.T) {
	xml := "<?xml version=\"1.0\"?>\r\n<report a=\"1\" />"
	zipped := []byte{'P', 'K', 0, 1, 2}
	p := map[string]string{"reportXML": xml, "invoiceFile": base64.StdEncoding.EncodeToString(zipped), "pid": "123", "bad/xml": "x"}
	f := RequestFiles(p)
	if len(f) != 2 || string(f["request-reportXML"]) != xml || string(f["request-invoiceFile"]) != string(zipped) {
		t.Fatal(f)
	}
	p["reportXML"] = strings.Repeat("x", 10000)
	if len(RequestPreview(p)["reportXML"]) >= 10000 || len(p["reportXML"]) != 10000 {
		t.Fatal("preview mutated request")
	}
}

func TestTreatmentRequestXML(t *testing.T) {
	xml := `<request xmlns="http://www.cnas.ro/siui/2.0"/>`
	files := RequestFiles(map[string]string{"xmlForm": xml})
	if string(files["request-xmlForm"]) != xml || RequestFilename("request-xmlForm") != "xmlForm.xml" {
		t.Fatal("treatment XML not preserved")
	}
	name, mime := DownloadIdentity("", "confirmTreatmentForm.pdf", []byte("%PDF-1.4\n"))
	if name != "confirmTreatmentForm.pdf" || mime != "application/octet-stream" {
		t.Fatal(name, mime)
	}
}
