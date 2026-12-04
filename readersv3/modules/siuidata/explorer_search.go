package siuidata

import (
	"fmt"
	"strings"
)

// Index the existing JSON values rather than storing another copy of records.
// Keys are excluded; recursive scalar values include nested XML children.
const explorerSearchSchema = `
CREATE OR REPLACE FUNCTION siui_data_catalogue_text(jsonb) RETURNS text
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
 SELECT public.siui_data_drug_fold(jsonb_path_query_array($1,
 'strict $.** ? (@.type() == "string" || @.type() == "number" || @.type() == "boolean")')::text)
$$;
CREATE INDEX IF NOT EXISTS siui_data_common_search ON siui_data_common_records
 USING gin(siui_data_catalogue_text(payload) gin_trgm_ops);
INSERT INTO siui_data_schema_version(version) VALUES(9) ON CONFLICT DO NOTHING;
`

func catalogueSearchClauses(f queryFilters, args *[]any, where *[]string) error {
	for _, mode := range []struct{ suffix, operator string }{{"", " OR "}, {"All", " AND "}} {
		alternatives := []string{}
		for _, value := range f["q"+mode.suffix] {
			words := strings.Fields(value)
			if len(words) > 8 {
				return fmt.Errorf("at most 8 search words per value")
			}
			required := []string{}
			for _, word := range words {
				*args = append(*args, likePattern(word))
				required = append(required, fmt.Sprintf("siui_data_catalogue_text(c.payload) LIKE $%d", len(*args)))
			}
			if len(required) > 0 {
				alternatives = append(alternatives, "("+strings.Join(required, " AND ")+")")
			}
		}
		if len(alternatives) > 0 {
			*where = append(*where, "("+strings.Join(alternatives, mode.operator)+")")
		}
	}
	return nil
}
