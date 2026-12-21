package siuidata

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5"
	"net/http"
	"strings"
)

// The prescription editor stores these source values on the prescription itself.
// A row is one Drug + CopaymentListDrug; diagnosis/protocol joins must not multiply it.
var wiseMedDrugFields = []string{"code", "name", "presentationMode", "isNarcotic", "isFractional", "isSpecial", "isBrand", "hasBioEchiv", "qtyPerPackage", "pricePerPackage", "wholeSalePricePerPackage", "prescriptionMode", "activeSubstance", "concentration", "pharmaceuticalForm", "company", "country", "atc"}
var wiseMedListFields = []string{"code", "description", "percent", "drugMaxNo", "prescriptionMaxNo", "maxValue"}
var wiseMedCompensationFields = []string{"nhpCode", "diseaseCode", "maxPrice", "maxPriceUT", "wholeSalePrice", "copaymentValue", "copaymentValue90", "referencePrice", "specialLaw", "needApproval", "contractCv", "hgIcd10", "overValue", "needSpecialty", "classifInsulin", "hgDci", "hgAtc"}

func wiseMedDrugColumns() map[string]string {
	out := map[string]string{}
	for _, k := range wiseMedDrugFields {
		out["d_"+k] = "d.attributes->>'" + k + "'"
	}
	out["d_code"], out["d_name"] = "d.code", "d.name"
	for _, k := range wiseMedListFields {
		name := k
		if k == "description" {
			name = "name"
		}
		out["clt_"+name] = "t.document->'copaymentList'->>'" + k + "'"
	}
	for _, k := range wiseMedCompensationFields {
		out["cld_"+k] = "t.attributes->>'" + k + "'"
	}
	out["cld_diseaseName"] = "t.document->'disease'->>'description'"
	return out
}

func wiseMedDrugPayload() string {
	columns := wiseMedDrugColumns()
	pairs := []string{}
	// Fixed field order keeps query text deterministic.
	keys := []string{}
	for _, k := range wiseMedDrugFields {
		keys = append(keys, "d_"+k)
	}
	for _, k := range wiseMedListFields {
		if k == "description" {
			k = "name"
		}
		keys = append(keys, "clt_"+k)
	}
	for _, k := range wiseMedCompensationFields {
		keys = append(keys, "cld_"+k)
	}
	keys = append(keys, "cld_diseaseName")
	for _, k := range keys {
		pairs = append(pairs, "'"+k+"',COALESCE("+columns[k]+",'')")
	}
	return "jsonb_build_object(" + strings.Join(pairs, ",") + ") || jsonb_build_object('_id',d.import_id::text||':'||d.code||':'||COALESCE(t.ordinal::text,'none'),'type',d.document->>'type','clt_personStates',COALESCE((SELECT jsonb_agg((x->'attributes')-'copaymentListType') FROM jsonb_array_elements(t.document->'copaymentList'->'personStateRules') x),'[]'::jsonb))"
}

func (m *Module) wiseMedDrugsHTTP(ctx context.Context, w http.ResponseWriter, r *http.Request, tx pgx.Tx, f queryFilters, ids []string, meta map[string]any) {
	// ACE has used both skip and start. Conflicting offsets are not silently ignored.
	skip, e := f.one("skip")
	if e != nil {
		failure(w, 400, e.Error())
		return
	}
	if skip != "" {
		start, e := f.one("start")
		if e != nil || (start != "" && start != skip) {
			failure(w, 400, "conflicting skip/start")
			return
		}
		f["start"] = []string{skip}
	}
	delete(f, "skip")
	limit, start, e := pagination(f)
	if e != nil {
		failure(w, 400, e.Error())
		return
	}
	args := []any{ids}
	where := []string{"d.import_id=ANY($1::uuid[])"}
	columns := wiseMedDrugColumns()
	columns["_filter_nume_categorie_boala"] = columns["cld_diseaseName"]
	ignored := map[string]bool{"type": true, "partnerCategory": true, "limit": true, "start": true, "fid": true, "sfid": true, "cmd": true, "fisaid": true, "retetaid": true, "_dc": true, "siui_data": true, "icd10Code": true, "cim10Code": true, "listCodes": true, "listOptions": true, "allowedDiseaseCodes": true}
	for key, values := range f {
		if ignored[key] {
			continue
		}
		column, ok := columns[key]
		if !ok {
			failure(w, 400, "unknown WiseMed medicine filter: "+key)
			return
		}
		// Every name fragment must match; list/code chips remain alternatives.
		alternatives := []string{}
		for _, v := range values {
			for _, part := range strings.Split(v, ";") {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				args = append(args, likePattern(normalizeText(part)))
				if key == "d_name" {
					column = "d.name_normalized"
				}
				expression := "siui_data_drug_fold(COALESCE(" + column + ",''))"
				if key == "d_name" {
					expression = column
				}
				alternatives = append(alternatives, fmt.Sprintf("%s LIKE $%d ESCAPE E'\\\\'", expression, len(args)))
			}
		}
		if len(alternatives) > 0 {
			operator := " OR "
			if key == "d_name" {
				operator = " AND "
			}
			where = append(where, "("+strings.Join(alternatives, operator)+")")
		}
	}
	if len(f["icd10Code"])+len(f["cim10Code"]) > 0 {
		checks, err := diagnosisContextChecks(f, &args)
		if err != nil {
			failure(w, 400, err.Error())
			return
		}
		// Strict context is opt-in in the editor. Do not mix in unlinked drugs.
		where = append(where, "EXISTS(SELECT 1 FROM siui_data_drug_diagnoses dx JOIN siui_data_diagnosis_nodes i ON i.kind='ICD10' AND i.code=dx.icd10 WHERE dx.import_id=d.import_id AND dx.drug_code=d.code AND ("+checks+"))")
		// A drug may have several compensation rows: reject explicit mismatches.
		where = append(where, "(NULLIF(t.attributes->>'hgIcd10','') IS NULL OR EXISTS(SELECT 1 FROM siui_data_diagnosis_nodes i WHERE i.kind='ICD10' AND i.code=t.attributes->>'hgIcd10' AND ("+checks+")))")
	}
	if raw, err := f.one("listCodes"); err != nil {
		failure(w, 400, err.Error())
		return
	} else if raw != "" {
		codes := []string{}
		for _, code := range strings.Split(raw, ";") {
			if code = strings.TrimSpace(code); code != "" {
				codes = append(codes, code)
			}
		}
		args = append(args, codes)
		where = append(where, fmt.Sprintf("COALESCE(t.copayment_list,'')=ANY($%d::text[])", len(args)))
	}
	// WiseMed supplies the patient's server-validated categories. An explicit
	// empty list (";") means uncategorized rows only; omission preserves the
	// generic catalogue API. Exact equality prevents G1 from admitting G10.
	// Apply before COUNT, list options and LIMIT so only one page crosses the wire.
	if _, present := f["allowedDiseaseCodes"]; present {
		raw, err := f.one("allowedDiseaseCodes")
		if err != nil {
			failure(w, 400, err.Error())
			return
		}
		codes := []string{}
		for _, code := range strings.Split(raw, ";") {
			if code = strings.TrimSpace(code); code != "" {
				codes = append(codes, code)
			}
		}
		args = append(args, codes)
		where = append(where, fmt.Sprintf("(t.disease_code IS NULL OR t.disease_code='' OR t.disease_code=ANY($%d::text[]))", len(args)))
		meta["patientCategoryFilter"] = true
	}
	from := "siui_data_drugs d LEFT JOIN siui_data_drug_terms t ON t.import_id=d.import_id AND t.drug_code=d.code AND t.source_kind='CopaymentListDrug'"
	condition := strings.Join(where, " AND ")
	options, err := f.one("listOptions")
	if err != nil || (options != "" && options != "1") {
		failure(w, 400, "invalid listOptions")
		return
	}
	if options == "1" {
		rows, err := tx.Query(ctx, "SELECT DISTINCT t.copayment_list,COALESCE(t.document->'copaymentList'->>'description',''),COALESCE(t.document->'copaymentList'->>'percent','') FROM "+from+" WHERE "+condition+" AND t.copayment_list<>'' ORDER BY 1,2,3", args...)
		if err != nil {
			failure(w, 503, "cannot query compensation lists")
			return
		}
		defer rows.Close()
		items := []map[string]string{}
		for rows.Next() {
			var code, name, percent string
			if err = rows.Scan(&code, &name, &percent); err != nil {
				failure(w, 503, "cannot read compensation lists")
				return
			}
			items = append(items, map[string]string{"code": code, "name": name, "percent": percent})
		}
		if rows.Err() != nil {
			failure(w, 503, "cannot read compensation lists")
			return
		}
		listOutput(w, 200, items, int64(len(items)), meta)
		return
	}
	var total int64
	if e = tx.QueryRow(ctx, "SELECT count(*) FROM "+from+" WHERE "+condition, args...).Scan(&total); e != nil {
		failure(w, 503, "cannot count WiseMed medicines")
		return
	}
	args = append(args, limit, start)
	// Page lightweight identities first. JSON projection (including person-state
	// rules) must run for the returned page only, not for thousands of OFFSET rows.
	rows, e := tx.Query(ctx, fmt.Sprintf(`WITH page AS MATERIALIZED (
 SELECT d.import_id,d.code,t.ordinal FROM %s WHERE %s
 ORDER BY d.name,d.code,d.import_id,t.ordinal NULLS FIRST LIMIT $%d OFFSET $%d
) SELECT %s FROM page p
 JOIN siui_data_drugs d ON d.import_id=p.import_id AND d.code=p.code
 LEFT JOIN siui_data_drug_terms t ON t.import_id=p.import_id AND t.drug_code=p.code AND t.ordinal=p.ordinal
 ORDER BY d.name,d.code,d.import_id,t.ordinal NULLS FIRST`, from, condition, len(args)-1, len(args), wiseMedDrugPayload()), args...)
	if e != nil {
		failure(w, 503, "cannot query WiseMed medicines")
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var b []byte
		if e = rows.Scan(&b); e != nil {
			break
		}
		items = append(items, json.RawMessage(b))
	}
	if e != nil || rows.Err() != nil {
		failure(w, 503, "cannot read WiseMed medicines")
		return
	}
	meta["start"], meta["limit"] = start, limit
	if int64(start+len(items)) < total {
		meta["nextStart"] = start + len(items)
	}
	listOutput(w, 200, items, total, meta)
}
