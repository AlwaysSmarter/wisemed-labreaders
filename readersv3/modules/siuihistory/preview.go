package siuihistory

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/digitorus/pkcs7"
	"wisemed-labreaders/readersv3/shared/history"
)

// A preview lives for one authenticated GET. The decoder only receives an
// Open capability: it cannot stage files, change manifests or write to S3.
type previewReader interface {
	Open(context.Context, string, int64) (io.ReadCloser, error)
}

type previewPart struct {
	Label  string `json:"label"`
	Text   string `json:"text"`
	Format string `json:"format"`
	Layers string `json:"layers,omitempty"`
}

const previewLimit = 16 << 20

var errPreviewSize = errors.New("Conținut prea mare pentru previzualizare. Descarcă originalul.")

func previewBytes(r io.Reader, limit int) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if len(b) > limit {
		return nil, errPreviewSize
	}
	if err != nil {
		return nil, errors.New("Nu se poate citi conținutul arhivat.")
	}
	return b, nil
}

// The budget is shared across ZIP entries and nested encodings. Never extract
// entries to disk or interpret their names as local paths.
type previewBuilder struct {
	parts     []previewPart
	remaining int
}

func signedPreview(data []byte) bool {
	return len(data) > 12 && data[0] == 0x30 && bytes.Contains(data[:min(len(data), 32)], []byte{6, 9, 42, 134, 72, 134, 247, 13, 1, 7, 2})
}

func (p *previewBuilder) add(label string, data []byte, layers []string) error {
	if len(p.parts) >= 128 || len(layers) > 6 || len(data) > p.remaining {
		return errPreviewSize
	}
	p.remaining -= len(data)
	next := func(kind string, b []byte) error { return p.add(label, b, append(layers, kind)) }
	if bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil || len(z.File) > 32 {
			return errors.New("Arhivă ZIP invalidă sau cu prea multe fișiere.")
		}
		for _, entry := range z.File {
			if entry.FileInfo().IsDir() {
				continue
			}
			if entry.UncompressedSize64 > uint64(p.remaining) {
				return errPreviewSize
			}
			f, err := entry.Open()
			if err != nil {
				return errors.New("Fișier ZIP indisponibil.")
			}
			b, err := previewBytes(f, p.remaining)
			f.Close()
			if err != nil {
				return err
			}
			if err = p.add(label+" · "+path.Base(entry.Name), b, append(layers, "ZIP")); err != nil {
				return err
			}
		}
		return nil
	}
	if bytes.HasPrefix(data, []byte{31, 139}) {
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return errors.New("Arhivă gzip invalidă.")
		}
		defer gz.Close()
		b, err := previewBytes(gz, p.remaining)
		if err != nil {
			return err
		}
		return next("gzip", b)
	}
	// SignedCms stores the original XML as attached content. Extraction alone
	// makes no statement about certificate trust or signature validity.
	if signedPreview(data) {
		cms, err := pkcs7.Parse(data)
		if err != nil || len(cms.Content) == 0 {
			return errors.New("Documentul CMS nu conține un text accesibil.")
		}
		return next("CMS", cms.Content)
	}
	trimmed := bytes.TrimSpace(data)
	// Only decode identifiable documents. Numeric results, IDs and ordinary
	// strings can be valid Base64 too and must remain exactly as sent.
	if len(trimmed) >= 8 && len(trimmed)%4 == 0 {
		if b, err := base64.StdEncoding.DecodeString(string(trimmed)); err == nil {
			t := bytes.TrimSpace(bytes.TrimPrefix(b, []byte{239, 187, 191}))
			if bytes.HasPrefix(b, []byte("PK\x03\x04")) || bytes.HasPrefix(b, []byte{31, 139}) || (bytes.HasPrefix(t, []byte("<")) && bytes.HasSuffix(t, []byte(">")) && utf8.Valid(t)) || len(t) > 0 && (t[0] == '{' || t[0] == '[') && json.Valid(t) || signedPreview(b) {
				return next("Base64", b)
			}
		}
	}
	if bytes.HasPrefix(trimmed, []byte("&lt;")) && bytes.Contains(trimmed, []byte("&gt;")) {
		return next("XML cu entități", []byte(html.UnescapeString(string(data))))
	}
	if len(trimmed) > 1 && trimmed[0] == '"' {
		var inner string
		if json.Unmarshal(trimmed, &inner) == nil && strings.HasPrefix(strings.TrimSpace(inner), "<") {
			return next("JSON", []byte(inner))
		}
	}
	format, text := "text", string(data)
	switch {
	case !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 || bytes.HasPrefix(data, []byte("%PDF-")):
		format, text = "binary", "Fișier binar. Folosește descărcarea originală."
	case bytes.HasPrefix(bytes.TrimPrefix(trimmed, []byte{239, 187, 191}), []byte("<")):
		format = "xml"
	case len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid(trimmed):
		format = "json"
	}
	p.parts = append(p.parts, previewPart{label, text, format, strings.Join(layers, " → ")})
	return nil
}

// Read the original record rather than the truncated /request summary. The
// response belongs to this same call, including any locally archived download.
// Never fetch a URL contained in a CNAS result.
func previewCall(ctx context.Context, store previewReader, tenant, bridge string, rec history.Record, side string) ([]previewPart, error) {
	open := func(name string) (io.ReadCloser, error) {
		return store.Open(ctx, objectKey(tenant, bridge, rec, name), 0)
	}
	f, err := open("record-gzip")
	if err != nil {
		return nil, errors.New("Înregistrarea originală nu este disponibilă.")
	}
	defer f.Close()
	gz, err := gzip.NewReader(io.LimitReader(f, 64<<20))
	if err != nil {
		return nil, errors.New("Înregistrare gzip invalidă.")
	}
	defer gz.Close()
	raw, err := previewBytes(gz, 64<<20)
	if err != nil {
		return nil, err
	}
	var record struct {
		Parameters map[string]string          `json:"parameters"`
		Result     map[string]json.RawMessage `json:"result"`
		Error      string                     `json:"error"`
	}
	if json.Unmarshal(raw, &record) != nil {
		return nil, errors.New("Format necunoscut al înregistrării.")
	}
	p := previewBuilder{remaining: 3 * previewLimit}
	if side == "request" {
		keys := make([]string, 0, len(record.Parameters))
		for k := range record.Parameters {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if err = p.add(k, []byte(record.Parameters[k]), nil); err != nil {
				return nil, err
			}
		}
	} else {
		if record.Error != "" {
			if err = p.add("Eroare", []byte(record.Error), nil); err != nil {
				return nil, err
			}
		}
		for _, a := range rec.Artifacts {
			if a.Name != "download" {
				continue
			}
			if a.Size > previewLimit {
				return nil, errPreviewSize
			}
			file, err := open(a.Name)
			if err != nil {
				return nil, errors.New("Fișierul răspunsului nu este disponibil.")
			}
			b, err := previewBytes(file, previewLimit)
			file.Close()
			if err != nil || int64(len(b)) != a.Size {
				return nil, errors.New("Fișierul răspunsului este incomplet.")
			}
			if err = p.add("Fișier răspuns", b, nil); err != nil {
				return nil, err
			}
		}
		var values []json.RawMessage
		if v := record.Result["values"]; len(v) > 0 && json.Unmarshal(v, &values) != nil {
			values = []json.RawMessage{v}
		}
		for i, v := range values {
			var text string
			if len(v) > 0 && v[0] == '"' && json.Unmarshal(v, &text) == nil {
				v = []byte(text)
			}
			if err = p.add(fmt.Sprintf("Valoare %d", i+1), v, nil); err != nil {
				return nil, err
			}
		}
		if len(values) == 0 {
			// Session metadata is internal to the bridge, not a CNAS response.
			delete(record.Result, "ocsp")
			delete(record.Result, "file")
			delete(record.Result, "values")
			if len(record.Result) > 0 {
				b, _ := json.MarshalIndent(record.Result, "", "  ")
				if err = p.add("Rezultat", b, nil); err != nil {
					return nil, err
				}
			}
		}
	}
	if len(p.parts) == 0 {
		return []previewPart{}, nil
	}
	return p.parts, nil
}
