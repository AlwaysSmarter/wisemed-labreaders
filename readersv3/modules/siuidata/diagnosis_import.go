package siuidata

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type diagnosisImportEntry struct {
	Code    string `json:"code"`
	Details *struct {
		Code   string `json:"code"`
		COD999 *struct {
			Code string `json:"code"`
		} `json:"cod999"`
	} `json:"details"`
}
type diagnosisImportFile struct {
	Locale    string                          `json:"locale"`
	Revision  string                          `json:"revision"`
	Diagnoses map[string]diagnosisImportEntry `json:"diagnoses"`
}
type diagnosisImportPair struct{ Code, ICD string }
type diagnosisImportReport struct {
	Diagnoses   int                   `json:"diagnoses"`
	WithoutLink int                   `json:"withoutLink"`
	Matched     int                   `json:"matched"`
	Imported    int                   `json:"imported"`
	Existing    int                   `json:"existing"`
	Unresolved  []diagnosisImportPair `json:"unresolved"`
}

var importDiagnosisCode = regexp.MustCompile(`^[A-Z][0-9]{2}(\.[0-9A-Z]{1,3})?[+*†]?$`)
var importNumericCode = regexp.MustCompile(`^[0-9]{1,10}$`)

func parseDiagnosisImport(r io.Reader) ([]diagnosisImportPair, diagnosisImportReport, error) {
	var f diagnosisImportFile
	report := diagnosisImportReport{Unresolved: []diagnosisImportPair{}}
	d := json.NewDecoder(r)
	if err := d.Decode(&f); err != nil {
		return nil, report, err
	}
	if d.Decode(new(any)) != io.EOF {
		return nil, report, fmt.Errorf("one JSON object required")
	}
	if f.Locale != "ro" || f.Revision != "10" || len(f.Diagnoses) == 0 {
		return nil, report, fmt.Errorf("expected locale ro, revision 10 and diagnoses")
	}
	pairs := []diagnosisImportPair{}
	report.Diagnoses = len(f.Diagnoses)
	for key, entry := range f.Diagnoses {
		if !importDiagnosisCode.MatchString(key) || key != entry.Code || entry.Details == nil || entry.Details.Code != key {
			return nil, report, fmt.Errorf("invalid diagnosis entry %q", key)
		}
		if entry.Details.COD999 == nil {
			report.WithoutLink++
			continue
		}
		code := strings.TrimSpace(entry.Details.COD999.Code)
		if !importNumericCode.MatchString(code) {
			return nil, report, fmt.Errorf("invalid cod999 for %s", key)
		}
		pairs = append(pairs, diagnosisImportPair{strings.ReplaceAll(key, "†", "+"), code})
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].Code < pairs[j].Code })
	return pairs, report, nil
}

// Import only explicit cod999 associations; never infer links from morbidity,
// labels, hierarchy numbers, or parent codes. Existing decisions are preserved.
func importDiagnosisLinks(ctx context.Context, db *pgxpool.Pool, pairs []diagnosisImportPair, report diagnosisImportReport, actor string) (diagnosisImportReport, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return report, err
	}
	defer tx.Rollback(context.Background())
	_, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(1936288117,100);
 LOCK TABLE siui_data_diagnosis_links IN SHARE ROW EXCLUSIVE MODE;
 CREATE TEMP TABLE diagnosis_file_links(code text PRIMARY KEY,icd10 text NOT NULL) ON COMMIT DROP;`)
	if err != nil {
		return report, err
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"diagnosis_file_links"}, []string{"code", "icd10"}, pgx.CopyFromSlice(len(pairs), func(i int) ([]any, error) { return []any{pairs[i].Code, pairs[i].ICD}, nil }))
	if err != nil {
		return report, err
	}
	_, err = tx.Exec(ctx, `CREATE TEMP TABLE diagnosis_file_matches ON COMMIT DROP AS
 SELECT DISTINCT f.code,i.code AS icd10,c.code AS cim10,i.fingerprint AS ih,c.fingerprint AS ch
 FROM diagnosis_file_links f JOIN siui_data_diagnosis_nodes i ON i.kind='ICD10' AND i.code=f.icd10
 JOIN siui_data_diagnosis_nodes c ON c.kind='Cim10' AND (c.code=f.code OR regexp_replace(c.code,'^.*_','')=f.code);`)
	if err != nil {
		return report, err
	}
	rows, err := tx.Query(ctx, `SELECT f.code,f.icd10 FROM diagnosis_file_links f WHERE NOT EXISTS(SELECT 1 FROM diagnosis_file_matches m WHERE m.code=f.code) ORDER BY f.code`)
	if err != nil {
		return report, err
	}
	for rows.Next() {
		var p diagnosisImportPair
		if err = rows.Scan(&p.Code, &p.ICD); err != nil {
			break
		}
		report.Unresolved = append(report.Unresolved, p)
	}
	rows.Close()
	if err != nil {
		return report, err
	}
	if rows.Err() != nil {
		return report, rows.Err()
	}
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM diagnosis_file_matches`).Scan(&report.Matched); err != nil {
		return report, err
	}
	err = tx.QueryRow(ctx, `WITH inserted AS (
 INSERT INTO siui_data_diagnosis_links(icd10,cim10,confidence,relation,status,source,rationale,model,prompt_version,icd_fingerprint,cim_fingerprint,actor)
 SELECT icd10,cim10,1,'related','confirmed','manual','Asociere explicită details.cod999 din fișierul CID10–ICD10; nu implică echivalență clinică.','file:cod999','cod999-import-v1',ih,ch,$1 FROM diagnosis_file_matches
 ON CONFLICT(icd10,cim10) DO NOTHING RETURNING *), audited AS (
 INSERT INTO siui_data_diagnosis_audit(icd10,cim10,actor,after_value)
 SELECT icd10,cim10,$1,to_jsonb(inserted) FROM inserted RETURNING 1)
 SELECT count(*) FROM audited`, actor).Scan(&report.Imported)
	if err != nil {
		return report, err
	}
	report.Existing = report.Matched - report.Imported
	return report, tx.Commit(ctx)
}

func diagnosisImportHTTP(ctx context.Context, w http.ResponseWriter, r *http.Request, db *pgxpool.Pool, actor string) {
	if r.Method != http.MethodPost {
		failure(w, 405, "POST required")
		return
	}
	pairs, report, err := parseDiagnosisImport(http.MaxBytesReader(w, r.Body, 32<<20))
	if err != nil {
		failure(w, 400, err.Error())
		return
	}
	report, err = importDiagnosisLinks(ctx, db, pairs, report, actor)
	if err != nil {
		failure(w, 503, "cannot import diagnosis links; transaction rolled back")
		return
	}
	output(w, 200, report)
}
