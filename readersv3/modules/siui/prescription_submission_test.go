package siui

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/xml"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type prescriptionTLSBackend struct {
	simulatedBackend
	certificate Certificate
}

func (b *prescriptionTLSBackend) submissionCertificate(context.Context) (*Certificate, error) {
	c := b.certificate
	return &c, nil
}

// Real mutual TLS, real bridge worker/API, real PHP models and MySQL transactions.
// The PHP side shadows application tables with connection-local temporary tables.
// A generated test certificate is never installed into an OS store or sent to CNAS.
func TestPrescriptionWiseMEDEndToEnd(t *testing.T) {
	root := os.Getenv("WISEMED_E2E_ROOT")
	if root == "" {
		t.Skip("requires WiseMED checkout, development MySQL and Chrome")
	}
	dir := os.Getenv("WISEMED_E2E_OUTPUT")
	if dir == "" {
		dir = t.TempDir()
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	runPHP := func(script string, args ...string) {
		t.Helper()
		cmd := exec.Command("php", append([]string{filepath.Join(root, "tests/siui", script)}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("PHP %s: %v\n%s", script, err, out)
		} else {
			t.Log(strings.TrimSpace(string(out)))
		}
	}
	runPHP("prescription_pdf_e2e_prepare.php", dir)
	response, err := os.ReadFile(filepath.Join(dir, "response.xml"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(123456), Subject: pkix.Name{CommonName: "SEMNATAR FICTIV TEST"}, NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	var submissions atomic.Int32
	cnas := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) != 1 || r.TLS.PeerCertificates[0].SerialNumber.Cmp(leaf.SerialNumber) != 0 {
			t.Error("wrong client certificate")
			http.Error(w, "certificate", 403)
			return
		}
		if strings.Contains(r.URL.Path, "/OCSP/") {
			w.Header().Set("OSCP_RESPONSE", "test-session")
			return
		}
		if r.URL.Path != "/svapntws/services/EPrescriptionWS" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		node, e := parseXML(raw)
		if e != nil {
			t.Error(e)
			http.Error(w, "xml", 400)
			return
		}
		op := node.child("Body").Children[0]
		if op.XMLName.Local != "processPrescribedPrescription" {
			t.Error("wrong operation")
		}
		submissions.Add(1)
		var escaped strings.Builder
		_ = xml.EscapeText(&escaped, response)
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		fmt.Fprintf(w, `<s:Envelope xmlns:s="%s"><s:Body><m:processPrescribedPrescriptionResponse xmlns:m="%s"><processPrescribedPrescriptionReturn>%s</processPrescribedPrescriptionReturn></m:processPrescribedPrescriptionResponse></s:Body></s:Envelope>`, soapNS, op.XMLName.Space, escaped.String())
	}))
	cnas.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	cnas.StartTLS()
	defer cnas.Close()
	transport := cnas.Client().Transport.(*http.Transport).Clone()
	transport.TLSClientConfig = transport.TLSClientConfig.Clone()
	transport.TLSClientConfig.Certificates = []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}}
	cert := Certificate{Owner: leaf.Subject.CommonName, SerialNumber: strings.ToUpper(leaf.SerialNumber.Text(16)), Thumbprint: fmt.Sprintf("%X", sha1.Sum(der)), Subject: leaf.Subject.String(), Issuer: leaf.Issuer.String(), NotBefore: leaf.NotBefore.Format(time.RFC3339), NotAfter: leaf.NotAfter.Format(time.RFC3339), Valid: true, HasPrivateKey: true}
	backend := &prescriptionTLSBackend{simulatedBackend: simulatedBackend{http: &http.Client{Transport: transport, Timeout: 30 * time.Second}}, certificate: cert}
	m, rt := serviceTestModule(t, backend)
	m.mu.Lock()
	m.cfg.BaseURL = cnas.URL
	m.cfg.PEBaseURL = cnas.URL
	m.cfg.Thumbprint = cert.Thumbprint
	m.mu.Unlock()
	bridge := httptest.NewServer(rt.mux)
	defer bridge.Close()
	runPHP("prescription_pdf_e2e_mysql.php", dir, bridge.URL)
	if submissions.Load() != 1 {
		t.Fatalf("expected one submission, got %d", submissions.Load())
	}
	// Verify the actual PDF contains all three footer paragraphs and medication.
	out, err := exec.Command("pdftotext", filepath.Join(dir, "prescription-e2e.pdf"), "-").CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	for _, want := range []string{"SEMNATAR FICTIV TEST", "1E240", "TEST-CNAS-123", "MEDICAMENT FICTIV", "455/2001", "thinkIT ring"} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("missing printed %q", want)
		}
	}
}
