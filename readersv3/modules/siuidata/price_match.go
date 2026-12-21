package siuidata

// Price matching is a read-only catalogue workflow. AI selects identities only;
// reimbursement values always come from the captured CLIN snapshot.
import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

type priceService struct {
	Code        string            `json:"code"`
	Name        string            `json:"name"`
	IsExam      bool              `json:"isExam"`
	Group       map[string]string `json:"group"`
	Specialties []map[string]any  `json:"specialties"`
	Packages    []struct {
		Attributes map[string]string `json:"attributes"`
	} `json:"packages"`
}
type priceSpecialty struct {
	Code string `json:"code"`
	Name string `json:"name"`
}
type priceContext struct {
	Ignore          bool   `json:"ignore"`
	WiseSpecialty   string `json:"wiseSpecialty"`
	Key             string `json:"key"`
	Path            string `json:"path"`
	Unit            string `json:"unit"`
	Payer           string `json:"payer"`
	Package         string `json:"package"`
	Specialty       string `json:"specialty"`
	PointsField     string `json:"pointsField"`
	IncludeConsults bool   `json:"includeConsults"`
}
type priceRow struct {
	OriginalCode       string  `json:"originalCode"`
	ProposedCode       string  `json:"proposedCode"`
	Method             string  `json:"method"`
	Row                int     `json:"row"`
	Name               string  `json:"name"`
	Context            string  `json:"context"`
	CatalogOnly        bool    `json:"catalogOnly"`
	EffectiveSpecialty string  `json:"effectiveSpecialty"`
	Code               string  `json:"code"`
	Confidence         float64 `json:"confidence"`
	Reason             string  `json:"reason"`
	Status             string  `json:"status"`
	PointsField        string  `json:"pointsField"`
}
type priceMatchJob struct {
	Filename        string `json:"filename"`
	persistent      bool
	savedVersion    int64
	WiseSpecialties []string `json:"wiseSpecialties"`
	mu              sync.Mutex
	ID              string           `json:"id"`
	State           string           `json:"state"`
	Error           string           `json:"error"`
	Processed       int              `json:"processed"`
	Threshold       float64          `json:"threshold"`
	Rows            []priceRow       `json:"rows"`
	Contexts        []priceContext   `json:"contexts"`
	Specialties     []priceSpecialty `json:"specialties"`
	Services        []priceService   `json:"services"`
	Snapshot        string           `json:"snapshot"`
	AsOf            string           `json:"asOf"`
	SourceDate      string           `json:"sourceDate"`
	Revision        int              `json:"revision"`
	Model           string           `json:"model"`
	Tokens          int64            `json:"tokens"`
	owner           string
	created         time.Time
	original        []byte
	sheet           string
	headers         map[string]int
	cancel          context.CancelFunc
}
type priceMatchStore struct {
	sync.Mutex
	jobs map[string]*priceMatchJob
}

func (m *Module) priceCatalogue(ctx context.Context, j *priceMatchJob) error {
	db, e := m.database(ctx)
	if e != nil {
		return fmt.Errorf("catalogul nu este disponibil")
	}
	tx, e := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	e = tx.QueryRow(ctx, `SELECT i.id::text,i.as_of::text,COALESCE(i.source_date::text,'') FROM siui_data_active a JOIN siui_data_imports i ON i.id=a.import_id WHERE a.catalogue_type='CLIN'`).Scan(&j.Snapshot, &j.AsOf, &j.SourceDate)
	if e != nil {
		return fmt.Errorf("importați mai întâi nomenclatorul CLIN")
	}
	// Use the installed CLIN edition regardless of age: CNAS does not publish daily.
	// SourceDate/AsOf identify the data used and are shown in the UI and exports.
	rows, e := tx.Query(ctx, `SELECT document FROM siui_data_services WHERE import_id=$1 ORDER BY code`, j.Snapshot)
	if e != nil {
		return e
	}
	for rows.Next() {
		var raw []byte
		var s priceService
		if e = rows.Scan(&raw); e != nil {
			break
		}
		if e = json.Unmarshal(raw, &s); e != nil {
			break
		}
		j.Services = append(j.Services, s)
	}
	rows.Close()
	if e != nil {
		return e
	}
	if e = rows.Err(); e != nil {
		return e
	}
	if len(j.Services) == 0 {
		return fmt.Errorf("catalogul CLIN nu conține servicii")
	}
	rows, e = tx.Query(ctx, `SELECT code,attributes->>'name' FROM siui_data_records WHERE import_id=$1 AND kind='Speciality' ORDER BY code`, j.Snapshot)
	if e != nil {
		return e
	}
	for rows.Next() {
		var s priceSpecialty
		if e = rows.Scan(&s.Code, &s.Name); e != nil {
			break
		}
		j.Specialties = append(j.Specialties, s)
	}
	rows.Close()
	if e != nil {
		return e
	}
	if e = rows.Err(); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// Aliases are terminology hints, not permission rules. Permissions below always
// use the actual ClinSrvGrpSpecialty relationship from the CLIN catalogue.
func priceNorm(s string) string {
	s = normalizeText(s)
	r := strings.NewReplacer("-", " ", ".", " ", "_", " ", "/", " ", "(", " ", ")", " ", ">", " ")
	return strings.Join(strings.Fields(r.Replace(s)), " ")
}
func priceInferSpecialty(text string, specs []priceSpecialty) string {
	n := " " + priceNorm(text) + " "
	aliases := map[string]string{"neurologica": "NEUROLOGIE", "cardiologica": "CARDIOLOGIE", "ginecologie": "OBSTETRICA-GINECOL.", "ginecologica": "OBSTETRICA-GINECOL.", "dermatologie": "DERMATOVENEROLOGIE", "orl": "ORL", "oftalmologica": "OFTALMOLOGIE"}
	best, length, ambiguous := "", 0, false
	for _, s := range specs {
		names := []string{s.Code, s.Name}
		for alias, code := range aliases {
			if code == s.Code {
				names = append(names, alias)
			}
		}
		for _, name := range names {
			v := priceNorm(name)
			if v != "" && strings.Contains(n, " "+v+" ") {
				if len(v) > length {
					best, length, ambiguous = s.Code, len(v), false
				} else if len(v) == length && best != s.Code {
					ambiguous = true
				}
			}
		}
	}
	if ambiguous {
		return ""
	}
	return best
}
func priceAttributes(s priceService, pack string) (map[string]string, bool) {
	var found map[string]string
	for _, p := range s.Packages {
		if p.Attributes["medSrvPack"] == pack {
			if found != nil {
				return nil, false
			}
			found = p.Attributes
		}
	}
	return found, found != nil
}
func priceAllowed(s priceService, c priceContext) bool {
	if c.Specialty == "" {
		return false
	}
	if _, ok := priceAttributes(s, c.Package); !ok {
		return false
	}
	if len(s.Group) == 0 || s.Group["code"] == "" {
		return s.IsExam && c.IncludeConsults
	}
	for _, sp := range s.Specialties {
		if sp["code"] == c.Specialty {
			return true
		}
	}
	return false
}
func priceCandidates(j *priceMatchJob, c priceContext) []priceService {
	out := []priceService{}
	for _, s := range j.Services {
		if priceAllowed(s, c) {
			out = append(out, s)
		}
	}
	return out
}
func priceContextByKey(j *priceMatchJob, key string) (priceContext, bool) {
	for _, c := range j.Contexts {
		if c.Key == key {
			return c, true
		}
	}
	return priceContext{}, false
}
func priceServiceByCode(j *priceMatchJob, code string) (priceService, bool) {
	for _, s := range j.Services {
		if s.Code == code {
			return s, true
		}
	}
	return priceService{}, false
}
func priceEffectiveContext(j *priceMatchJob, r priceRow) priceContext {
	c, _ := priceContextByKey(j, r.Context)
	// A specialty explicitly present in the service name takes precedence over
	// the parent folder. This also applies to generic consultation groups.
	if code := priceInferSpecialty(r.Name, j.Specialties); code != "" {
		if c.Specialty != code {
			c.WiseSpecialty = priceImportSpecialty(j, code)
		}
		c.Specialty = code
	}
	if r.PointsField != "" {
		c.PointsField = r.PointsField
	}
	return c
}
func validPointsField(s string) bool { return s == "points" || s == "pointsSrg" || s == "pointsCtrl" }
func priceAccepted(j *priceMatchJob, r priceRow) bool {
	return r.Code != "" && (r.Status == "manual" || r.Status == "matched" && r.Confidence >= j.Threshold)
}
func priceValues(s priceService, c priceContext) (string, string, error) {
	a, ok := priceAttributes(s, c.Package)
	if !ok {
		return "", "", fmt.Errorf("pachet CNAS lipsă sau ambiguu")
	}
	points, lei := a[c.PointsField], a["valueLei"]
	if points == "" && lei == "" {
		return "", "", fmt.Errorf("punctaj/tarif lipsă pentru varianta selectată")
	}
	for _, v := range []string{points, lei} {
		if v != "" && !priceDecimal.MatchString(v) {
			return "", "", fmt.Errorf("valoare CNAS invalidă")
		}
	}
	if c.PointsField != "points" && points == "" {
		return "", "", fmt.Errorf("varianta de punctaj selectată nu există")
	}
	return points, lei, nil
}

func (m *Module) runPriceMatch(ctx context.Context, j *priceMatchJob, cfg settings) {
	defer m.finishWork()
	defer func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		j.cancel = nil
		if j.State == "running" {
			if ctx.Err() != nil {
				j.State = "cancelled"
				j.Error = "Procesare oprită. Exporturile sunt indisponibile până la o procesare completă."
			} else {
				j.State = "complete"
			}
		}
		j.Revision++
		if e := m.savePriceJob(j); e != nil {
			j.State = "failed"
			j.Error = "Salvarea procesului a eșuat. Redeschideți procesul salvat înainte de reluare."
		}
	}()

	// Deduplicate before dispatch so repeated physician/unit prices do not make
	// repeated paid requests. Workers share only immutable catalogue data.
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	j.mu.Lock()
	grouped := map[string][]int{}
	order := []string{}
	for i, r := range j.Rows {
		if r.Status != "pending" {
			continue
		}
		c := priceEffectiveContext(j, r)
		if c.Ignore {
			j.Rows[i].Status = "ignored"
			j.Rows[i].Reason = "Grup ignorat — se păstrează rândul original."
			j.Rows[i].Method = "Ignorat"
			j.Processed++
			continue
		}
		key := priceNorm(r.Name) + "|" + c.Specialty + "|" + c.Package + fmt.Sprint(c.IncludeConsults)
		if _, ok := grouped[key]; !ok {
			order = append(order, key)
		}
		grouped[key] = append(grouped[key], i)
	}
	j.mu.Unlock()
	tasks := make(chan []int, len(order))
	for _, key := range order {
		tasks <- grouped[key]
	}
	close(tasks)
	var workers sync.WaitGroup
	for n := 0; n < max(1, min(8, cfg.AIWorkers)); n++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for indexes := range tasks {
				if workCtx.Err() != nil {
					return
				}
				if e := m.matchPriceRows(workCtx, j, cfg, indexes); e != nil {
					j.mu.Lock()
					if workCtx.Err() == nil {
						j.State = "failed"
						j.Error = e.Error()
					}
					j.mu.Unlock()
					cancel()
					return
				}
			}
		}()
	}
	workers.Wait()

}

func (m *Module) matchPriceRows(ctx context.Context, j *priceMatchJob, cfg settings, indexes []int) error {
	j.mu.Lock()
	row := j.Rows[indexes[0]]
	c := priceEffectiveContext(j, row)
	candidates := priceCandidates(j, c)
	j.mu.Unlock()
	proposal := priceProposal{Reason: "Nicio specialitate sau niciun candidat CNAS eligibil."}
	method := "Nicio evaluare"
	if len(candidates) > 0 {
		exact := []priceService{}
		for _, s := range candidates {
			if priceNorm(s.Name) == priceNorm(row.Name) {
				exact = append(exact, s)
			}
		}
		if len(exact) == 1 {
			method = "Exact"
			proposal = priceProposal{Code: exact[0].Code, Confidence: 100, Reason: "Denumire identică în catalogul CLIN și specialitate verificată."}
		} else {
			method = "AI"
			var tokens int64
			var e error
			var reused bool
			proposal, tokens, reused, e = m.cachedPriceProposal(ctx, j, cfg, row.Name, c, candidates)
			if reused {
				method = "AI · rezultat salvat"
			}
			j.mu.Lock()
			j.Tokens += tokens
			j.mu.Unlock()
			if e != nil {
				return e
			}
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, i := range indexes {
		r := &j.Rows[i]
		c := priceEffectiveContext(j, *r)
		r.EffectiveSpecialty = c.Specialty
		r.Code, r.ProposedCode, r.Confidence, r.Reason, r.Method = proposal.Code, proposal.Code, proposal.Confidence, proposal.Reason, method
		r.Status = "unmatched"
		if r.Code != "" {
			r.Status = "review"
			s, ok := priceServiceByCode(j, r.Code)
			if !ok || !priceAllowed(s, c) {
				return fmt.Errorf("AI a propus un cod în afara candidaților permiși")
			}
			if _, _, e := priceValues(s, c); e != nil {
				r.Reason += " · " + e.Error()
			} else if r.Confidence >= j.Threshold {
				r.Status = "matched"
			}
		}
		j.Processed++
	}
	if e := m.savePriceJob(j); e != nil {
		return fmt.Errorf("salvarea rezultatelor a eșuat; procesarea s-a oprit")
	}
	return nil
}

// One proposed missing service per medical unit/payer/group/package/code. Even a
// low-confidence proposal reserves its candidate until reviewed: uncertainty is
// never presented as proof that a service is absent from WiseMED.
type priceMissing struct {
	Context priceContext
	Service priceService
}

func priceMissingServices(j *priceMatchJob) []priceMissing {
	present := map[string]bool{}
	contexts := map[string]priceContext{}
	for _, r := range j.Rows {
		c := priceEffectiveContext(j, r)
		key := c.Key + "|" + c.Specialty
		if c.Ignore {
			continue
		}
		if r.Status != "ignored" {
			contexts[key] = c
		}
		if r.Status == "ignored" && r.OriginalCode != "" {
			present[key+"|"+r.OriginalCode] = true
		}
		if r.Code != "" {
			present[key+"|"+r.Code] = true
		}
	}
	keys := []string{}
	for k := range contexts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := []priceMissing{}
	for _, k := range keys {
		c := contexts[k]
		for _, s := range priceCandidates(j, c) {
			if !present[k+"|"+s.Code] {
				out = append(out, priceMissing{c, s})
			}
		}
	}
	return out
}

// Import uses WiseMED labels, which may differ from CNAS (e.g. Dermatologie).
func priceImportSpecialty(j *priceMatchJob, code string) string {
	name := ""
	for _, sp := range j.Specialties {
		if sp.Code == code {
			name = sp.Name
			break
		}
	}
	if len(j.WiseSpecialties) == 0 {
		return name
	}
	for _, n := range j.WiseSpecialties {
		if priceNorm(n) == priceNorm(name) || priceNorm(n) == priceNorm(code) {
			return n
		}
	}
	matches := []string{}
	for _, n := range j.WiseSpecialties {
		if priceInferSpecialty(n, j.Specialties) == code {
			matches = append(matches, n)
		}
	}
	if len(matches) == 1 {
		return matches[0]
	}
	return ""
}

// A single user-selected points variant applies atomically to the entire job.
// This changes reimbursement values only, never AI decisions or confidence.
func priceApplyPoints(j *priceMatchJob, field string) error {
	if !validPointsField(field) {
		return fmt.Errorf("variantă de punctaj invalidă")
	}
	for _, r := range j.Rows {
		if r.Code == "" || priceIgnored(j, r) {
			continue
		}
		c := priceEffectiveContext(j, r)
		c.PointsField = field
		s, ok := priceServiceByCode(j, r.Code)
		if !ok {
			return fmt.Errorf("cod CNAS indisponibil: %s", r.Code)
		}
		if _, _, e := priceValues(s, c); e != nil {
			return fmt.Errorf("%s (%s): %w; varianta nu a fost schimbată", r.Name, r.Code, e)
		}
	}
	for _, v := range priceMissingServices(j) {
		c := v.Context
		c.PointsField = field
		if _, _, e := priceValues(v.Service, c); e != nil {
			return fmt.Errorf("%s (%s), serviciu lipsă: %w; varianta nu a fost schimbată", v.Service.Name, v.Service.Code, e)
		}
	}
	for i := range j.Contexts {
		j.Contexts[i].PointsField = field
	}
	for i := range j.Rows {
		r := &j.Rows[i]
		r.PointsField = ""
		if r.Code != "" && r.Status != "manual" {
			r.Status = "review"
			if r.Confidence >= j.Threshold {
				r.Status = "matched"
			}
		}
	}
	j.Revision++
	return nil
}

func priceIgnored(j *priceMatchJob, r priceRow) bool {
	return r.Status == "ignored" || priceEffectiveContext(j, r).Ignore
}
