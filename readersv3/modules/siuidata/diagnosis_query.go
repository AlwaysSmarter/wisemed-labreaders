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
		case "type", "partnerCategory", "limit", "start", "code", "q", "icd10Code", "cim10Code", "mappingStatus", "minConfidence", "relation", "status", "includeParents":
		default:
			failure(w, 400, "unknown diagnosis filter: "+k)
			return
		}
	}
	includeParents := false
	if raw, err := f.one("includeParents"); err != nil {
		failure(w, 400, err.Error())
		return
	} else if raw != "" {
		includeParents, err = strconv.ParseBool(raw)
		if err != nil || route != "diagnoses/cim10" {
			failure(w, 400, "includeParents requires a boolean on diagnoses/cim10")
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
	// Prefixes select context mode; * takes precedence across multiple q values.
	contextKey, column, self := "cim10Code", "cim10", "icd10"
	if kind == "Cim10" {
		contextKey, column, self = "icd10Code", "icd10", "cim10"
	}
	includeUnmapped := false
	orderBy := "n.code"
	for i, q := range f["q"] {
		q = strings.TrimSpace(q)
		if strings.HasPrefix(q, "*") {
			delete(f, contextKey)
			q = strings.TrimSpace(q[1:])
		} else if strings.HasPrefix(q, "+") {
			includeUnmapped = true
			q = strings.TrimSpace(q[1:])
		}
		f["q"][i] = q
	}
	qAlternatives := []string{}
	for _, q := range f["q"] {
		words := strings.Fields(q)
		if len(words) > 8 {
			failure(w, 400, "at most 8 search words per value")
			return
		}
		required := []string{}
		for _, word := range words {
			args = append(args, likePattern(word))
			required = append(required, fmt.Sprintf("(n.normalized LIKE $%d OR lower(n.code) LIKE $%d)", len(args), len(args)))
		}
		if len(required) > 0 {
			qAlternatives = append(qAlternatives, "("+strings.Join(required, " AND ")+")")
		}
	}
	if len(qAlternatives) > 0 {
		where = append(where, "("+strings.Join(qAlternatives, " OR ")+")")
	}

	if len(f[contextKey]) > 0 {
		// Diagnosis lookup includes explicit imported associations as well as
		// equivalence links; medicine retrieval keeps its narrower defaults.
		if len(f["relation"]) == 0 {
			f["relation"] = []string{"equivalent", "cim_narrower", "cim_broader", "related"}
		}
		pred, e := diagnosisLinkPredicate(f, &args, "l")
		if e != nil {
			failure(w, 400, e.Error())
			return
		}
		codes := append([]string(nil), f[contextKey]...)
		if kind == "ICD10" {
			for i, code := range codes {
				codes[i] = strings.ReplaceAll(strings.TrimSpace(code), "†", "+")
			}
		}
		args = append(args, codes)
		contextMatch := fmt.Sprintf("l.%s=ANY($%d::text[])", column, len(args))
		if kind == "ICD10" {
			contextMatch = fmt.Sprintf("(%s OR regexp_replace(l.cim10,'^.*_','')=ANY($%d::text[]))", contextMatch, len(args))
		}
		contextPredicate := fmt.Sprintf("EXISTS(SELECT 1 FROM siui_data_current_diagnosis_links l WHERE l.%s=n.code AND %s AND %s AND ($2::boolean OR (l.icd_types && $1::text[] AND l.cim_types && $1::text[])))", self, contextMatch, pred)
		if includeUnmapped {
			// Only genuinely unmapped codes bypass the context. Existing decisions,
			// including rejected, suggested and stale links, must not become a fallback
			// merely because they fail the requested mapping filters or category.
			orderBy = "(" + contextPredicate + ") DESC, n.code"
			contextPredicate = "(" + contextPredicate + fmt.Sprintf(" OR NOT EXISTS(SELECT 1 FROM siui_data_diagnosis_links unmapped WHERE unmapped.%s=n.code))", self)
		}
		where = append(where, contextPredicate)
	}
	base := " FROM siui_data_diagnosis_nodes n WHERE " + strings.Join(where, " AND ")
	var total int64
	if e = db.QueryRow(ctx, "SELECT count(*)"+base, args...).Scan(&total); e != nil {
		failure(w, 503, "cannot count diagnoses")
		return
	}
	args = append(args, limit, start)
	parentProjection := ""
	if includeParents {
		parentProjection = cim10ParentsProjection
	}
	query := `SELECT jsonb_build_object('code',n.code,'name',n.name,'names',n.names,'types',n.types,'parentCode',n.parent_code,
 'confirmed',(SELECT count(*) FROM siui_data_current_diagnosis_links l WHERE l.` + self + `=n.code AND l.status='confirmed'),
 'suggested',(SELECT count(*) FROM siui_data_current_diagnosis_links l WHERE l.` + self + `=n.code AND l.status='suggested'),
 'assessment',(SELECT to_jsonb(a)-'fingerprint' FROM siui_data_diagnosis_assessments a WHERE n.kind='ICD10' AND a.icd10=n.code AND a.fingerprint=n.fingerprint ORDER BY (a.mode='ai') DESC,a.updated_at DESC LIMIT 1))` + parentProjection + base + fmt.Sprintf(" ORDER BY %s LIMIT $%d OFFSET $%d", orderBy, len(args)-1, len(args))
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

// Build a small indexed restriction set once, then left-join it to medicines.
// Medicines without any explicit diagnosis remain eligible, sorted last.
func diagnosisMedicineClause(f queryFilters, args *[]any, where *[]string) (string, error) {
	if len(f["icd10Code"])+len(f["cim10Code"]) == 0 {
		if len(f["mappingStatus"])+len(f["minConfidence"])+len(f["relation"]) > 0 {
			return "", fmt.Errorf("mapping options require icd10Code or cim10Code")
		}
		return "", nil
	}
	checks, e := diagnosisContextChecks(f, args)
	if e != nil {
		return "", e
	}
	scoped := strings.ReplaceAll(checks, "(d.document->>'type')", "di.catalogue_type")
	join := ` LEFT JOIN (SELECT de.import_id,de.drug_code,bool_or(i.code IS NOT NULL AND (` + scoped + `)) AS matched
 FROM siui_data_drug_diagnoses de JOIN siui_data_imports di ON di.id=de.import_id
 LEFT JOIN siui_data_diagnosis_nodes i ON i.kind='ICD10' AND i.code=de.icd10
 WHERE de.import_id=ANY($1::uuid[]) GROUP BY de.import_id,de.drug_code) dx ON dx.import_id=d.import_id AND dx.drug_code=d.code`
	*where = append(*where, "(dx.drug_code IS NULL OR dx.matched)")
	return join, nil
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
	termCode := "COALESCE(NULLIF(t.attributes->>'hgIcd10',''),NULLIF(t.attributes->>'icd10',''))"
	matches := func(code string) string {
		return "(" + code + " IS NULL OR EXISTS(SELECT 1 FROM siui_data_diagnosis_nodes i WHERE i.kind='ICD10' AND (" + checks + ") AND i.code=" + code + "))"
	}
	predicate := matches(termCode)
	if simple {
		predicate += " AND " + matches("NULLIF(dg.value->'attributes'->>'icd10','')")
	}
	*where = append(*where, "(dx.drug_code IS NULL OR ("+predicate+"))")

	return nil
}

// Ancestors are context for a paginated match, not extra search matches. Walk
// explicit parent_code links; never infer ancestry from the composite code.
const cim10ParentsProjection = ` || jsonb_build_object('parents', COALESCE((
 WITH RECURSIVE ancestors AS (
   SELECT p.code,p.name,p.parent_code,1 AS depth,ARRAY[n.code,p.code] AS visited
   FROM siui_data_diagnosis_nodes p
   WHERE p.kind='Cim10' AND p.code=n.parent_code AND p.code<>n.code
     AND ($2::boolean OR p.types && $1::text[])
   UNION ALL
   SELECT p.code,p.name,p.parent_code,a.depth+1,a.visited||p.code
   FROM siui_data_diagnosis_nodes p JOIN ancestors a ON p.code=a.parent_code
   WHERE p.kind='Cim10' AND NOT p.code=ANY(a.visited) AND a.depth<32
     AND ($2::boolean OR p.types && $1::text[])
 ) SELECT jsonb_agg(jsonb_build_object('code',code,'name',name,'parentCode',parent_code) ORDER BY depth DESC)
 FROM ancestors
), '[]'::jsonb))`
