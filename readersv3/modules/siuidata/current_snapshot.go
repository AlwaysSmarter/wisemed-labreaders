package siuidata

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Only the selected version has physical records. Version metadata and hashes
// survive replacement so replay/older-source protection remains intact.
func purgePreviousData(ctx context.Context, tx pgx.Tx, typ, id string) error {
	for _, table := range []string{"siui_data_services", "siui_data_drugs", "siui_data_physicians", "siui_data_cim10", "siui_data_records"} {
		if _, e := tx.Exec(ctx, `DELETE FROM `+table+` d USING siui_data_imports i WHERE d.import_id=i.id AND i.catalogue_type=$1 AND i.id<>$2::uuid`, typ, id); e != nil {
			return e
		}
	}
	return nil
}

// One-time migration from historical storage to current snapshots. Run with
// old application processes stopped. All work is atomic under the schema lock.
func migrateCurrentSnapshots(ctx context.Context, tx pgx.Tx) error {
	if _, e := tx.Exec(ctx, `SET LOCAL enable_mergejoin=off`); e != nil {
		return e
	}
	loc, e := time.LoadLocation("Europe/Bucharest")
	if e != nil {
		return e
	}
	day := time.Now().In(loc).Format("2006-01-02")
	for key := int32(1); key <= 7; key++ {
		if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1936288117,$1)`, key); e != nil {
			return e
		}
	}
	if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1936288117,100)`); e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, `DELETE FROM siui_data_records r WHERE NOT EXISTS(SELECT 1 FROM siui_data_active a WHERE a.import_id=r.import_id) OR NOT ((valid_from IS NULL OR valid_from<=$1::date) AND (valid_to IS NULL OR valid_to>=$1::date));`, day); e != nil {
		return e
	}
	// This temporary helper also removes expired nested XML records.
	if _, e = tx.Exec(ctx, `CREATE OR REPLACE FUNCTION pg_temp.current_xml(j jsonb, day date) RETURNS jsonb LANGUAGE plpgsql AS $$
 DECLARE a jsonb; out jsonb; k text; v jsonb; child jsonb;
 BEGIN
 IF jsonb_typeof(j)='array' THEN
   out:='[]'; FOR v IN SELECT value FROM jsonb_array_elements(j) LOOP
    child:=pg_temp.current_xml(v,day); IF child IS NOT NULL THEN out:=out||jsonb_build_array(child); END IF;
   END LOOP; RETURN out;
 ELSIF jsonb_typeof(j)='object' THEN
   a:=COALESCE(j->'attributes',j);
   IF NULLIF(a->>'validFrom','')::date>day OR NULLIF(a->>'validTo','')::date<day THEN RETURN NULL; END IF;
   out:='{}'; FOR k,v IN SELECT key,value FROM jsonb_each(j) LOOP
    IF k IN ('validFrom','validTo') THEN CONTINUE; END IF;
    child:=pg_temp.current_xml(v,day); IF child IS NOT NULL THEN out:=out||jsonb_build_object(k,child); END IF;
   END LOOP; RETURN out;
 END IF; RETURN j;
 END $$;
 UPDATE siui_data_records SET attributes=CASE WHEN kind='PhysicianSpeciality' THEN attributes ELSE attributes-'validFrom'-'validTo' END,payload=(payload-'attributes'-'children')||jsonb_build_object('attributes',CASE WHEN kind='PhysicianSpeciality' THEN attributes ELSE attributes-'validFrom'-'validTo' END)||CASE WHEN payload ? 'children' THEN jsonb_build_object('children',pg_temp.current_xml(payload->'children',$1::date)) ELSE '{}'::jsonb END;
 ALTER TABLE siui_data_records DROP COLUMN valid_from, DROP COLUMN valid_to, DROP COLUMN active;
 ALTER TABLE siui_data_common_records DROP COLUMN valid_from, DROP COLUMN valid_to;
 TRUNCATE siui_data_memberships,siui_data_common_records,siui_data_entities,siui_data_drug_terms,siui_data_drugs,siui_data_physician_relations,siui_data_physicians,siui_data_services,siui_data_cim10;
 DROP INDEX IF EXISTS siui_data_entity_unique,siui_data_physician_entity_unique,siui_data_record_relation,siui_data_record_name,siui_data_record_attributes,siui_data_physician_raw,siui_data_drug_raw_relation,siui_data_drug_raw_substance;
 CREATE UNIQUE INDEX siui_data_entity_unique ON siui_data_records(import_id,source,kind,code) WHERE kind IN ('ClinicService','ClinicServiceGroup','Speciality','MedSrvPack','LaboratoriesService');
 CREATE UNIQUE INDEX siui_data_physician_entity_unique ON siui_data_records(import_id,source,kind,code) WHERE source<>'' AND kind IN ('Physician','InsuranceHouse','InsuranceHouseType');
 CREATE INDEX siui_data_record_relation ON siui_data_records(import_id,kind,(attributes->>'service'),(attributes->>'serviceGroup'));
 CREATE INDEX siui_data_record_name ON siui_data_records USING gin(name_normalized gin_trgm_ops);
 CREATE INDEX siui_data_record_attributes ON siui_data_records USING gin(attributes jsonb_path_ops);
 CREATE INDEX siui_data_physician_raw ON siui_data_records(import_id,source,kind,code);
 CREATE INDEX siui_data_drug_raw_relation ON siui_data_records(import_id,kind,(attributes->>'drug')) WHERE kind='CopaymentListDrug';
 CREATE INDEX siui_data_drug_raw_substance ON siui_data_records(import_id,kind,(attributes->>'activeSubstance')) WHERE kind IN ('ActSubstICD10','CopaymentListProtocolTherapeutic');
 ANALYZE siui_data_records;`, pgx.QueryExecModeSimpleProtocol, day); e != nil {
		return e
	}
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
		services, e := buildServices(ctx, tx, v.id, v.typ)
		if e != nil {
			return fmt.Errorf("%s services: %w", v.typ, e)
		}
		drugs, e := buildDrugs(ctx, tx, v.id, v.typ)
		if e != nil {
			return fmt.Errorf("%s drugs: %w", v.typ, e)
		}
		if _, e = tx.Exec(ctx, `DROP TABLE IF EXISTS siui_drug_entities,siui_drug_atc_paths,siui_drug_links,siui_drug_matches`); e != nil {
			return e
		}
		physicians, e := buildPhysicians(ctx, tx, v.id)
		if e != nil {
			return fmt.Errorf("%s physicians: %w", v.typ, e)
		}
		if e = buildCim10(ctx, tx, v.id); e != nil {
			return e
		}
		if e = refreshUnion(ctx, tx, v.id, v.typ); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `UPDATE siui_data_imports SET as_of=$2,record_count=(SELECT count(*) FROM siui_data_records WHERE import_id=$1),service_count=$3,drug_count=$4,physician_count=$5,drug_projection_version=1,statistics=(SELECT COALESCE(jsonb_object_agg(kind,counts),'{}') FROM (SELECT kind,jsonb_build_object('total',count(*),'active',count(*)) counts FROM siui_data_records WHERE import_id=$1 GROUP BY kind) c) WHERE id=$1`, v.id, day, services, drugs, physicians); e != nil {
			return e
		}
	}
	_, e = tx.Exec(ctx, `ANALYZE; INSERT INTO siui_data_schema_version VALUES(8);`)
	return e
}
