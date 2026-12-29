package htmlprintformatter

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// OpenPassword distinguishes a missing field (ordinary PDF) from an explicitly
// empty or null field, which would otherwise silently disable encryption.
type OpenPassword string

func (p *OpenPassword) UnmarshalJSON(data []byte) error {
	var value string
	if json.Unmarshal(data, &value) != nil || !OpenPassword(value).valid() {
		return errors.New("pdf_password must contain 1 to 127 printable ASCII characters including a non-space character")
	}
	*p = OpenPassword(value)
	return nil
}

// Portable PDF passwords. Reject control characters and values that would be
// truncated or normalized differently by different PDF readers.
func (p OpenPassword) valid() bool {
	if len(p) > 127 || strings.TrimSpace(string(p)) == "" {
		return false
	}
	for _, r := range p {
		if r < 32 || r > 126 {
			return false
		}
	}
	return true
}

var configurePDF sync.Once

// Encrypt only PDFs produced by Chromium, entirely in memory. An independent
// per-document owner credential avoids reusable privileged access. Never expose
// the raw PDF, credentials or library diagnostics on a failure.
func encryptPDF(plain []byte, password OpenPassword) (protected []byte, err error) {
	failed := failure("pdf_encryption_failed", "Could not protect the PDF", 502)
	defer func() {
		if recover() != nil {
			protected = nil
			err = failed
		}
	}()
	if !password.valid() {
		return nil, failed
	}
	configurePDF.Do(api.DisableConfigDir)
	var key [32]byte
	if _, e := rand.Read(key[:]); e != nil {
		return nil, failed
	}
	cfg := model.NewAESConfiguration(string(password), base64.RawURLEncoding.EncodeToString(key[:]), 256)
	cfg.Offline = true
	cfg.Permissions = model.PermissionsAll
	var out bytes.Buffer
	if e := api.Encrypt(bytes.NewReader(plain), &out, cfg); e != nil || out.Len() == 0 {
		return nil, failed
	}
	return out.Bytes(), nil
}
