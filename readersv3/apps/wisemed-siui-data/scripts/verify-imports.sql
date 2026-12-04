\set ON_ERROR_STOP on
-- Run after import/restore using psql against the target database.
SELECT a.catalogue_type, i.source_date, i.source_dates, i.as_of,
       i.record_count, i.service_count, i.drug_count, i.physician_count,
       (SELECT sum(m.occurrences) FROM siui_data_memberships m WHERE m.catalogue_type=a.catalogue_type) AS membership_occurrences
FROM siui_data_active a JOIN siui_data_imports i ON i.id=a.import_id ORDER BY a.catalogue_type;

DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM siui_data_common_records c WHERE NOT EXISTS(SELECT 1 FROM siui_data_memberships m WHERE m.record_id=c.id)) THEN RAISE EXCEPTION 'Orphan common variants'; END IF;
 IF EXISTS(SELECT 1 FROM siui_data_entities e WHERE NOT EXISTS(SELECT 1 FROM siui_data_common_records c WHERE c.entity_id=e.id)) THEN RAISE EXCEPTION 'Orphan identities'; END IF;
 IF EXISTS(SELECT 1 FROM siui_data_memberships m WHERE NOT EXISTS(SELECT 1 FROM siui_data_active a WHERE a.catalogue_type=m.catalogue_type AND a.import_id=m.import_id)) THEN RAISE EXCEPTION 'Membership does not refer to current category version'; END IF;
 IF EXISTS(SELECT 1 FROM siui_data_active a JOIN siui_data_imports i ON i.id=a.import_id WHERE i.record_count<>(SELECT count(*) FROM siui_data_records r WHERE r.import_id=i.id)) THEN RAISE EXCEPTION 'Raw record count mismatch'; END IF;
 IF EXISTS(SELECT 1 FROM siui_data_active a JOIN siui_data_imports i ON i.id=a.import_id WHERE i.record_count<>COALESCE((SELECT sum(m.occurrences) FROM siui_data_memberships m WHERE m.catalogue_type=a.catalogue_type),0)) THEN RAISE EXCEPTION 'Membership count mismatch'; END IF;
END $$;

SELECT e.kind,count(DISTINCT e.id) AS identities,count(*) AS variants
FROM siui_data_entities e JOIN siui_data_common_records c ON c.entity_id=e.id GROUP BY e.kind ORDER BY e.kind;

DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM information_schema.columns WHERE table_name IN ('siui_data_records','siui_data_common_records') AND column_name IN ('valid_from','valid_to','active')) THEN RAISE EXCEPTION 'Historical validity columns remain'; END IF;
 IF EXISTS(SELECT 1 FROM siui_data_records WHERE jsonb_path_exists(payload,'$.**.validFrom') OR jsonb_path_exists(payload,'$.**.validTo')) THEN RAISE EXCEPTION 'Validity fields remain in raw records'; END IF;
 IF EXISTS(SELECT 1 FROM siui_data_common_records WHERE jsonb_path_exists(payload,'$.**.validFrom') OR jsonb_path_exists(payload,'$.**.validTo')) THEN RAISE EXCEPTION 'Validity fields remain in union'; END IF;
 IF EXISTS(SELECT 1 FROM siui_data_records r WHERE NOT EXISTS(SELECT 1 FROM siui_data_active a WHERE a.import_id=r.import_id)) THEN RAISE EXCEPTION 'Historical raw records remain'; END IF;
END $$;


-- Schema 11: current diagnosis projection and explicit medicine edges.
DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM siui_data_drug_diagnoses e WHERE NOT EXISTS(SELECT 1 FROM siui_data_drugs d WHERE d.import_id=e.import_id AND d.code=e.drug_code)) THEN RAISE EXCEPTION 'Orphan diagnosis medicine edge'; END IF;
 IF EXISTS(SELECT 1 FROM siui_data_drug_diagnoses e WHERE NOT EXISTS(SELECT 1 FROM siui_data_active a WHERE a.import_id=e.import_id)) THEN RAISE EXCEPTION 'Historical diagnosis medicine edge'; END IF;
 IF EXISTS(SELECT 1 FROM siui_data_diagnosis_nodes n WHERE NOT EXISTS(SELECT 1 FROM siui_data_entities e WHERE e.kind=n.kind AND e.code=n.code)) THEN RAISE EXCEPTION 'Historical diagnosis node'; END IF;
 IF EXISTS(SELECT 1 FROM siui_data_diagnosis_links l WHERE NOT EXISTS(SELECT 1 FROM siui_data_diagnosis_audit a WHERE a.icd10=l.icd10 AND a.cim10=l.cim10 AND (a.after_value->>'revision')::bigint=l.revision)) THEN RAISE EXCEPTION 'Mapping revision missing audit'; END IF;
END $$;
SELECT kind,count(*) FROM siui_data_diagnosis_nodes GROUP BY kind ORDER BY kind;
SELECT mode,status,count(*) FROM siui_data_diagnosis_assessments GROUP BY mode,status ORDER BY mode,status;
SELECT source,status,count(*) FROM siui_data_diagnosis_links GROUP BY source,status ORDER BY source,status;
