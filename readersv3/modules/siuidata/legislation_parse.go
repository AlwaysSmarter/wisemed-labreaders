package siuidata

// HG 720 is a legal source, independent of the CNAS catalogue. Names, ATCs,
// markers, repealed positions and missing values retain their source spelling.
// This parser deliberately does not infer a CNAS DCI or NHP code from a name.
import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type lawSource struct {
	Law              string `json:"law"`
	ConsolidatedDate string `json:"consolidatedDate"`
	LastAmendment    string `json:"lastAmendment"`
	Filename         string `json:"filename"`
	SHA256           string `json:"sha256"`
	Verification     string `json:"verification"`
}
type lawRule struct {
	Text     string   `json:"text"`
	Page     int      `json:"page"`
	Scope    string   `json:"scope"`
	Marker   string   `json:"marker,omitempty"`
	External []string `json:"externalDependencies,omitempty"`
}
type lawGroup struct {
	Code       string    `json:"code"`
	Name       string    `json:"name"`
	Kind       string    `json:"kind"`
	Parent     string    `json:"parent,omitempty"`
	Section    string    `json:"section"`
	Page       int       `json:"page"`
	Conditions []lawRule `json:"conditions"`
}
type lawCompensation struct {
	Percent *int      `json:"percent"`
	Basis   string    `json:"basis"`
	Rules   []lawRule `json:"rules"`
}
type lawMedicine struct {
	ID           string          `json:"id"`
	Position     string          `json:"position"`
	DCI          string          `json:"dci"`
	DCICode      *string         `json:"dciCode"`
	ATC          *string         `json:"atc"`
	ATCStatus    string          `json:"atcStatus"`
	Raw          string          `json:"raw"`
	Markers      []string        `json:"markers"`
	Status       string          `json:"status"`
	Sublist      string          `json:"sublist"`
	Section      string          `json:"section"`
	Disease      string          `json:"diseaseCode,omitempty"`
	DiseasePath  []string        `json:"diseasePath,omitempty"`
	Program      string          `json:"programCode,omitempty"`
	ProgramPath  []string        `json:"programPath,omitempty"`
	Context      string          `json:"context,omitempty"`
	Page         int             `json:"page"`
	Compensation lawCompensation `json:"compensation"`
	Conditions   []lawRule       `json:"conditions"`
}
type lawDocument struct {
	Source           lawSource     `json:"source"`
	Groups           []lawGroup    `json:"groups"`
	Medicines        []lawMedicine `json:"medicines"`
	General          []lawRule     `json:"generalRules"`
	Pages            []string      `json:"pages"`
	Warnings         []string      `json:"warnings"`
	ExcludedRepealed int           `json:"excludedRepealedPositions"`
}
type lawLine struct {
	text string
	page int
}

var lawSublistRE = regexp.MustCompile(`^SUBLISTA ([ABCDE])$`)
var lawSectionRE = regexp.MustCompile(`^(?:SECŢIUNEA |Secţiunea )([CE][123])(?: «.*|)$`)
var lawGroupRE = regexp.MustCompile(`^(G[0-9]+[a-z]?|P[0-9]+(?:\.[0-9]+)*)(?:[:.]?\s+|:\s*)(\S.*)$`)
var lawPositionRE = regexp.MustCompile(`^([0-9]+)\.?\s+(.+)$`)
var lawATCRE = regexp.MustCompile(`\s+([A-Z][0-9]{2}[A-Z0-9]*)$`)
var lawDateRE = regexp.MustCompile(`^\d{2}/\d{2}/\d{4} - `)
var lawMarkerRE = regexp.MustCompile(`\*\*\s*1|\*\*|\*|Ω|β|#|\([1-5]\)`)
var lawBareGroupRE = regexp.MustCompile(`^G[0-9]+[a-z]?(?:-G[0-9]+)?$`)
var lawSubprogramRE = regexp.MustCompile(`^([ABC])\. (Subprogramul .+)$`)

func lawClean(s string) string { return strings.Join(strings.Fields(s), " ") }

func parseLaw(text string) (*lawDocument, error) {
	d := &lawDocument{Source: lawSource{Law: "HG 720/2008", Verification: "uploaded_consolidation; not independently certified as latest"}, Groups: []lawGroup{}, Medicines: []lawMedicine{}, General: []lawRule{}, Warnings: []string{}}
	d.Pages = strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\f")
	if strings.TrimSpace(d.Pages[len(d.Pages)-1]) == "" {
		d.Pages = d.Pages[:len(d.Pages)-1]
	}
	if len(d.Pages) < 2 || !strings.Contains(d.Pages[0], "720/2008") {
		return nil, fmt.Errorf("expected complete consolidated HG 720/2008 PDF")
	}
	date := regexp.MustCompile(`Consolidarea din data de (\d{1,2}) ([^ ]+) (\d{4})`).FindStringSubmatch(text)
	months := map[string]string{"ianuarie": "01", "februarie": "02", "martie": "03", "aprilie": "04", "mai": "05", "iunie": "06", "iulie": "07", "august": "08", "septembrie": "09", "octombrie": "10", "noiembrie": "11", "decembrie": "12"}
	if len(date) != 4 || months[date[2]] == "" {
		return nil, fmt.Errorf("consolidation date missing or unsupported")
	}
	day, _ := strconv.Atoi(date[1])
	d.Source.ConsolidatedDate = fmt.Sprintf("%s-%s-%02d", date[3], months[date[2]], day)
	if _, err := time.Parse("2006-01-02", d.Source.ConsolidatedDate); err != nil {
		return nil, fmt.Errorf("invalid consolidation date")
	}
	if m := regexp.MustCompile(`Ultimul amendament în ([^.]+)\.`).FindStringSubmatch(text); m != nil {
		d.Source.LastAmendment = m[1]
	}
	for i, p := range d.Pages {
		footer := regexp.MustCompile(fmt.Sprintf(`(?m)\b%d/%d\s*$`, i+1, len(d.Pages)))
		if !footer.MatchString(p) {
			return nil, fmt.Errorf("missing or inconsistent page footer %d/%d; complete Lege5 consolidation required", i+1, len(d.Pages))
		}
	}
	var lines []lawLine
	for p, t := range d.Pages {
		for _, s := range strings.Split(t, "\n") {
			s = strings.TrimSpace(s)
			if strings.HasPrefix(s, "Tipărit de ") || strings.HasPrefix(s, "Document Lege5 -") {
				continue
			}
			lines = append(lines, lawLine{s, p + 1})
		}
	}
	groups := map[string]int{}
	addGroup := func(code, name, kind, parent, section string, page int) {
		if _, ok := groups[code]; ok {
			return
		}
		groups[code] = len(d.Groups)
		d.Groups = append(d.Groups, lawGroup{code, name, kind, parent, section, page, []lawRule{}})
	}
	section, sublist, group, context := "", "", "", ""
	notes := map[string][]lawRule{}
	headers := map[string][]lawRule{}
	inNotes := false
	rowIndex := -1
	continuation := false
	// Paragraphs are kept verbatim (whitespace folded only), including exceptions
	// and external dependencies. They are evidence, not an executable eligibility rule.
	addRule := func(dst *[]lawRule, s string, page int, scope string, join bool) {
		if join && len(*dst) > 0 {
			(*dst)[len(*dst)-1].Text += " " + lawClean(s)
		} else {
			*dst = append(*dst, lawRule{Text: lawClean(s), Page: page, Scope: scope})
		}
	}
	ruleContinuation := false
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		s := l.text
		if s == "" {
			continuation = false
			ruleContinuation = false
			continue
		}
		if m := lawSublistRE.FindStringSubmatch(s); m != nil {
			sublist = m[1]
			section = sublist
			group = ""
			context = ""
			inNotes = false
			rowIndex = -1
			ruleContinuation = false
			addGroup(sublist, "Sublista "+sublist, "sublist", "", section, l.page)
			continue
		}
		if m := lawSectionRE.FindStringSubmatch(s); m != nil {
			section = m[1]
			group = ""
			context = ""
			inNotes = false
			rowIndex = -1
			ruleContinuation = false
			addGroup(section, s, "section", sublist, section, l.page)
			continue
		}
		if lawDateRE.MatchString(s) {
			continuation = false
			ruleContinuation = false
			continue
		}
		if section == "" {
			if strings.HasPrefix(s, "Art. ") || regexp.MustCompile(`^\([0-9]+\)|^[a-d]\)`).MatchString(s) {
				ruleContinuation = false
			}
			addRule(&d.General, s, l.page, "general", ruleContinuation)
			ruleContinuation = true
			continue
		}
		if lawDateRE.MatchString(s) {
			continuation = false
			ruleContinuation = false
			continue
		}
		if s == "NOTĂ:" {
			inNotes = true
			rowIndex = -1
			ruleContinuation = false
			continue
		}
		if lawBareGroupRE.MatchString(s) || strings.Contains(s, "COD ATC") || strings.Contains(s, "Cod ATC") || s == "crt." || s == "Nr." {
			continuation = false
			ruleContinuation = false
			continue
		}
		if m := lawGroupRE.FindStringSubmatch(s); m != nil && !inNotes {
			group = m[1]
			name := m[2]
			kind := "disease"
			parent := section
			if strings.HasPrefix(group, "P") {
				kind = "program"
				if j := strings.LastIndex(group, "."); j > 0 {
					parent = group[:j]
				}
			} else if len(group) > 3 && strings.HasPrefix(group, "G31") {
				parent = "G31"
			}
			for i+1 < len(lines) && lines[i+1].text != "" && !lawPositionRE.MatchString(lines[i+1].text) && !lawGroupRE.MatchString(lines[i+1].text) && !lawDateRE.MatchString(lines[i+1].text) {
				i++
				name += " " + lines[i].text
			}
			addGroup(group, lawClean(name), kind, parent, section, l.page)
			context = ""
			rowIndex = -1
			ruleContinuation = false
			continue
		}
		if m := lawSubprogramRE.FindStringSubmatch(s); m != nil && section == "C2" && !inNotes {
			if !strings.HasPrefix(group, "P1") {
				return nil, fmt.Errorf("unsupported lettered subprogram at page %d", l.page)
			}
			group = "P1." + m[1]
			addGroup(group, m[2], "program", "P1", section, l.page)
			context = ""
			rowIndex = -1
			continue
		}
		if s == "Abrogat(ă)" {
			d.Warnings = append(d.Warnings, group+": repealed prescribing paragraph on source page "+strconv.Itoa(l.page))
			continuation = false
			ruleContinuation = false
			continue
		}
		if !inNotes && group != "" && rowIndex < 0 && !lawPositionRE.MatchString(s) && unicode.IsLower([]rune(s)[0]) && l.page > d.Groups[groups[group]].Page {
			d.Groups[groups[group]].Name += " " + s
			continue
		}
		if strings.HasPrefix(s, "Medicaţie ") {
			context = s
			continuation = false
			rowIndex = -1
			continue
		}
		if m := lawPositionRE.FindStringSubmatch(s); m != nil && !inNotes {
			r := lawMedicine{Position: m[1], Raw: m[2], Sublist: sublist, Section: section, Page: l.page, Status: "active", Markers: []string{}, Conditions: []lawRule{}, Context: context}
			if section == "C1" {
				r.Disease = group
				if group == "" {
					return nil, fmt.Errorf("unassigned C1 row on page %d", l.page)
				}
			}
			if section == "C2" {
				r.Program = group
				if group == "" {
					return nil, fmt.Errorf("unassigned C2 row on page %d", l.page)
				}
			}
			r.ID = section + "/" + group + "/" + r.Position
			d.Medicines = append(d.Medicines, r)
			rowIndex = len(d.Medicines) - 1
			continuation = true
			ruleContinuation = false
			continue
		}
		// Table cells spanning multiple adjacent lines are part of the same row.
		if continuation && rowIndex >= 0 && !strings.HasPrefix(s, "Tratamentul ") && !strings.HasPrefix(s, "*)") {
			d.Medicines[rowIndex].Raw += " " + s
			continue
		}
		continuation = false
		if strings.HasPrefix(s, "Tratamentul ") || strings.HasPrefix(s, "Medicamentul ") || strings.HasPrefix(s, "Medicamentele ") || strings.HasPrefix(s, "Pentru ") || strings.HasPrefix(s, "Administrarea ") {
			ruleContinuation = false
		}
		if inNotes {
			a := notes[section]
			addRule(&a, s, l.page, section, ruleContinuation)
			notes[section] = a
		} else if group != "" {
			g := &d.Groups[groups[group]]
			addRule(&g.Conditions, s, l.page, group, ruleContinuation)
		} else {
			a := headers[section]
			addRule(&a, s, l.page, section, ruleContinuation)
			headers[section] = a
		}
		ruleContinuation = true
	}
	for _, code := range []string{"A", "B", "C1", "C2", "C3", "D", "E1", "E2"} {
		if _, ok := groups[code]; !ok || len(notes[code]) == 0 {
			return nil, fmt.Errorf("missing section or closing notes: %s", code)
		}
	}
	// A row with an unrecognized position/header must not become a prescribing
	// rule. Reject unassigned ATC-shaped tokens instead of silently losing rows.
	atcToken := regexp.MustCompile(`\b[A-Z][0-9]{2}[A-Z0-9]{2,}\b`)
	checkRules := func(rules []lawRule) error {
		for _, r := range rules {
			if atcToken.MatchString(r.Text) {
				return fmt.Errorf("unassigned table-like content on page %d: %s", r.Page, r.Text)
			}
		}
		return nil
	}
	for _, rules := range headers {
		if err := checkRules(rules); err != nil {
			return nil, err
		}
	}
	for _, rules := range notes {
		if err := checkRules(rules); err != nil {
			return nil, err
		}
	}
	for _, g := range d.Groups {
		if err := checkRules(g.Conditions); err != nil {
			return nil, err
		}
		if atcToken.MatchString(g.Name) {
			return nil, fmt.Errorf("table content inside group heading %s", g.Code)
		}
	}
	// G1/G2 share the prescribing paragraph under their combined heading.
	if i, ok := groups["G1"]; ok {
		if j, ok := groups["G2"]; ok {
			for _, r := range d.Groups[j].Conditions {
				r.Scope = "G1-G2"
				d.Groups[i].Conditions = append(d.Groups[i].Conditions, r)
			}
		}
	}
	annotate := func(rules []lawRule) {
		for i := range rules {
			r := &rules[i]
			if m := regexp.MustCompile(`notat(?:e)? cu (\*\*1|\*\*|\*|Ω|β|#|\([1-5]\))`).FindStringSubmatch(r.Text); m != nil {
				r.Marker = m[1]
			}
			if strings.Contains(r.Text, "protocoalelor terapeutice") {
				r.External = append(r.External, "therapeutic_protocol")
			}
			if strings.Contains(r.Text, "contractul-cadru") || strings.Contains(r.Text, "Contractului-cadru") {
				r.External = append(r.External, "framework_contract")
			}
			if strings.Contains(r.Text, "ordin al ministrului") {
				r.External = append(r.External, "ministerial_order")
			}
			if strings.Contains(r.Text, "cost-") {
				r.External = append(r.External, "cost_volume_contract")
			}
		}
	}
	annotate(d.General)
	for key := range notes {
		annotate(notes[key])
	}
	for i := range d.Groups {
		annotate(d.Groups[i].Conditions)
	}
	for i := range d.Groups {
		g := &d.Groups[i]
		if g.Kind == "section" || g.Kind == "sublist" {
			g.Conditions = append(g.Conditions, headers[g.Code]...)
			g.Conditions = append(g.Conditions, notes[g.Code]...)
		}
	}
	unique := []lawMedicine{}
	seenRows := map[string]string{}
	for _, r := range d.Medicines {
		if raw, ok := seenRows[r.ID]; ok {
			if lawClean(raw) != lawClean(r.Raw) {
				return nil, fmt.Errorf("conflicting duplicate legal position %s", r.ID)
			}
			d.Warnings = append(d.Warnings, r.ID+": identical repeated source row retained once; see original page")
			continue
		}
		seenRows[r.ID] = r.Raw
		unique = append(unique, r)
	}
	d.Medicines = unique
	seen := map[string]bool{}
	for i := range d.Medicines {
		r := &d.Medicines[i]
		if seen[r.ID] {
			return nil, fmt.Errorf("duplicate legal position %s", r.ID)
		}
		seen[r.ID] = true
		raw := r.Raw
		if strings.Contains(raw, "abrogat") {
			r.Status = "repealed"
			r.ATCStatus = "repealed"
			r.DCI = ""
		} else {
			if m := lawATCRE.FindStringSubmatchIndex(raw); m != nil {
				v := raw[m[2]:m[3]]
				r.ATC = &v
				r.ATCStatus = "as_written"
				raw = strings.TrimSpace(raw[:m[0]])
			} else {
				// ATC can precede a wrapped DCI continuation. Find the column token anywhere.
				re := regexp.MustCompile(`\s+([A-Z][0-9]{2}[A-Z0-9]*)\s+`)
				if m := re.FindStringSubmatchIndex(raw); m != nil {
					v := raw[m[2]:m[3]]
					r.ATC = &v
					r.ATCStatus = "as_written"
					raw = lawClean(raw[:m[0]] + " " + raw[m[1]:])
				} else {
					r.ATCStatus = "not_specified_in_source"
					d.Warnings = append(d.Warnings, r.ID+": ATC not specified")
				}
			}
			for _, v := range lawMarkerRE.FindAllString(raw, -1) {
				r.Markers = append(r.Markers, strings.ReplaceAll(v, " ", ""))
			}
			r.DCI = lawClean(lawMarkerRE.ReplaceAllString(raw, ""))
		}
		if r.Section == "C2" {
			r.Compensation.Basis = "settlement_price_article_2_3_4"
		} else {
			heading := ""
			for _, h := range headers[r.Section] {
				heading += " " + h.Text
			}
			match := regexp.MustCompile(`compensare ([0-9]+)%`).FindStringSubmatch(heading)
			if match == nil || !strings.Contains(heading, "preţul de referinţă") {
				return nil, fmt.Errorf("missing explicit compensation rate in %s", r.Section)
			}
			rate, _ := strconv.Atoi(match[1])
			if rate < 0 || rate > 100 {
				return nil, fmt.Errorf("invalid rate in %s", r.Section)
			}
			clause := map[string]string{"A": "a)", "B": "b)", "E1": "b)", "C1": "c)", "C3": "c)", "E2": "c)", "D": "d)"}[r.Section]
			corroborated := false
			for _, rule := range d.General {
				if strings.HasPrefix(rule.Text, clause) && strings.Contains(rule.Text, fmt.Sprintf("%d%% din preţul de referinţă", rate)) {
					corroborated = true
				}
			}
			if !corroborated {
				return nil, fmt.Errorf("section %s compensation does not agree with article 2; review changed legislation", r.Section)
			}
			r.Compensation.Percent = &rate
			r.Compensation.Basis = "reference_price"
		}

		// Art. 2 contains both the base rates and the conditional pensioner exception.
		for _, rule := range d.General {
			text := rule.Text
			applies := strings.HasPrefix(text, "Art. 2.") ||
				(r.Section == "A" && strings.HasPrefix(text, "a)")) ||
				((r.Section == "B" || r.Section == "E1") && strings.HasPrefix(text, "b)")) ||
				((r.Section == "C1" || r.Section == "C3" || r.Section == "E2") && strings.HasPrefix(text, "c)")) ||
				(r.Section == "D" && strings.HasPrefix(text, "d)")) ||
				(r.Section == "B" && strings.HasPrefix(text, "(2) Pentru pensionarii")) ||
				(r.Section == "C2" && (strings.HasPrefix(text, "(3) Medicamentele") || strings.HasPrefix(text, "(4) Medicamentele")))
			if applies {
				r.Compensation.Rules = append(r.Compensation.Rules, rule)
			}
		}
		for _, rule := range d.General {
			if strings.HasPrefix(rule.Text, "Art. 3.") || strings.HasPrefix(rule.Text, "Art. 4.") || strings.HasPrefix(rule.Text, "Art. 5.") || strings.HasPrefix(rule.Text, "(2) Prescrierea") || strings.HasPrefix(rule.Text, "(3) În sistemul") {
				r.Conditions = append(r.Conditions, rule)
			}
		}
		if r.Section == "A" || r.Section == "B" || r.Section == "C1" || r.Section == "D" {
			for _, rule := range notes["C3"] {
				if strings.Contains(rule.Text, "indiferent de indicaţia") {
					r.Compensation.Rules = append(r.Compensation.Rules, rule)
					r.Compensation.Rules = append(r.Compensation.Rules, headers["C3"]...)
				}
			}
		}
		r.Conditions = append(r.Conditions, headers[r.Section]...)
		for _, rule := range notes[r.Section] {
			if rule.Marker == "" || lawHas(r.Markers, rule.Marker) {
				r.Conditions = append(r.Conditions, rule)
			}
		}
		code := r.Disease
		if code == "" {
			code = r.Program
		}
		for code != "" && code != r.Section {
			j, ok := groups[code]
			if !ok {
				return nil, fmt.Errorf("unknown parent %s", code)
			}
			g := d.Groups[j]
			r.Conditions = append(r.Conditions, g.Conditions...)
			if r.Program != "" {
				r.ProgramPath = append(r.ProgramPath, code)
			} else {
				r.DiseasePath = append(r.DiseasePath, code)
			}
			code = g.Parent
		}
	}
	if len(d.Medicines) == 0 {
		return nil, fmt.Errorf("no medicine positions")
	}
	active := make([]lawMedicine, 0, len(d.Medicines))
	for _, r := range d.Medicines {
		if r.Status == "repealed" {
			d.ExcludedRepealed++
			continue
		}
		active = append(active, r)
	}
	d.Medicines = active
	return d, nil
}
