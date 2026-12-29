package siuihistory

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"testing"
	"wisemed-labreaders/readersv3/shared/history"
)

type memoryRecord []byte

func (r memoryRecord) Open(context.Context, string, int64) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(r)), nil
}

func TestPreviewSides(t *testing.T) {
	xml := append([]byte("<report>"), bytes.Repeat([]byte("x"), 5000)...)
	xml = append(xml, []byte("</report>")...)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if err := json.NewEncoder(gz).Encode(map[string]any{"parameters": map[string]string{"reportXML": base64.StdEncoding.EncodeToString(xml)}, "result": map[string]any{"values": []string{"<răspuns/>", "12345678"}}}); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	for _, side := range []string{"request", "response"} {
		parts, err := previewCall(context.Background(), memoryRecord(buf.Bytes()), "tenant", "bridge", history.Record{}, side)
		if err != nil {
			t.Fatal(err)
		}
		if side == "request" && (len(parts) != 1 || parts[0].Text != string(xml)) {
			t.Fatal("request mismatch")
		}
		if side == "response" && (len(parts) != 2 || parts[0].Text != "<răspuns/>" || parts[1].Text != "12345678") {
			t.Fatal("response mismatch")
		}
	}
	p := previewBuilder{remaining: 64}
	if p.add("bad", []byte("PK\x03\x04"), nil) == nil {
		t.Fatal("accepted corrupt ZIP")
	}
	if p.add("large", xml, nil) != errPreviewSize {
		t.Fatal("size limit")
	}
}

// Optional external fixture keeps real medical documents out of the repo.
func TestSignedPreviewSample(t *testing.T) {
	if os.Getenv("SIUI_PREVIEW_ZIP") == "" {
		t.Skip("no sample")
	}
	read := func(key string) []byte {
		b, err := os.ReadFile(os.Getenv(key))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	p := previewBuilder{remaining: 3 * previewLimit}
	if err := p.add("reportXML", []byte(base64.StdEncoding.EncodeToString(read("SIUI_PREVIEW_ZIP"))), nil); err != nil {
		t.Fatal(err)
	}
	if len(p.parts) != 1 || p.parts[0].Layers != "Base64 → ZIP → CMS" || p.parts[0].Text != string(read("SIUI_PREVIEW_XML")) {
		t.Fatal("signed XML mismatch")
	}
}
