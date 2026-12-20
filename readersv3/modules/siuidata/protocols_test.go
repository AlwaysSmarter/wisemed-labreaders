package siuidata

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

func TestProtocolPageBoundaries(t *testing.T) {
	text := "DCI: FIRST\n\nProtocol terapeutic corespunzător poziţiei nr. 1, cod (A001E): DCI FIRST\n\nbody\fcontinued\f”Protocol terapeutic corespunzător poziției nr. 342 cod (B02BD02): DCI SECOND\n\nbody\fProtocol terapeutic corespunzător poziţiei nr. 279, cod (B02BD02): DCI THIRD\n\nend\f"
	p, e := parseProtocolPages(text, protocolHeadingAliases())
	if e != nil {
		t.Fatal(e)
	}
	if len(p) != 2 || p[0].Ranges[0] != (protocolRange{1, 2}) || len(p[1].Ranges) != 2 || p[1].Ranges[1] != (protocolRange{4, 4}) {
		t.Fatalf("bad split: %+v", p)
	}
	if !strings.Contains(p[1].Text, "THIRD") || strings.Contains(p[0].Text, "SECOND") {
		t.Fatal("wrong protocol content")
	}
	for _, bad := range []string{"COD PROTOCOL DENUMIRE\nA001E ORLISTATUM", "cover\f" + text, strings.Repeat("body ", 120) + text, strings.Replace(text, "continued", "DCI UNKNOWN", 1), strings.Replace(text, "\fcontinued\f", "\n", 1)} {
		if _, e := parseProtocolPages(bad, protocolHeadingAliases()); e == nil {
			t.Fatalf("accepted unsafe boundaries: %.70s", bad)
		}
	}
}
func TestProtocolMissingHeadingAndSubsection(t *testing.T) {
	text := "Protocol terapeutic corespunzător poziţiei nr. 1 cod (A10BJ06): DCI SEMAGLUTIDUM\n\nbody\fDCI Semaglutidum cu forma farmaceutică comprimate\n\nbody\fDCI TERIPARATIDUM\n\nbody\fDCI SOMATROPINUM\n\nbody\f"
	p, e := parseProtocolPages(text, protocolHeadingAliases())
	if e != nil {
		t.Fatal(e)
	}
	if len(p) != 3 || p[0].Ranges[0].Last != 2 || p[1].Code != "H05AA02" || p[2].Code != "H011Q" {
		t.Fatalf("bad mapping %+v", p)
	}
}
func TestProtocolSourceDiscovery(t *testing.T) {
	html := `<a href="/wp-content/uploads/2026/10/A-C_2026.pdf">lista OCTOMBRIE 2026 A-C</a><a href="/wp-content/uploads/2026/10/D-L_2026.pdf">D-L</a><a href="/wp-content/uploads/2026/11/lista.pdf">lista NOIEMBRIE 2026</a><a href="/wp-content/uploads/2025/10/M-V.pdf">old</a><a href="https://other.invalid/2027/01/evil.pdf">IANUARIE 2027</a><a href="http://cnas.ro/wp-content/uploads/2027/01/a.pdf">bad</a><a href="/wp-content/uploads/2026/10/A-C_2026.pdf">duplicate</a>`
	s, e := protocolSources(strings.NewReader(html))
	if e != nil {
		t.Fatal(e)
	}
	if len(s) != 3 || s[0].Date != "2026-10-01" || s[2].Date != "2026-11-01" {
		t.Fatalf("wrong candidates %+v", s)
	}
	if protocolSourceGroup("A-C_2026.pdf") != protocolSourceGroup("A-C_2027.pdf") {
		t.Fatal("volume identity changes with year")
	}
	if protocolSourceGroup("D-L_2026-1.pdf") == protocolSourceGroup("D-L_2026-2.pdf") {
		t.Fatal("separate volume parts share an identity")
	}
}
func TestProtocolDownloadTokenContract(t *testing.T) {
	m := &Module{key: []byte(strings.Repeat("k", 32))}
	id := uuid.NewString()
	now := time.Now().Truncate(time.Second)
	for _, tc := range []struct {
		name string
		c    jwt.RegisteredClaims
	}{
		{"expired", jwt.RegisteredClaims{Issuer: "wisemed-siui-data", Audience: jwt.ClaimStrings{"siui-data-protocol-download"}, Subject: id, IssuedAt: jwt.NewNumericDate(now.Add(-25 * time.Hour)), ExpiresAt: jwt.NewNumericDate(now.Add(-time.Hour))}},
		{"api audience", jwt.RegisteredClaims{Issuer: "wisemed-siui-data", Audience: jwt.ClaimStrings{"siui-data-api"}, Subject: id, IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour))}},
		{"too long", jwt.RegisteredClaims{Issuer: "wisemed-siui-data", Audience: jwt.ClaimStrings{"siui-data-protocol-download"}, Subject: id, IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(25 * time.Hour))}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, tc.c).SignedString(m.key)
			w := httptest.NewRecorder()
			m.protocolDownloadHTTP(w, httptest.NewRequest("GET", protocolDownloadPath+"?token="+token, nil))
			if w.Code != 401 {
				t.Fatalf("HTTP %d", w.Code)
			}
		})
	}
}

// Real CNAS volumes remain local reference inputs, not repository test fixtures.
// This optional check exercises every page boundary and the original-page splitter.
func TestProtocolCNASPDFs(t *testing.T) {
	if os.Getenv("SIUI_PROTOCOL_PDF_TEST") != "1" {
		t.Skip("set SIUI_PROTOCOL_PDF_TEST=1 for the local CNAS volumes")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	for _, tc := range []struct {
		name  string
		count int
	}{{"A-C_2026.pdf", 130}, {"D-L_2026.pdf", 219}, {"M-V_2026.pdf", 88}} {
		t.Run(tc.name, func(t *testing.T) {
			filename, err := filepath.Abs(filepath.Join("../../../docs/CNAS/ProtocoaleTerapeutice", tc.name))
			if err != nil {
				t.Fatal(err)
			}
			out := t.TempDir()
			p, err := extractProtocolPDF(ctx, filename, out, protocolHeadingAliases())
			if err != nil {
				t.Fatal(err)
			}
			if len(p) != tc.count {
				t.Fatalf("got %d protocols, expected %d", len(p), tc.count)
			}
			for _, v := range p {
				b, err := exec.CommandContext(ctx, "pdftotext", "-layout", v.File, "-").Output()
				if err != nil {
					t.Fatal(err)
				}
				// Text must match the source pages, including tables and sub-sections.
				if strings.Join(strings.Fields(string(b)), " ") != strings.Join(strings.Fields(v.Text), " ") {
					t.Fatalf("extracted text differs from source for %s", v.Code)
				}
			}
			t.Logf("verified %d protocols from %s", len(p), tc.name)
		})
	}
}

func TestProtocolCurrentOnlyIntegration(t *testing.T) {
	m, server := newTestModule(t, testPostgresSettings(t))
	ctx := context.Background()
	db, err := m.database(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	_, err = db.Exec(ctx, `INSERT INTO siui_data_protocols(id,code,title,body,pdf,page_ranges,source_group,source_name,source_date,source_sha256) VALUES($1,'A001E','Example','original text',$2,'[{"first":1,"last":1}]','A-C','A-C_2026.pdf','2026-10-01','hash')`, id, []byte("%PDF-old"))
	if err != nil {
		t.Fatal(err)
	}
	response, err := server.Client().Get(server.URL + prefix + "protocols/download-url?code=A001E")
	if err != nil {
		t.Fatal(err)
	}
	var link struct {
		Success bool `json:"success"`
		Data    struct {
			URL       string `json:"url"`
			ExpiresIn int    `json:"expiresIn"`
		}
	}
	json.NewDecoder(response.Body).Decode(&link)
	response.Body.Close()
	if response.StatusCode != 200 || !link.Success || link.Data.ExpiresIn != 86400 {
		t.Fatalf("link HTTP %d: %+v", response.StatusCode, link)
	}
	// Replacing a document cannot leave historical content accessible by old links.
	_, err = db.Exec(ctx, `UPDATE siui_data_protocols SET pdf=$2,body='new text' WHERE id=$1`, id, []byte("%PDF-current"))
	if err != nil {
		t.Fatal(err)
	}
	download, err := server.Client().Get(link.Data.URL)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(download.Body)
	download.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if download.StatusCode != 200 || string(b) != "%PDF-current" {
		t.Fatalf("download: %d %q", download.StatusCode, b)
	}
	response, err = server.Client().Get(server.URL + prefix + "protocols/download-url?id=" + id)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("id lookup %d", response.StatusCode)
	}
	var count int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM siui_data_protocols WHERE code='A001E'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("current rows %d %v", count, err)
	}
}

func protocolTestPDF(t *testing.T, headings []string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	objects := []string{"", "<< /Type /Pages /Kids ["}
	for i := range headings {
		objects[1] += fmt.Sprintf("%d 0 R ", 4+i*2)
	}
	objects[0] = "<< /Type /Catalog /Pages 2 0 R >>"
	objects[1] += fmt.Sprintf("] /Count %d >>", len(headings))
	objects = append(objects, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	for i, h := range headings {
		stream := "BT /F1 8 Tf 20 800 Td (" + strings.NewReplacer("\\", "\\\\", "(", "\\(", ")", "\\)").Replace(h) + ") Tj 0 -30 Td (Original body) Tj ET\n"
		objects = append(objects, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 842] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", 5+i*2), fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream))
	}
	offsets := []int{0}
	for i, o := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, o := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	filename := filepath.Join(t.TempDir(), "A-C_2026.pdf")
	if err := os.WriteFile(filename, []byte(b.String()), 0600); err != nil {
		t.Fatal(err)
	}
	return filename
}
func TestProtocolImportReplacementIntegration(t *testing.T) {
	if err := protocolPDFTools(); err != nil {
		t.Skip(err)
	}
	m, _ := newTestModule(t, testPostgresSettings(t))
	ctx := context.Background()
	conn, err := m.acquireProtocolWork(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer m.releaseProtocolWork(conn)
	heading := func(code string) string {
		return "Protocol terapeutic corespunzator pozitiei nr. 1, cod (" + code + "): DCI EXAMPLE"
	}
	apply := func(date string, codes ...string) (protocolImportResult, error) {
		var headings []string
		for _, c := range codes {
			headings = append(headings, heading(c))
		}
		filename := protocolTestPDF(t, headings)
		f, e := os.Open(filename)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		dir := t.TempDir()
		staged, hash, e := stageProtocolPDF(f, dir)
		if e != nil {
			t.Fatal(e)
		}
		return importProtocolDocument(ctx, conn, protocolSource{Name: "A-C_2026.pdf", Date: date, Hash: hash}, staged, dir)
	}
	r, err := apply("2026-10-01", "A001E", "A002C")
	if err != nil || r.Imported != 2 {
		t.Fatalf("first %+v %v", r, err)
	}
	r, err = apply("2026-10-01", "A001E", "A002C")
	if err != nil || r.Status != "unchanged" {
		t.Fatalf("dedupe %+v %v", r, err)
	}
	var id string
	conn.QueryRow(ctx, `SELECT id::text FROM siui_data_protocols WHERE code='A001E'`).Scan(&id)
	r, err = apply("2026-11-01", "A001E")
	if err != nil || r.Imported != 1 || r.Removed != 1 {
		t.Fatalf("replace %+v %v", r, err)
	}
	r, err = apply("2026-09-01", "A001E", "A002C")
	if err != nil || r.Imported != 0 {
		t.Fatalf("older %+v %v", r, err)
	}
	var current string
	var count int
	conn.QueryRow(ctx, `SELECT id::text FROM siui_data_protocols WHERE code='A001E'`).Scan(&current)
	conn.QueryRow(ctx, `SELECT count(*) FROM siui_data_protocols`).Scan(&count)
	if id != current || count != 1 {
		t.Fatalf("current identity or removal failed: %s %s %d", id, current, count)
	}
}

type protocolTestTransport func(*http.Request) (*http.Response, error)

func (f protocolTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestProtocolScanIntegration(t *testing.T) {
	if err := protocolPDFTools(); err != nil {
		t.Skip(err)
	}
	m, _ := newTestModule(t, testPostgresSettings(t))
	ctx := context.Background()
	conn, err := m.acquireProtocolWork(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer m.releaseProtocolWork(conn)
	filename := protocolTestPDF(t, []string{"Protocol terapeutic corespunzator pozitiei nr. 1, cod (A001E): DCI EXAMPLE"})
	pdf, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	page := `<a href="/wp-content/uploads/2026/10/A-C_2026.pdf">OCTOMBRIE 2026 A-C</a>`
	downloads := 0
	conditional := 0
	client := &http.Client{Transport: protocolTestTransport(func(r *http.Request) (*http.Response, error) {
		status := 200
		body := []byte(page)
		h := http.Header{}
		if strings.HasSuffix(r.URL.Path, ".pdf") {
			downloads++
			body = pdf
			h.Set("ETag", `"edition-one"`)
			if r.Header.Get("If-None-Match") == `"edition-one"` {
				conditional++
				status = 304
				body = nil
			}
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body)), Header: h, Request: r}, nil
	})}
	progress := func([]protocolImportResult) {}
	for i := 0; i < 2; i++ {
		result, err := m.scanProtocolsWithClient(ctx, conn, t.TempDir(), progress, client)
		if err != nil {
			t.Fatal(err)
		}
		if len(result) != 1 {
			t.Fatalf("results %+v", result)
		}
		if i == 0 && result[0].Imported != 1 {
			t.Fatalf("first %+v", result)
		}
		if i == 1 && result[0].Status != "unchanged" {
			t.Fatalf("repeat %+v", result)
		}
	}
	if downloads != 2 || conditional != 1 {
		t.Fatalf("downloads=%d conditional=%d", downloads, conditional)
	}
	// A failed refresh leaves the existing document intact and retryable.
	client.Transport = protocolTestTransport(func(r *http.Request) (*http.Response, error) {
		status := 200
		body := page
		if strings.HasSuffix(r.URL.Path, ".pdf") {
			status = 503
			body = "unavailable"
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})
	result, err := m.scanProtocolsWithClient(ctx, conn, t.TempDir(), progress, client)
	if err == nil || len(result) != 1 || result[0].Status != "failed" {
		t.Fatalf("failed refresh %+v %v", result, err)
	}
	var count int
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM siui_data_protocols`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("existing data lost %d %v", count, err)
	}
}

func TestProtocolUploadJobIntegration(t *testing.T) {
	if err := protocolPDFTools(); err != nil {
		t.Skip(err)
	}
	m, s := newTestModule(t, testPostgresSettings(t))
	filename := protocolTestPDF(t, []string{"Protocol terapeutic corespunzator pozitiei nr. 1, cod (A001E): DCI EXAMPLE"})
	f, err := os.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	req, _ := http.NewRequest("POST", s.URL+prefix+"protocols/import?sourceDate=2026-10-01", f)
	req.Header.Set("Content-Type", "application/pdf")
	req.Header.Set("X-Protocol-Filename", "A-C_2026.pdf")
	resp, err := s.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 202 {
		t.Fatalf("upload %d %s", resp.StatusCode, b)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err = s.Client().Get(s.URL + prefix + "protocols/job")
		if err != nil {
			t.Fatal(err)
		}
		var status struct {
			Data struct {
				Status string `json:"status"`
				Error  string `json:"error"`
			}
		}
		json.NewDecoder(resp.Body).Decode(&status)
		resp.Body.Close()
		if status.Data.Status == "ready" {
			break
		}
		if status.Data.Status == "failed" || time.Now().After(deadline) {
			t.Fatalf("job %+v", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Nomenclature entity IDs also resolve to the imported code.
	db, err := m.database(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var entity int64
	err = db.QueryRow(context.Background(), `INSERT INTO siui_data_entities(kind,source,identity_key,code) VALUES('CopaymentListProtocolTherapeutic','test','test','A001E') RETURNING id`).Scan(&entity)
	if err != nil {
		t.Fatal(err)
	}
	resp, err = s.Client().Get(fmt.Sprintf("%s%sprotocols/download-url?id=%d", s.URL, prefix, entity))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("entity lookup HTTP %d", resp.StatusCode)
	}
	// A restart without its worker must not leave the UI permanently disabled.
	_, err = db.Exec(context.Background(), `UPDATE siui_data_protocol_job SET status='running'`)
	if err != nil {
		t.Fatal(err)
	}
	resp, err = s.Client().Get(s.URL + prefix + "protocols/job")
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Contains(b, []byte(`"status":"failed"`)) && !bytes.Contains(b, []byte(`"status": "failed"`)) {
		t.Fatalf("interrupted job not recovered: %s", b)
	}
}

func TestProtocolCNASHeadingPunctuation(t *testing.T) {
	text := "Protocol terapeutic corespunzător poziției nr. . 293 cod (L04AA25-SHUa): DCI\nECULIZUMABUM\n\nbody\fOSTEOPOROZA\n\nProtocol terapeutic corespunzător poziţiei nr. 21 cod (M003M)\n\nNota: body\f"
	p, err := parseProtocolPages(text, protocolHeadingAliases())
	if err != nil {
		t.Fatal(err)
	}
	if len(p) != 2 || p[0].Code != "L04AA25-SHUA" || p[1].Title != "OSTEOPOROZA" {
		t.Fatalf("punctuation split %+v", p)
	}
	malformed := strings.Replace(text, "cod (M003M)", "cod necunoscut", 1)
	if _, err = parseProtocolPages(malformed, protocolHeadingAliases()); err == nil {
		t.Fatal("silently absorbed malformed heading into prior protocol")
	}
}

func TestProtocolIndexIsNotScannedContent(t *testing.T) {
	_, err := parseProtocolPages("LISTA PROTOCOALELOR TERAPEUTICE\nCOD PROTOCOL DENUMIRE\nA001E example\f", protocolHeadingAliases())
	if !errors.Is(err, errProtocolIndex) {
		t.Fatalf("index not identified: %v", err)
	}
	_, err = parseProtocolPages("\f", protocolHeadingAliases())
	if err == nil || errors.Is(err, errProtocolIndex) {
		t.Fatalf("scanned PDF must fail, not silently skip: %v", err)
	}
}
