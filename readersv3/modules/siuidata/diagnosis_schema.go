package siuidata

import (
	"context"
	"github.com/jackc/pgx/v5"
)

const diagnosisSchema = `
CREATE TABLE IF NOT EXISTS siui_data_diagnosis_nodes (
 kind text NOT NULL CHECK(kind IN ('ICD10','Cim10')), code text NOT NULL, name text NOT NULL,
 names jsonb NOT NULL, normalized text NOT NULL, fingerprint text NOT NULL,
 parent_code text NOT NULL DEFAULT '', types text[] NOT NULL, PRIMARY KEY(kind,code)
);
CREATE INDEX IF NOT EXISTS siui_diag_node_search ON siui_data_diagnosis_nodes USING gin(normalized gin_trgm_ops);
CREATE INDEX IF NOT EXISTS siui_diag_node_parent ON siui_data_diagnosis_nodes(kind,parent_code);
CREATE INDEX IF NOT EXISTS siui_diag_node_nearest ON siui_data_diagnosis_nodes USING gist(normalized gist_trgm_ops) WHERE kind='Cim10';
CREATE INDEX IF NOT EXISTS siui_diag_drug_icd ON siui_data_drug_terms(import_id,(COALESCE(attributes->>'hgIcd10',attributes->>'icd10')),drug_code);
CREATE TABLE IF NOT EXISTS siui_data_diagnosis_links (
 icd10 text NOT NULL, cim10 text NOT NULL, confidence numeric NOT NULL CHECK(confidence>=0 AND confidence<=1),
 relation text NOT NULL CHECK(relation IN ('equivalent','cim_narrower','cim_broader','related')),
 status text NOT NULL CHECK(status IN ('suggested','confirmed','rejected')),
 source text NOT NULL CHECK(source IN ('lexical','ai','manual')), rationale text NOT NULL,
 model text NOT NULL DEFAULT '', prompt_version text NOT NULL DEFAULT '',
 icd_fingerprint text NOT NULL, cim_fingerprint text NOT NULL,
 revision bigint NOT NULL DEFAULT 1, actor text NOT NULL, updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(icd10,cim10)
);
CREATE INDEX IF NOT EXISTS siui_diag_link_reverse ON siui_data_diagnosis_links(cim10,status,icd10);
CREATE INDEX IF NOT EXISTS siui_diag_link_forward ON siui_data_diagnosis_links(icd10,status,confidence DESC);
CREATE TABLE IF NOT EXISTS siui_data_diagnosis_audit (
 id bigserial PRIMARY KEY, icd10 text NOT NULL, cim10 text NOT NULL, actor text NOT NULL,
 changed_at timestamptz NOT NULL DEFAULT now(), before_value jsonb, after_value jsonb NOT NULL
);
CREATE INDEX IF NOT EXISTS siui_diag_audit_pair ON siui_data_diagnosis_audit(icd10,cim10,id DESC);
CREATE TABLE IF NOT EXISTS siui_data_diagnosis_jobs (
 id uuid PRIMARY KEY, mode text NOT NULL, status text NOT NULL, actor text NOT NULL,
 total integer NOT NULL, processed integer NOT NULL DEFAULT 0, proposed integer NOT NULL DEFAULT 0,
 failed integer NOT NULL DEFAULT 0, input_tokens bigint NOT NULL DEFAULT 0, output_tokens bigint NOT NULL DEFAULT 0,
 cancel_requested boolean NOT NULL DEFAULT false, error text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS siui_data_diagnosis_assessments (
 icd10 text NOT NULL, fingerprint text NOT NULL, mode text NOT NULL, status text NOT NULL,
 target_signature text NOT NULL, model text NOT NULL, PRIMARY KEY(icd10,mode),
 note text NOT NULL, job_id uuid REFERENCES siui_data_diagnosis_jobs(id), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE OR REPLACE VIEW siui_data_current_diagnosis_links AS
 SELECT l.*,i.name AS icd_name,c.name AS cim_name,i.types AS icd_types,c.types AS cim_types
 FROM siui_data_diagnosis_links l
 JOIN siui_data_diagnosis_nodes i ON i.kind='ICD10' AND i.code=l.icd10 AND i.fingerprint=l.icd_fingerprint
 JOIN siui_data_diagnosis_nodes c ON c.kind='Cim10' AND c.code=l.cim10 AND c.fingerprint=l.cim_fingerprint;
INSERT INTO siui_data_schema_version VALUES(10) ON CONFLICT DO NOTHING;
`

// Snapshot labels and provenance transactionally with catalogue publication.
// Links/audits survive replacement, but changed or removed codes are excluded
// from the current view until a human reconfirms against the new fingerprint.
func refreshDiagnosisNodes(ctx context.Context, tx pgx.Tx) error {
	var exists bool
	if e := tx.QueryRow(ctx, `SELECT to_regclass('siui_data_diagnosis_nodes') IS NOT NULL`).Scan(&exists); e != nil || !exists {
		return e
	}
	_, e := tx.Exec(ctx, `CREATE TEMP TABLE siui_diag_nodes ON COMMIT DROP AS
 SELECT e.kind,e.code,min(regexp_replace(COALESCE(c.attributes->>'name',''),',(-1|0),(-1|0),(-1|0),(-1|0),(-1|0),(-1|0|-)?$','')) AS name,
 jsonb_agg(DISTINCT c.attributes->>'name') AS names,
 md5(string_agg(DISTINCT (c.attributes-'validFrom'-'validTo')::text,'|' ORDER BY (c.attributes-'validFrom'-'validTo')::text)) AS fingerprint,
 COALESCE(min(c.attributes->>'parentCode'),'') AS parent_code,array_agg(DISTINCT m.catalogue_type ORDER BY m.catalogue_type) AS types
 FROM siui_data_entities e JOIN siui_data_common_records c ON c.entity_id=e.id JOIN siui_data_memberships m ON m.record_id=c.id
 WHERE e.kind IN ('ICD10','Cim10') GROUP BY e.kind,e.code;
 INSERT INTO siui_data_diagnosis_nodes(kind,code,name,names,normalized,fingerprint,parent_code,types)
 SELECT kind,code,name,names,siui_data_drug_fold(name),fingerprint,parent_code,types FROM siui_diag_nodes
 ON CONFLICT(kind,code) DO UPDATE SET name=excluded.name,names=excluded.names,normalized=excluded.normalized,fingerprint=excluded.fingerprint,parent_code=excluded.parent_code,types=excluded.types;
 DELETE FROM siui_data_diagnosis_nodes n WHERE NOT EXISTS(SELECT 1 FROM siui_diag_nodes s WHERE s.kind=n.kind AND s.code=n.code);
 DROP TABLE siui_diag_nodes;`)
	return e
}
