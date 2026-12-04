package siuidata

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func diagnosisScope(f queryFilters) ([]string, bool, error) {
	types := f["type"]
	if len(types) == 0 {
		types = f["partnerCategory"]
	}
	if len(types) == 0 {
		return nil, false, fmt.Errorf("type required; use ALL for the union")
	}
	if len(types) == 1 && types[0] == "ALL" {
		return []string{}, true, nil
	}
	for i, v := range types {
		s, e := catalogueType(v)
		if e != nil {
			return nil, false, e
		}
		types[i] = s
	}
	return types, false, nil
}

// Only reviewed, current, equivalent/narrower mappings enter contextual retrieval
// by default. Scores are heuristic/model judgments, not clinical probabilities.
func diagnosisLinkPredicate(f queryFilters, args *[]any, alias string) (string, error) {
	status, e := f.one("mappingStatus")
	if e != nil {
		return "", e
	}
	if status == "" {
		status = "confirmed"
	}
	if status != "confirmed" && status != "suggested" && status != "all" {
		return "", fmt.Errorf("mappingStatus must be confirmed, suggested or all")
	}
	where := []string{alias + ".status<>'rejected'"}
	if status != "all" {
		*args = append(*args, status)
		where = append(where, fmt.Sprintf("%s.status=$%d", alias, len(*args)))
	}
	score, e := f.one("minConfidence")
	if e != nil {
		return "", e
	}
	if score != "" {
		n, e := strconv.ParseFloat(score, 64)
		if e != nil || n < 0 || n > 1 || strings.ContainsAny(score, "NnIi") {
			return "", fmt.Errorf("minConfidence must be 0..1")
		}
		*args = append(*args, n)
		where = append(where, fmt.Sprintf("%s.confidence >= $%d", alias, len(*args)))
	}
	relations := f["relation"]
	if len(relations) == 0 {
		relations = []string{"equivalent", "cim_narrower"}
	}
	for _, v := range relations {
		if !validDiagnosisRelation(v) {
			return "", fmt.Errorf("invalid relation")
		}
	}
	*args = append(*args, relations)
	where = append(where, fmt.Sprintf("%s.relation=ANY($%d::text[])", alias, len(*args)))
	return strings.Join(where, " AND "), nil
}
func validDiagnosisRelation(v string) bool {
	return v == "equivalent" || v == "cim_narrower" || v == "cim_broader" || v == "related"
}

func (m *Module) diagnosisQueryHTTP(w http.ResponseWriter, r *http.Request, route string) {
	if r.Method != "GET" {
		failure(w, 405, "GET required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	db, e := m.database(ctx)
	if e != nil {
		failure(w, 503, "database unavailable")
		return
	}
	f, e := parseFilters(r.URL.Query())
	if e != nil {
		failure(w, 400, e.Error())
		return
	}
	for k := range f {
		switch k {
		case "type", "partnerCategory", "limit", "start", "code", "q", "icd10Code", "cim10Code", "mappingStatus", "minConfidence", "relation", "status":
		default:
			failure(w, 400, "unknown diagnosis filter: "+k)
			return
		}
	}
	types, all, e := diagnosisScope(f)
	if e != nil {
		failure(w, 400, e.Error())
		return
	}
	if route == "diagnosis-mappings" {
		for _, key := range []string{"q", "code", "mappingStatus"} {
			if len(f[key]) > 0 {
				failure(w, 400, "unsupported mapping-list filter: "+key)
				return
			}
		}
	} else {
		wrong := "icd10Code"
		if route == "diagnoses/cim10" {
			wrong = "cim10Code"
		}
		if len(f[wrong])+len(f["status"]) > 0 {
			failure(w, 400, "use the opposite nomenclature code for context")
			return
		}
	}
	limit, start, e := pagination(f)
	if e != nil {
		failure(w, 400, e.Error())
		return
	}
	args := []any{types, all}
	where := []string{"($2::boolean OR n.types && $1::text[])"}
	if route == "diagnosis-mappings" {
		m.diagnosisLinksHTTP(ctx, w, db, f, types, all, limit, start)
		return
	}
	kind := "ICD10"
	if route == "diagnoses/cim10" {
		kind = "Cim10"
	}
	args = append(args, kind)
	where = append(where, "n.kind=$3")
	if len(f["code"]) > 0 {
		args = append(args, f["code"])
		where = append(where, fmt.Sprintf("n.code=ANY($%d::text[])", len(args)))
	}
	for _, q := range f["q"] {
		args = append(args, likePattern(q))
		where = append(where, fmt.Sprintf("(n.normalized LIKE $%d OR lower(n.code) LIKE $%d)", len(args), len(args)))
	}
	contextKey, column, self := "cim10Code", "cim10", "icd10"
	if kind == "Cim10" {
		contextKey, column, self = "icd10Code", "icd10", "cim10"
	}
	if len(f[contextKey]) > 0 {
		pred, e := diagnosisLinkPredicate(f, &args, "l")
		if e != nil {
			failure(w, 400, e.Error())
			return
		}
		args = append(args, f[contextKey])
		where = append(where, fmt.Sprintf("EXISTS(SELECT 1 FROM siui_data_current_diagnosis_links l WHERE l.%s=n.code AND l.%s=ANY($%d::text[]) AND %s AND ($2::boolean OR (l.icd_types && $1::text[] AND l.cim_types && $1::text[])))", self, column, len(args), pred))
	}
	base := " FROM siui_data_diagnosis_nodes n WHERE " + strings.Join(where, " AND ")
	var total int64
	if e = db.QueryRow(ctx, "SELECT count(*)"+base, args...).Scan(&total); e != nil {
		failure(w, 503, "cannot count diagnoses")
		return
	}
	args = append(args, limit, start)
	query := `SELECT jsonb_build_object('code',n.code,'name',n.name,'names',n.names,'types',n.types,'parentCode',n.parent_code,
 'confirmed',(SELECT count(*) FROM siui_data_current_diagnosis_links l WHERE l.` + self + `=n.code AND l.status='confirmed'),
 'suggested',(SELECT count(*) FROM siui_data_current_diagnosis_links l WHERE l.` + self + `=n.code AND l.status='suggested'),
 'assessment',(SELECT to_jsonb(a)-'fingerprint' FROM siui_data_diagnosis_assessments a WHERE n.kind='ICD10' AND a.icd10=n.code AND a.fingerprint=n.fingerprint ORDER BY (a.mode='ai') DESC,a.updated_at DESC LIMIT 1))` + base + fmt.Sprintf(" ORDER BY n.code LIMIT $%d OFFSET $%d", len(args)-1, len(args))
	diagnosisJSONRows(ctx, w, db, query, args, total, map[string]any{"limit": limit, "start": start, "kind": kind, "confidenceMeaning": "uncalibrated mapping confidence; human review is separate"})
}
func (m *Module) diagnosisLinksHTTP(ctx context.Context, w http.ResponseWriter, db *pgxpool.Pool, f queryFilters, types []string, all bool, limit, start int) {
	args := []any{types, all}
	where := []string{"($2::boolean OR (i.types && $1::text[] AND c.types && $1::text[]))"}
	for key, col := range map[string]string{"icd10Code": "l.icd10", "cim10Code": "l.cim10", "status": "l.status"} {
		if len(f[key]) > 0 {
			args = append(args, f[key])
			where = append(where, fmt.Sprintf("%s=ANY($%d::text[])", col, len(args)))
		}
	}
	if len(f["minConfidence"])+len(f["relation"]) > 0 {
		filters := queryFilters{"mappingStatus": []string{"all"}, "minConfidence": f["minConfidence"], "relation": f["relation"]}
		if len(filters["relation"]) == 0 {
			filters["relation"] = []string{"equivalent", "cim_narrower", "cim_broader", "related"}
		}
		pred, e := diagnosisLinkPredicate(filters, &args, "l")
		if e != nil {
			failure(w, 400, e.Error())
			return
		}
		pred = strings.Replace(pred, "l.status<>'rejected' AND ", "", 1)
		where = append(where, pred)
	}
	base := ` FROM siui_data_diagnosis_links l LEFT JOIN siui_data_diagnosis_nodes i ON i.kind='ICD10' AND i.code=l.icd10 LEFT JOIN siui_data_diagnosis_nodes c ON c.kind='Cim10' AND c.code=l.cim10 WHERE ` + strings.Join(where, " AND ")
	var total int64
	if e := db.QueryRow(ctx, "SELECT count(*)"+base, args...).Scan(&total); e != nil {
		failure(w, 503, "cannot count mappings")
		return
	}
	args = append(args, limit, start)
	query := `SELECT to_jsonb(l)||jsonb_build_object('icdName',i.name,'cimName',c.name,'stale',i.fingerprint IS DISTINCT FROM l.icd_fingerprint OR c.fingerprint IS DISTINCT FROM l.cim_fingerprint)` + base + fmt.Sprintf(" ORDER BY l.icd10,l.confidence DESC,l.cim10 LIMIT $%d OFFSET $%d", len(args)-1, len(args))
	diagnosisJSONRows(ctx, w, db, query, args, total, map[string]any{"limit": limit, "start": start})
}
func diagnosisJSONRows(ctx context.Context, w http.ResponseWriter, db *pgxpool.Pool, query string, args []any, total int64, meta map[string]any) {
	rows, e := db.Query(ctx, query, args...)
	if e != nil {
		failure(w, 503, "cannot query diagnosis data")
		return
	}
	defer rows.Close()
	result := []json.RawMessage{}
	for rows.Next() {
		var b []byte
		if e = rows.Scan(&b); e != nil {
			break
		}
		result = append(result, json.RawMessage(b))
	}
	if e != nil || rows.Err() != nil {
		failure(w, 503, "cannot read diagnosis data")
		return
	}
	listOutput(w, 200, result, total, meta)
}

// Reuses the existing CNAS graph. Absence of an explicit link means no result,
// never a fallback to all medicines or a guessed therapeutic indication.
func diagnosisMedicineClause(f queryFilters, args *[]any, where *[]string) error {
	if len(f["icd10Code"])+len(f["cim10Code"]) == 0 {
		if len(f["mappingStatus"])+len(f["minConfidence"])+len(f["relation"]) > 0 {
			return fmt.Errorf("mapping options require icd10Code or cim10Code")
		}
		return nil
	}
	checks, e := diagnosisContextChecks(f, args)
	if e != nil {
		return e
	}
	// Resolve the small explicit diagnosis→drug set first. Correlating the
	// diagnosis lookup against every medicine scans tens of thousands of rows.
	scoped := strings.ReplaceAll(checks, "(d.document->>'type')", "di.catalogue_type")
	*where = append(*where, `(d.import_id,d.code) IN (
 SELECT dt.import_id,dt.drug_code FROM siui_data_drug_terms dt
 JOIN siui_data_imports di ON di.id=dt.import_id
 JOIN siui_data_diagnosis_nodes i ON i.kind='ICD10' AND i.code=COALESCE(dt.attributes->>'hgIcd10',dt.attributes->>'icd10')
 WHERE dt.import_id=ANY($1::uuid[]) AND (`+scoped+`)
 UNION
 SELECT d2.import_id,d2.code FROM siui_data_records ar
 JOIN siui_data_imports di ON di.id=ar.import_id
 JOIN siui_data_diagnosis_nodes i ON i.kind='ICD10' AND i.code=ar.attributes->>'icd10'
 JOIN siui_data_drugs d2 ON d2.import_id=ar.import_id AND d2.active_substance=siui_data_drug_fold(ar.attributes->>'activeSubstance')
 WHERE ar.import_id=ANY($1::uuid[]) AND ar.kind='ActSubstICD10' AND (`+scoped+`))`)

	return nil
}

func diagnosisContextChecks(f queryFilters, args *[]any) (string, error) {
	codeChecks := []string{}
	if len(f["icd10Code"]) > 0 {
		*args = append(*args, f["icd10Code"])
		codeChecks = append(codeChecks, fmt.Sprintf("i.code=ANY($%d::text[])", len(*args)))
	}
	if len(f["cim10Code"]) > 0 {
		pred, e := diagnosisLinkPredicate(f, args, "l")
		if e != nil {
			return "", e
		}
		*args = append(*args, f["cim10Code"])
		codeChecks = append(codeChecks, fmt.Sprintf("EXISTS(SELECT 1 FROM siui_data_current_diagnosis_links l WHERE l.icd10=i.code AND l.cim10=ANY($%d::text[]) AND %s AND (d.document->>'type')=ANY(l.icd_types) AND (d.document->>'type')=ANY(l.cim_types))", len(*args), pred))
	}
	return strings.Join(codeChecks, " AND "), nil
}
func diagnosisFlatMedicineClause(f queryFilters, args *[]any, where *[]string, simple bool) error {
	if len(f["icd10Code"])+len(f["cim10Code"]) == 0 {
		return nil
	}
	checks, e := diagnosisContextChecks(f, args)
	if e != nil {
		return e
	}
	evidence := "COALESCE(t.attributes->>'hgIcd10',t.attributes->>'icd10')=i.code"
	if simple {
		evidence = "(" + evidence + " OR dg.value->'attributes'->>'icd10'=i.code)"
	}
	*where = append(*where, "EXISTS(SELECT 1 FROM siui_data_diagnosis_nodes i WHERE i.kind='ICD10' AND ("+checks+") AND "+evidence+")")
	return nil
}
