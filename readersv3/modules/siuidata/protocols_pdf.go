package siuidata

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var errProtocolIndex = errors.New("PDF contains a list of protocol codes, not the protocols themselves")

const protocolMaxPDF = int64(256 << 20)
const protocolMaxText = int64(128 << 20)

type protocolRange struct {
	First int `json:"first"`
	Last  int `json:"last"`
}
type extractedProtocol struct {
	Code   string          `json:"code"`
	Title  string          `json:"title"`
	Text   string          `json:"-"`
	Ranges []protocolRange `json:"pages"`
	File   string          `json:"-"`
}

var protocolHeading = regexp.MustCompile(`(?is)protocol\s+terapeutic\s+corespunz[ăa]tor\s+pozi[ţțt]iei\s+nr[.\s]*\d+\s*,?\s*cod\s*\(([A-Z0-9][A-Z0-9._/-]{1,39})\)[ \t]*:?[ \t]*`)
var protocolHeadingMarker = regexp.MustCompile(`(?is)protocol\s+terapeutic\s+corespunz[ăa]tor\s+pozi`)
var protocolDCI = regexp.MustCompile(`(?i)^DCI\s*:?\s+(.+)$`)

// These three headings in CNAS D-L_2026 lack their code entirely. The exact
// name/code pairs are in lista-protocoalelor-terapeutice-OCT-2026-TOATE.pdf.
// Additional exact names are loaded from the current nomenclature at import.
func protocolHeadingAliases() map[string]string {
	return map[string]string{"FOLLITROPINUM ALFA": "G003N", "TERIPARATIDUM": "H05AA02", "SOMATROPINUM": "H011Q"}
}

func parseProtocolPages(text string, aliases map[string]string) ([]extractedProtocol, error) {
	pages := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\f")
	if len(pages) > 0 && strings.TrimSpace(pages[len(pages)-1]) == "" {
		pages = pages[:len(pages)-1]
	}
	if len(pages) == 0 || len(pages) > 10000 {
		return nil, errors.New("invalid PDF page count")
	}
	type section struct {
		code, title string
		start       int
	}
	var sections []section
	for i, p := range pages {
		matches := protocolHeading.FindAllStringSubmatchIndex(p, -1)
		if len(matches) > 1 {
			return nil, fmt.Errorf("page %d contains multiple protocol starts; cannot split original pages safely", i+1)
		}
		if len(matches) == 1 {
			h := matches[0]
			if h[0] > 500 {
				return nil, fmt.Errorf("protocol starts inside page %d; manual separation required", i+1)
			}
			code := strings.ToUpper(p[h[2]:h[3]])
			title := strings.TrimSpace(strings.SplitN(p[h[1]:], "\n\n", 2)[0])
			title = strings.Join(strings.Fields(title), " ")
			if title == "" {
				title = strings.Join(strings.Fields(strings.Trim(p[:h[0]], " \n\r\t”„\"")), " ")
			}
			if title == "" {
				title = code
			}
			sections = append(sections, section{code, title, i})
			continue
		}
		if marker := protocolHeadingMarker.FindStringIndex(p); marker != nil && marker[0] < 500 {
			return nil, fmt.Errorf("unrecognized protocol heading on page %d; manual separation required", i+1)
		}
		first := strings.TrimSpace(strings.SplitN(strings.TrimSpace(p), "\n", 2)[0])
		if dci := protocolDCI.FindStringSubmatch(first); dci != nil {
			name := strings.ToUpper(strings.TrimSpace(dci[1]))
			if code := strings.ToUpper(aliases[name]); code != "" {
				if len(sections) == 0 || sections[len(sections)-1].code != code {
					sections = append(sections, section{code, first, i})
				}
			} else {
				// Some protocols have multiple presentations under the same code (e.g.
				// SEMAGLUTIDUM tablets). Retain these as sections of that same protocol.
				current := ""
				if len(sections) > 0 {
					current = strings.TrimSpace(strings.TrimPrefix(strings.ToUpper(sections[len(sections)-1].title), "DCI"))
				}
				if current == "" || !strings.HasPrefix(name, current) {
					return nil, fmt.Errorf("unmapped DCI heading on page %d: %s", i+1, first)
				}
			}
		}
	}
	if len(sections) == 0 {
		first := strings.ToUpper(strings.Join(strings.Fields(pages[0]), " "))
		if strings.Contains(first, "LISTA PROTOCOALELOR TERAPEUTICE") && strings.Contains(first, "COD PROTOCOL") && strings.Contains(first, "DENUMIRE") {
			return nil, errProtocolIndex
		}
		return nil, errors.New("no protocol headings found; a list or scanned PDF cannot be imported as protocol content")
	}
	for i := 0; i < sections[0].start; i++ {
		if strings.TrimSpace(pages[i]) != "" {
			return nil, errors.New("unassigned content before first protocol; manual separation required")
		}
	}
	var result []extractedProtocol
	indices := map[string]int{}
	for i, s := range sections {
		end := len(pages)
		if i+1 < len(sections) {
			end = sections[i+1].start
		}
		idx, ok := indices[s.code]
		if !ok {
			idx = len(result)
			indices[s.code] = idx
			result = append(result, extractedProtocol{Code: s.code, Title: s.title})
		} else if !strings.Contains(result[idx].Title, s.title) {
			result[idx].Title += " / " + s.title
		}
		result[idx].Ranges = append(result[idx].Ranges, protocolRange{s.start + 1, end})
		result[idx].Text += strings.Join(pages[s.start:end], "\f") + "\n"
	}
	return result, nil
}

func protocolPDFTools() error {
	for _, name := range []string{"pdftotext", "pdfseparate", "pdfunite"} {
		if _, err := exec.LookPath(name); err != nil {
			return fmt.Errorf("%s is required: install Poppler (poppler-utils on Linux, brew install poppler on macOS) and add it to the service PATH", name)
		}
	}
	return nil
}

type limitedProtocolWriter struct {
	w         io.Writer
	remaining int64
}

func (w *limitedProtocolWriter) Write(b []byte) (int, error) {
	if int64(len(b)) > w.remaining {
		return 0, errors.New("PDF command output exceeds limit")
	}
	n, e := w.w.Write(b)
	w.remaining -= int64(n)
	return n, e
}
func protocolCommand(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr strings.Builder
	cmd.Stderr = &limitedProtocolWriter{&stderr, 8192}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s failed: %w (%s)", name, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func extractProtocolPDF(ctx context.Context, filename, dir string, aliases map[string]string) ([]extractedProtocol, error) {
	if err := protocolPDFTools(); err != nil {
		return nil, err
	}
	f, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	var magic [5]byte
	_, err = io.ReadFull(f, magic[:])
	f.Close()
	if err != nil || string(magic[:]) != "%PDF-" {
		return nil, errors.New("file is not a PDF")
	}
	var text strings.Builder
	cmd := exec.CommandContext(ctx, "pdftotext", "-layout", "-enc", "UTF-8", filename, "-")
	cmd.Stdout = &limitedProtocolWriter{&text, protocolMaxText}
	if err = cmd.Run(); err != nil {
		return nil, fmt.Errorf("cannot extract PDF text: %w", err)
	}
	protocols, err := parseProtocolPages(text.String(), aliases)
	if err != nil {
		return nil, err
	}
	var total int64
	for i := range protocols {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p := &protocols[i]
		partDir, err := os.MkdirTemp(dir, "pages-")
		if err != nil {
			return nil, err
		}
		var inputs []string
		for _, r := range p.Ranges {
			pattern := filepath.Join(partDir, "page-%d.pdf")
			if err = protocolCommand(ctx, "pdfseparate", "-f", strconv.Itoa(r.First), "-l", strconv.Itoa(r.Last), filename, pattern); err != nil {
				os.RemoveAll(partDir)
				return nil, err
			}
			for n := r.First; n <= r.Last; n++ {
				inputs = append(inputs, fmt.Sprintf(pattern, n))
			}
		}
		// Filenames are generated, never derived from PDF titles or protocol codes.
		p.File = filepath.Join(dir, fmt.Sprintf("protocol-%04d.pdf", i))
		if len(inputs) == 1 {
			err = os.Rename(inputs[0], p.File)
		} else {
			err = protocolCommand(ctx, "pdfunite", append(inputs, p.File)...)
		}
		os.RemoveAll(partDir)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(p.File)
		if err != nil {
			return nil, err
		}
		total += info.Size()
		if info.Size() > protocolMaxPDF || total > 2<<30 {
			return nil, errors.New("extracted PDFs exceed size limit")
		}
	}
	return protocols, nil
}
