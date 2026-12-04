package siuidata

import (
	"context"
	"github.com/jackc/pgx/v5"
)

const diagnosisDrugSchema = `
CREATE TABLE IF NOT EXISTS siui_data_drug_diagnoses(
 import_id uuid NOT NULL REFERENCES siui_data_imports(id) ON DELETE CASCADE,
 drug_code text NOT NULL,icd10 text NOT NULL,source_kind text NOT NULL,
 PRIMARY KEY(import_id,drug_code,icd10,source_kind)
);
CREATE INDEX IF NOT EXISTS siui_diag_drug_reverse ON siui_data_drug_diagnoses(import_id,icd10,drug_code);
INSERT INTO siui_data_schema_version VALUES(11) ON CONFLICT DO NOTHING;
`

func refreshDiagnosisDrugEdges(ctx context.Context, tx pgx.Tx) error {
	var exists bool
	if e := tx.QueryRow(ctx, `SELECT to_regclass('siui_data_drug_diagnoses') IS NOT NULL`).Scan(&exists); e != nil || !exists {
		return e
	}
	_, e := tx.Exec(ctx, `DELETE FROM siui_data_drug_diagnoses;
 INSERT INTO siui_data_drug_diagnoses(import_id,drug_code,icd10,source_kind)
 SELECT DISTINCT import_id,drug_code,COALESCE(NULLIF(attributes->>'hgIcd10',''),attributes->>'icd10'),source_kind FROM siui_data_drug_terms
 WHERE COALESCE(NULLIF(attributes->>'hgIcd10',''),NULLIF(attributes->>'icd10','')) IS NOT NULL
 UNION
 SELECT DISTINCT d.import_id,d.code,r.attributes->>'icd10','ActSubstICD10' FROM siui_data_records r
 JOIN siui_data_drugs d ON d.import_id=r.import_id AND d.active_substance=siui_data_drug_fold(r.attributes->>'activeSubstance')
 WHERE r.kind='ActSubstICD10' AND NULLIF(r.attributes->>'icd10','') IS NOT NULL;
 ANALYZE siui_data_drug_diagnoses;`)
	return e
}
