package siuidata

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"strings"
)

// GET nomenclatures lists every available kind. GET nomenclatures/{kind}
// returns one row per common identity, with source variants and memberships.
// A category (or explicit ALL) is required to avoid silently broadening scope.
func (m *Module) unionHTTP(ctx context.Context, w http.ResponseWriter, r *http.Request, db *pgxpool.Pool, route string) {
	f, e := parseFilters(r.URL.Query())
	if e != nil {
		failure(w, 400, e.Error())
		return
	}
	for name := range f {
		switch name {
		case "type", "partnerCategory", "code", "source", "name", "nameAll", "q", "qAll", "expand", "limit", "start":
		default:
			if !strings.HasPrefix(name, "attr.") {
				failure(w, 400, "unknown filter: "+name)
				return
			}
		}
	}
	types := f["type"]
	if len(types) == 0 {
		types = f["partnerCategory"]
	}
	if len(types) == 0 {
		failure(w, 400, "type or partnerCategory required; use ALL for the union")
		return
	}
	all := len(types) == 1 && strings.EqualFold(types[0], "ALL")
	if !all {
		for i, v := range types {
			types[i], e = catalogueType(v)
			if e != nil {
				failure(w, 400, e.Error())
				return
			}
		}
	}
	limit, start, e := pagination(f)
	if e != nil {
		failure(w, 400, e.Error())
		return
	}
	if route == "nomenclatures" {
		m.unionKindsHTTP(ctx, w, db, f, types, all, limit, start)
		return
	}
	expand, e := f.one("expand")
	if e != nil || (expand != "" && expand != "true" && expand != "false") {
		failure(w, 400, "invalid expand")
		return
	}
	args := []any{types, all}
	scope := `EXISTS(SELECT 1 FROM siui_data_memberships m WHERE m.record_id=c.id AND ($2::boolean OR m.catalogue_type=ANY($1::text[])))`
	where := []string{scope}
	kind := strings.TrimPrefix(route, "nomenclatures/")
	if route != "nomenclatures" {
		args = append(args, kind)
		where = append(where, fmt.Sprintf("e.kind=$%d", len(args)))
	}
	if len(f["code"]) > 0 {
		args = append(args, f["code"])
		where = append(where, fmt.Sprintf("e.code=ANY($%d::text[])", len(args)))
	}
	if len(f["source"]) > 0 {
		args = append(args, f["source"])
		where = append(where, fmt.Sprintf("e.source=ANY($%d::text[])", len(args)))
	}
	f.textClauses(&args, &where, "c.name_normalized", "name")
	if e = catalogueSearchClauses(f, &args, &where); e != nil {
		failure(w, 400, e.Error())
		return
	}
	for key, vals := range f {
		if strings.HasPrefix(key, "attr.") {
			if len(key) > 128 {
				failure(w, 400, "attribute name too long")
				return
			}
			options := []string{}
			for _, value := range vals {
				encoded, _ := json.Marshal(map[string]string{strings.TrimPrefix(key, "attr."): value})
				args = append(args, string(encoded))
				options = append(options, fmt.Sprintf("c.attributes @> $%d::jsonb", len(args)))
			}
			where = append(where, "("+strings.Join(options, " OR ")+")")
		}
	}
	tx, e := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if e != nil {
		failure(w, 503, "database unavailable")
		return
	}
	defer tx.Rollback(context.Background())
	pred := strings.Join(where, " AND ")
	base := ` FROM siui_data_entities e JOIN siui_data_common_records c ON c.entity_id=e.id WHERE ` + pred
	var total int64
	count := `SELECT count(DISTINCT e.id)` + base
	// Active Drug codes are validated as unique at import. For an unfiltered
	// single-category page, the exact published count avoids a full scan.
	fastCount := kind == "Drug" && !all && len(types) == 1
	for key := range f {
		switch key {
		case "type", "partnerCategory", "limit", "start", "expand":
		default:
			fastCount = false
		}
	}
	var publishedCount *int64
	if fastCount {
		e = tx.QueryRow(ctx, `SELECT (statistics->'Drug'->>'active')::bigint FROM siui_data_active a JOIN siui_data_imports i ON i.id=a.import_id WHERE a.catalogue_type=$1`, types[0]).Scan(&publishedCount)
		if e != nil && e != pgx.ErrNoRows {
			failure(w, 503, "cannot read published count")
			return
		}
	}
	if publishedCount != nil {
		total = *publishedCount
		e = nil
	} else {
		e = tx.QueryRow(ctx, count, args...).Scan(&total)
	}
	if e != nil {
		m.rt.Logf("union count: %v", e)
		failure(w, 503, "cannot count nomenclatures")
		return
	}
	args = append(args, limit, start)
	suffix := fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)-1, len(args))
	query := ""
	// Page identities first. The expensive document joins run for at most limit
	// identities, never for the full medicine catalogue.
	extra := `'{}'::jsonb`
	if expand == "true" {
		extra = `jsonb_build_object('references',COALESCE((SELECT jsonb_agg(jsonb_build_object('attribute',rr.attribute,'kind',rr.target_kind,'code',c.attributes->>rr.attribute,'records',COALESCE((SELECT jsonb_agg(rc.payload) FROM siui_data_entities re JOIN siui_data_common_records rc ON rc.entity_id=re.id WHERE re.kind=rr.target_kind AND re.code=c.attributes->>rr.attribute AND (re.source='' OR re.source=e.source) AND EXISTS(SELECT 1 FROM siui_data_memberships rm JOIN siui_data_memberships sm ON sm.catalogue_type=rm.catalogue_type WHERE rm.record_id=rc.id AND sm.record_id=c.id AND ($2::boolean OR sm.catalogue_type=ANY($1::text[])))),'[]'::jsonb)) ORDER BY rr.attribute) FROM siui_data_reference_rules rr WHERE rr.kind=e.kind AND c.attributes ? rr.attribute),'[]'::jsonb))`
	}
	query = `WITH page AS (SELECT e.id FROM siui_data_entities e WHERE EXISTS(SELECT 1 FROM siui_data_common_records c WHERE c.entity_id=e.id AND ` + pred + `) ORDER BY e.id` + suffix + `)
 SELECT jsonb_build_object('id',e.id,'kind',e.kind,'code',e.code,'source',e.source,
 'types',(SELECT jsonb_agg(t ORDER BY t) FROM (SELECT DISTINCT m.catalogue_type t FROM siui_data_common_records cc JOIN siui_data_memberships m ON m.record_id=cc.id WHERE cc.entity_id=e.id) tt),
 'variants',(SELECT jsonb_agg(c.payload||jsonb_build_object('recordId',c.id,'types',(SELECT jsonb_agg(m.catalogue_type ORDER BY m.catalogue_type) FROM siui_data_memberships m WHERE m.record_id=c.id))||` + extra + ` ORDER BY c.id)
 FROM siui_data_common_records c WHERE c.entity_id=e.id AND ` + scope + `))
 FROM page JOIN siui_data_entities e ON e.id=page.id ORDER BY e.id`
	rows, e := tx.Query(ctx, query, args...)
	if e != nil {
		m.rt.Logf("union query: %v", e)
		failure(w, 503, "cannot query nomenclatures")
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var b []byte
		if e = rows.Scan(&b); e != nil {
			break
		}
		items = append(items, b)
	}
	if e != nil || rows.Err() != nil {
		failure(w, 503, "cannot read nomenclatures")
		return
	}
	listOutput(w, 200, items, total, map[string]any{"limit": limit, "start": start, "types": types})
}

// Discovery uses import statistics (hundreds of rows), not a scan of millions
// of variants. Counts remain explicitly per source and never masquerade as a
// distinct union count. Detail endpoints count distinct identities.
func (m *Module) unionKindsHTTP(ctx context.Context, w http.ResponseWriter, db *pgxpool.Pool, f queryFilters, types []string, all bool, limit, start int) {
	for name := range f {
		if name != "type" && name != "partnerCategory" && name != "limit" && name != "start" {
			failure(w, 400, "kind discovery supports type, limit and start only")
			return
		}
	}
	rows, e := db.Query(ctx, `SELECT jsonb_build_object('kind',k.key,'types',jsonb_agg(a.catalogue_type ORDER BY a.catalogue_type),'sourceCounts',jsonb_object_agg(a.catalogue_type,k.value||jsonb_build_object('asOf',i.as_of,'sourceDate',i.source_date))) FROM siui_data_active a JOIN siui_data_imports i ON i.id=a.import_id CROSS JOIN LATERAL jsonb_each(i.statistics) k WHERE $2::boolean OR a.catalogue_type=ANY($1::text[]) GROUP BY k.key ORDER BY k.key`, types, all)
	if e != nil {
		failure(w, 503, "cannot list nomenclature kinds")
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var data []byte
		if e = rows.Scan(&data); e != nil {
			break
		}
		items = append(items, data)
	}
	if e != nil || rows.Err() != nil {
		failure(w, 503, "cannot read nomenclature kinds")
		return
	}
	total := len(items)
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	listOutput(w, 200, items[start:end], int64(total), map[string]any{"types": types, "limit": limit, "start": start})
}
