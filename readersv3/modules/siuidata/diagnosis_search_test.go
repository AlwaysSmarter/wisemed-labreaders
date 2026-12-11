package siuidata

import (
	"context"
	"encoding/json"
	"testing"
)

func TestICD10SearchCIMContextAndStar(t *testing.T) {
	m, s := newTestModule(t, testPostgresSettings(t))
	ctx := context.Background()
	db, err := m.database(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, `INSERT INTO siui_data_diagnosis_nodes(kind,code,name,names,normalized,fingerprint,types) VALUES
 ('ICD10','1','Holera','[]','holera','i',ARRAY['CLIN']),
 ('ICD10','2','Alt diagnostic','[]','alt diagnostic','j',ARRAY['CLIN']),
 ('Cim10','1_1_A00','Holera','[]','holera','c',ARRAY['CLIN']);`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = importDiagnosisLinks(ctx, db, []diagnosisImportPair{{"A00", "1"}}, diagnosisImportReport{}, "tester")
	if err != nil {
		t.Fatal(err)
	}
	check := func(query string, want ...string) {
		t.Helper()
		status, data := apiCall(t, s, "GET", prefix+"diagnoses/icd10?type=ALL&"+query, "", nil)
		var result struct {
			Rows []struct {
				Code string `json:"code"`
			} `json:"rows"`
			Total int `json:"totalCount"`
		}
		if err := json.Unmarshal(data, &result); err != nil || status != 200 {
			t.Fatalf("%s: %d %s", query, status, data)
		}
		if result.Total != len(want) || len(result.Rows) != len(want) {
			t.Fatalf("%s: %s", query, data)
		}
		for i, code := range want {
			if result.Rows[i].Code != code {
				t.Fatalf("%s: %s", query, data)
			}
		}
	}
	check("cim10Code=1_1_A00", "1")
	check("cim10Code=A00&q=Holera", "1")
	check("cim10Code=A00&q=Alt")
	check("cim10Code=A99")
	check("cim10Code=A00&q=*Alt", "2")
	check("cim10Code=A99&q=*Holera", "1")
	check("cim10Code=A00&q=*", "1", "2")
	check("cim10Code=A00&q=%20*%20Alt", "2")
	check("cim10Code=A00&q=Alt*diag")
	check("cim10Code=A00&relation=equivalent")
	check("q=*Alt", "2")
	_, err = db.Exec(ctx, `UPDATE siui_data_diagnosis_links SET status='rejected'`)
	if err != nil {
		t.Fatal(err)
	}
	check("cim10Code=A00")
	check("cim10Code=A00&q=*", "1", "2")
}

func TestCIM10SearchICDContextAndStar(t *testing.T) {
	m, s := newTestModule(t, testPostgresSettings(t))
	ctx := context.Background()
	db, err := m.database(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, `INSERT INTO siui_data_diagnosis_nodes(kind,code,name,names,normalized,fingerprint,types) VALUES
 ('ICD10','1','Holera','[]','holera','i',ARRAY['CLIN']),
 ('Cim10','1_1_A00','Holera','[]','holera','c',ARRAY['CLIN']),
 ('Cim10','1_2_A01','Alt diagnostic','[]','alt diagnostic','d',ARRAY['CLIN']);`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = importDiagnosisLinks(ctx, db, []diagnosisImportPair{{"A00", "1"}}, diagnosisImportReport{}, "tester")
	if err != nil {
		t.Fatal(err)
	}
	check := func(query string, want ...string) {
		t.Helper()
		status, data := apiCall(t, s, "GET", prefix+"diagnoses/cim10?type=ALL&"+query, "", nil)
		var result struct {
			Rows []struct {
				Code string `json:"code"`
			} `json:"rows"`
			Total int `json:"totalCount"`
		}
		if err := json.Unmarshal(data, &result); err != nil || status != 200 {
			t.Fatalf("%s: %d %s", query, status, data)
		}
		if result.Total != len(want) || len(result.Rows) != len(want) {
			t.Fatalf("%s: %s", query, data)
		}
		for i, code := range want {
			if result.Rows[i].Code != code {
				t.Fatalf("%s: %s", query, data)
			}
		}
	}
	check("icd10Code=1", "1_1_A00")
	check("icd10Code=1&q=Holera", "1_1_A00")
	check("icd10Code=1&q=Alt")
	check("icd10Code=999")
	check("icd10Code=1&q=*Alt", "1_2_A01")
	check("icd10Code=999&q=*Holera", "1_1_A00")
	check("icd10Code=1&q=*", "1_1_A00", "1_2_A01")
	check("icd10Code=1&q=%20*%20Alt", "1_2_A01")
	check("icd10Code=1&relation=equivalent")
	check("q=*Alt", "1_2_A01")
	_, err = db.Exec(ctx, `UPDATE siui_data_diagnosis_links SET status='rejected'`)
	if err != nil {
		t.Fatal(err)
	}
	check("icd10Code=1")
	check("icd10Code=1&q=*", "1_1_A00", "1_2_A01")
}
