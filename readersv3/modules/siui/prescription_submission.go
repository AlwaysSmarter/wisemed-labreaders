package siui

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

// prescriptionSubmission records the public identity selected for this exact
// immutable job configuration, together with the original CNAS response bytes.
// This is TLS client authentication evidence, NOT a CMS/PAdES signature on the
// printable PDF. Patient-card signatures remain in the submitted PE XML.
// Never put PINs, private keys, licences or OCSP/Authorization headers here.
type prescriptionSubmission struct {
	Certificate     *Certificate `json:"certificate,omitempty"`
	CertificateRole string       `json:"certificate_role"`
	Store           string       `json:"certificate_store"`
	SubmittedAt     string       `json:"submitted_at,omitempty"`
	ReceivedAt      string       `json:"received_at,omitempty"`
	HTTPStatus      int          `json:"http_status,omitempty"`
	ContentType     string       `json:"content_type,omitempty"`
	ResponseBase64  string       `json:"response_base64,omitempty"`
}

// Resolving against the job's frozen thumbprint avoids attributing an older
// submission to whichever certificate happens to be selected when it is printed.
// Enumeration reads public certificate metadata; it never signs or asks for PIN.
func (n nativeBackend) submissionCertificate(context.Context) (*Certificate, error) {
	certificates, err := discoveryCertificates(n.cfg)
	if err != nil {
		return nil, err
	}
	for _, certificate := range certificates {
		if strings.EqualFold(strings.ReplaceAll(certificate.Thumbprint, " ", ""), strings.ReplaceAll(n.cfg.Thumbprint, " ", "")) {
			copy := certificate
			return &copy, nil
		}
	}
	return nil, errors.New("configured prescription submission certificate unavailable")
}

func (c *client) preparePrescriptionSubmission(ctx context.Context) error {
	c.prescriptionSubmission = &prescriptionSubmission{CertificateRole: "tls_client_authentication", Store: c.cfg.Store}
	if provider, ok := c.backend.(interface {
		submissionCertificate(context.Context) (*Certificate, error)
	}); ok {
		cert, err := provider.submissionCertificate(ctx)
		if err != nil {
			return err
		}
		if cert == nil || cert.SerialNumber == "" || cert.Owner == "" || cert.Issuer == "" || cert.NotBefore == "" || !strings.EqualFold(strings.ReplaceAll(cert.Thumbprint, " ", ""), strings.ReplaceAll(c.cfg.Thumbprint, " ", "")) {
			return errors.New("incomplete or mismatched prescription submission certificate")
		}
		c.prescriptionSubmission.Certificate = cert
	}
	return nil
}

func (c *client) recordPrescriptionResponse(status int, contentType string, data []byte) {
	if c.prescriptionSubmission == nil {
		return
	}
	c.prescriptionSubmission.ReceivedAt = time.Now().UTC().Format(time.RFC3339Nano)
	c.prescriptionSubmission.HTTPStatus = status
	c.prescriptionSubmission.ContentType = contentType
	c.prescriptionSubmission.ResponseBase64 = base64.StdEncoding.EncodeToString(data)
}
