package siuidata

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"net/http"
)

// Identities are shared by all categories. Full source variants are immutable;
// membership alone is replaced on publication. History remains in imports/records.
const unionSchema = `
ALTER TABLE siui_data_imports DROP CONSTRAINT IF EXISTS siui_data_imports_catalogue_type_check;
ALTER TABLE siui_data_imports ADD CONSTRAINT siui_data_imports_catalogue_type_check CHECK(catalogue_type IN ('CLIN','PARA','SPT','SICK','MED','PHM','PHYS'));
CREATE INDEX IF NOT EXISTS siui_data_import_freshness ON siui_data_imports(catalogue_type,source_date DESC) WHERE status='ready';
CREATE INDEX IF NOT EXISTS siui_data_import_hash ON siui_data_imports(catalogue_type,source_sha256) WHERE status='ready';
CREATE TABLE IF NOT EXISTS siui_data_entities (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 kind text NOT NULL, source text NOT NULL, identity_key text NOT NULL, code text NOT NULL,
 UNIQUE(kind,source,identity_key)
);
CREATE INDEX IF NOT EXISTS siui_data_entities_code ON siui_data_entities(kind,code);
CREATE TABLE IF NOT EXISTS siui_data_common_records (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 entity_id bigint NOT NULL REFERENCES siui_data_entities(id),
 content_hash bytea NOT NULL UNIQUE,
 container text NOT NULL, name_normalized text NOT NULL,
 attributes jsonb NOT NULL, payload jsonb NOT NULL, valid_from date, valid_to date
);
CREATE INDEX IF NOT EXISTS siui_data_common_entity ON siui_data_common_records(entity_id,id);
CREATE INDEX IF NOT EXISTS siui_data_common_name ON siui_data_common_records USING gin(name_normalized gin_trgm_ops);
CREATE INDEX IF NOT EXISTS siui_data_common_attrs ON siui_data_common_records USING gin(attributes jsonb_path_ops);
CREATE TABLE IF NOT EXISTS siui_data_memberships (
 catalogue_type text NOT NULL, record_id bigint NOT NULL REFERENCES siui_data_common_records(id),
 import_id uuid NOT NULL REFERENCES siui_data_imports(id), occurrences bigint NOT NULL CHECK(occurrences>0),
 PRIMARY KEY(catalogue_type,record_id)
);
CREATE INDEX IF NOT EXISTS siui_data_memberships_record ON siui_data_memberships(record_id,catalogue_type);
CREATE INDEX IF NOT EXISTS siui_data_memberships_import ON siui_data_memberships(import_id);
CREATE TABLE IF NOT EXISTS siui_data_reference_rules (
 kind text NOT NULL, attribute text NOT NULL, target_kind text NOT NULL,
 PRIMARY KEY(kind,attribute)
);
INSERT INTO siui_data_reference_rules VALUES
 ('District','country','Country'),('City','district','District'),('City','cityType','CityType'),
 ('Street','city_code','City'),('Street','streetType','Street_Type'),
 ('CnasAgreement','countryCode','Country'),('EuMember','countryCode','Country'),
 ('InsuranceHouse','type','InsuranceHouseType'),
 ('Drug','activeSubstance','ActiveSubstance'),('Drug','concentration','Concentration'),
 ('Drug','pharmaceuticalForm','PharmaceuticalForm'),('Drug','country','Country'),('Drug','atc','ATC'),
 ('CopaymentListDrug','drug','Drug'),('CopaymentListDrug','copaymentListType','CopaymentListType'),
 ('CopaymentListActiveSubst','activeSubstance','ActiveSubstance'),('CopaymentListActiveSubst','copaymentListType','CopaymentListType'),
 ('ActSubstICD10','activeSubstance','ActiveSubstance'),('ActSubstICD10','icd10','ICD10'),
 ('PhysicianSpeciality','stencil','Physician'),('PhysicianSpeciality','specialityCode','Speciality'),
 ('PhysicianSpeciality','insuranceHouse','InsuranceHouse'),
 ('ClinicService','serviceGroup','ClinicServiceGroup'),('ClinSrvGrpSpecialty','serviceGroup','ClinicServiceGroup'),
 ('ClinSrvGrpSpecialty','specialty','Speciality'),('ClinSrvMedPack','service','ClinicService'),('ClinSrvMedPack','medSrvPack','MedSrvPack'),
 ('LabSrvMedPack','service','LaboratoriesService'),('LabSrvMedPack','medSrvPack','MedSrvPack'),
 ('DailySrvMedPack','service','DailyService'),('DailySrvMedPack','medSrvPack','MedSrvPack'),
 ('StomSrvMedPack','service','StomatologyService'),('StomSrvMedPack','medSrvPack','MedSrvPack'),
 ('SickLeaveIndemnization','indemnizationGroup','SickLeaveIndemnizationsGroup'),
 ('HealthDepartment','type','HealthDepartmentType'),('HospitalCase','diagnosticCode','Cim10'),
 ('NHP_DRUG','drug','Drug'),('NHP_DRUG','nhp','NHP') ON CONFLICT DO NOTHING;
INSERT INTO siui_data_schema_version VALUES(6) ON CONFLICT DO NOTHING;
`

func backfillUnion(ctx context.Context, tx pgx.Tx) error {
	rows, e := tx.Query(ctx, `SELECT catalogue_type,import_id::text FROM siui_data_active ORDER BY catalogue_type`)
	if e != nil {
		return e
	}
	type entry struct{ typ, id string }
	var entries []entry
	for rows.Next() {
		var v entry
		if e = rows.Scan(&v.typ, &v.id); e != nil {
			rows.Close()
			return e
		}
		entries = append(entries, v)
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return e
	}
	for _, v := range entries {
		if e = refreshUnion(ctx, tx, v.id, v.typ); e != nil {
			return e
		}
	}
	return nil
}

func refreshUnion(ctx context.Context, tx pgx.Tx, id, typ string) error {
	// Serializes only publication across categories, preventing orphan cleanup from
	// racing another publisher; category locks cover the entire import separately.
	_, e := tx.Exec(ctx, `CREATE TEMP TABLE siui_union_stage ON COMMIT DROP AS
 SELECT r.ordinal,r.kind,r.code,CASE WHEN kind IN ('Physician','PhysicianSpeciality') THEN COALESCE(NULLIF(source,''),'CNAS') ELSE '' END AS entity_source,
 CASE WHEN code<>'' THEN 'code:'||code ELSE 'relation:'||encode(sha256(convert_to((attributes-'validFrom'-'validTo')::text,'UTF8')),'hex') END AS identity_key,
 sha256(convert_to(jsonb_build_array(kind,container,CASE WHEN kind IN ('Physician','PhysicianSpeciality') THEN COALESCE(NULLIF(source,''),'CNAS') ELSE '' END,payload)::text,'UTF8')) AS content_hash
 FROM siui_data_records r WHERE import_id=$1;
 `, id)
	if e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, `CREATE INDEX ON siui_union_stage(kind,entity_source,identity_key); CREATE INDEX ON siui_union_stage(content_hash,ordinal); ANALYZE siui_union_stage;`); e != nil {
		return e
	}
	if _, e := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1936288117,100)`); e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `INSERT INTO siui_data_entities(kind,source,identity_key,code)
 SELECT DISTINCT kind,entity_source,identity_key,code FROM siui_union_stage ORDER BY kind,entity_source,identity_key
 ON CONFLICT(kind,source,identity_key) DO NOTHING;`)
	if e != nil {
		return e
	}

	// A new/empty union has no useful planner statistics yet. Bulk publication
	// must not choose quadratic nested-loop plans against freshly filled tables.
	var nestedLoop string
	if e = tx.QueryRow(ctx, `SHOW enable_nestloop`).Scan(&nestedLoop); e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, `SET LOCAL enable_nestloop=off; ANALYZE siui_data_entities;`); e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `INSERT INTO siui_data_common_records(entity_id,content_hash,container,name_normalized,attributes,payload)
 SELECT e.id,s.content_hash,r.container,r.name_normalized,r.attributes,r.payload
 FROM (SELECT DISTINCT ON(content_hash) * FROM siui_union_stage ORDER BY content_hash,ordinal) s
 JOIN siui_data_entities e ON e.kind=s.kind AND e.source=s.entity_source AND e.identity_key=s.identity_key
 JOIN siui_data_records r ON r.import_id=$1 AND r.ordinal=s.ordinal
 WHERE NOT EXISTS(SELECT 1 FROM siui_data_common_records existing WHERE existing.content_hash=s.content_hash)
 ON CONFLICT(content_hash) DO NOTHING`, id)
	if e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, `DELETE FROM siui_data_memberships WHERE catalogue_type=$1`, typ); e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `INSERT INTO siui_data_memberships(catalogue_type,record_id,import_id,occurrences)
 SELECT $2,c.id,$1,count(*) FROM siui_union_stage s JOIN siui_data_common_records c ON c.content_hash=s.content_hash GROUP BY c.id ORDER BY c.id`, id, typ)
	if e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `DELETE FROM siui_data_common_records c WHERE NOT EXISTS(SELECT 1 FROM siui_data_memberships m WHERE m.record_id=c.id);
 DELETE FROM siui_data_entities e WHERE NOT EXISTS(SELECT 1 FROM siui_data_common_records c WHERE c.entity_id=e.id);
 DROP TABLE siui_union_stage;`)
	if e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `SELECT set_config('enable_nestloop',$1,true)`, nestedLoop)
	if e != nil {
		return e
	}
	return refreshDiagnosisNodes(ctx, tx)
}

// All entry points converge here, under the category advisory lock and before
// COPY. Dates come from the actual XML, never upload timestamps. Even a changed
// ZIP encoding cannot reimport the same dated snapshot.
func importFreshness(ctx context.Context, tx pgx.Tx, id, typ string, members []xmlMember) (bool, error) {
	var declared *string
	var hash string
	if e := tx.QueryRow(ctx, `SELECT source_date::text,source_sha256 FROM siui_data_imports WHERE id=$1`, id).Scan(&declared, &hash); e != nil {
		return false, e
	}
	day := ""
	dates := map[string]string{}
	for _, member := range members {
		if t, _ := sourceFilename(member.Name); t != "" && t != typ && !(typ == "PHYS" && physicianSource(member.Name) != "") {
			return false, errors.New("XML member does not match selected category")
		}
		r, e := member.Open()
		if e != nil {
			return false, e
		}
		d, e := xmlIssueDate(r)
		r.Close()
		if e != nil {
			return false, e
		}
		if d == "" && declared != nil {
			d = *declared
		}
		if d == "" {
			return false, errors.New("catalogue issueDate or dated CNAS filename required for version ordering")
		}
		if day != "" && day != d && typ != "PHYS" {
			return false, errors.New("XML files have different issue dates")
		}
		if typ == "PHYS" {
			source := physicianSource(member.Name)
			if source == "" || dates[source] != "" {
				return false, errors.New("invalid physician archive member")
			}
			dates[source] = d
		}
		if d > day {
			day = d
		}
	}
	if declared != nil && *declared != day && typ != "PHYS" {
		return false, errors.New("filename date does not match XML issueDate")
	}
	if declared == nil {
		declared = &day
	}
	var outdated bool
	if typ == "PHYS" {
		if dates["CNAS"] == "" || dates["OPSNAJ"] == "" {
			return false, errors.New("PHYS requires CNAS and OPSNAJ")
		}
		var previous map[string]string
		if e := tx.QueryRow(ctx, `SELECT COALESCE((SELECT i.source_dates FROM siui_data_active a JOIN siui_data_imports i ON i.id=a.import_id WHERE a.catalogue_type='PHYS'),'{}'::jsonb)`).Scan(&previous); e != nil {
			return false, e
		}
		newer := false
		for source, day := range dates {
			if previous[source] != "" && day < previous[source] {
				return false, errors.New("physician source older than active version")
			}
			if day > previous[source] {
				newer = true
			}
		}
		if !newer {
			// Permit an equal-date replay once when an older importer discarded
			// contract validity. Older source dates are still rejected above.
			var missingValidity bool
			if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM siui_data_records r JOIN siui_data_active a ON a.import_id=r.import_id WHERE a.catalogue_type='PHYS' AND r.kind='PhysicianSpeciality' AND NOT (r.attributes ? 'validFrom'))`).Scan(&missingValidity); e != nil {
				return false, e
			}
			if missingValidity {
				return false, nil
			}
		}
		if !newer {
			_, e := tx.Exec(ctx, `UPDATE siui_data_imports SET status='unchanged',finished_at=now() WHERE id=$1`, id)
			return true, e
		}
		return false, nil
	}
	if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM siui_data_imports WHERE catalogue_type=$1 AND status='ready' AND id<>$2 AND (source_date >= $3::date OR (source_sha256<>'' AND source_sha256=$4)))`, typ, id, *declared, hash).Scan(&outdated); e != nil {
		return false, e
	}
	if outdated {
		_, e := tx.Exec(ctx, `UPDATE siui_data_imports SET status='unchanged',source_date=$2,finished_at=now(),error='source already imported or older than published version' WHERE id=$1`, id, *declared)
		return true, e
	}
	_, e := tx.Exec(ctx, `UPDATE siui_data_imports SET source_date=$2 WHERE id=$1`, id, *declared)
	return false, e
}

func (m *Module) superadminBrowser(r *http.Request) bool {
	if !m.internalBrowser(r) {
		return false
	}
	g, ok := m.guard.(interface{ SessionSuperadmin(*http.Request) bool })
	return ok && g.SessionSuperadmin(r)
}

const unionQuerySchema = `
CREATE INDEX IF NOT EXISTS siui_data_entities_kind_id ON siui_data_entities(kind,id);
INSERT INTO siui_data_schema_version VALUES(7) ON CONFLICT DO NOTHING;
`
