package siuidata

import (
	"context"
	"encoding/json"
	"strings"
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
	check("cim10Code=A00&q=%2BAlt", "2")
	check("cim10Code=A00&q=%2B", "1", "2")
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
		scope := "type=ALL&"
		if strings.Contains(query, "type=") {
			scope = ""
		}
		status, data := apiCall(t, s, "GET", prefix+"diagnoses/cim10?"+scope+query, "", nil)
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
	check("icd10Code=1&q=Alt")
	check("icd10Code=1&q=Holera", "1_1_A00")
	check("icd10Code=999")
	check("icd10Code=1&q=%20%2B%20Alt", "1_2_A01")
	check("q=%2BAlt", "1_2_A01")
	check("icd10Code=1&q=%2B", "1_1_A00", "1_2_A01")
	check("icd10Code=1&q=%2BHolera", "1_1_A00")
	check("icd10Code=1&q=%2BAlt", "1_2_A01")
	check("icd10Code=999&q=%2B", "1_2_A01")
	check("icd10Code=1&q=*Alt", "1_2_A01")
	check("icd10Code=999&q=*Holera", "1_1_A00")
	check("icd10Code=1&q=*", "1_1_A00", "1_2_A01")
	check("icd10Code=1&q=%20*%20Alt", "1_2_A01")
	check("icd10Code=1&relation=equivalent&q=%2B", "1_2_A01")
	check("q=*Alt", "1_2_A01")
	check("icd10Code=1&q=%2Bmissing")
	check("icd10Code=1&code=1_2_A01&q=%2B", "1_2_A01")
	check("icd10Code=1&type=SPT&q=%2B")
	// A link to another ICD10 must exclude the code, regardless of status or freshness.
	_, err = db.Exec(ctx, `INSERT INTO siui_data_diagnosis_nodes(kind,code,name,names,normalized,fingerprint,types)
 VALUES ('ICD10','2','Other','[]','other','j',ARRAY['CLIN']);`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = importDiagnosisLinks(ctx, db, []diagnosisImportPair{{"A01", "2"}}, diagnosisImportReport{}, "tester")
	if err != nil {
		t.Fatal(err)
	}
	check("icd10Code=1&q=%2BAlt")
	_, err = db.Exec(ctx, `UPDATE siui_data_diagnosis_links SET status='suggested' WHERE icd10='2'`)
	if err != nil {
		t.Fatal(err)
	}
	check("icd10Code=1&q=%2BAlt")
	_, err = db.Exec(ctx, `UPDATE siui_data_diagnosis_links SET cim_fingerprint='old' WHERE icd10='2'`)
	if err != nil {
		t.Fatal(err)
	}
	check("icd10Code=1&q=%2BAlt")
	_, err = db.Exec(ctx, `DELETE FROM siui_data_diagnosis_links WHERE icd10='2'`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, `UPDATE siui_data_diagnosis_links SET status='rejected'`)
	if err != nil {
		t.Fatal(err)
	}
	check("icd10Code=1&q=%2B", "1_2_A01")
	check("icd10Code=1&q=*", "1_1_A00", "1_2_A01")
	// Without mappings, only explicit + or * modes include CIM10 results.
	_, err = db.Exec(ctx, `DELETE FROM siui_data_diagnosis_links`)
	if err != nil {
		t.Fatal(err)
	}
	check("icd10Code=1&q=%2B", "1_1_A00", "1_2_A01")
	check("icd10Code=1&q=%2BAlt", "1_2_A01")
	check("icd10Code=1&q=%2BHolera", "1_1_A00")
	check("icd10Code=1&q=Holera")
	check("icd10Code=1")
}

func TestDiagnosisPrefixOrderingAndPagination(t *testing.T) {
	m, s := newTestModule(t, testPostgresSettings(t))
	ctx := context.Background()
	db, err := m.database(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, `INSERT INTO siui_data_diagnosis_nodes(kind,code,name,names,normalized,fingerprint,types) VALUES
 ('ICD10','9','Cap asociat','[]','cap asociat','i',ARRAY['CLIN']),
 ('ICD10','0','Cap nealocat','[]','cap nealocat','u',ARRAY['CLIN']),
 ('ICD10','2','Cap alt context','[]','cap alt context','j',ARRAY['CLIN']),
 ('Cim10','9_1_A00','Cap asociat','[]','cap asociat','c',ARRAY['CLIN']),
 ('Cim10','0_1_A01','Cap nealocat','[]','cap nealocat','v',ARRAY['CLIN']),
 ('Cim10','2_1_A02','Cap alt context','[]','cap alt context','d',ARRAY['CLIN']);`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = importDiagnosisLinks(ctx, db, []diagnosisImportPair{{"A00", "9"}, {"A02", "2"}}, diagnosisImportReport{}, "tester")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ route, context, linked, unmapped, other string }{
		{"cim10", "icd10Code=9", "9_1_A00", "0_1_A01", "2_1_A02"},
		{"icd10", "cim10Code=A00", "9", "0", "2"},
	} {
		t.Run(tc.route, func(t *testing.T) {
			check := func(query string, total int, want ...string) {
				t.Helper()
				status, data := apiCall(t, s, "GET", prefix+"diagnoses/"+tc.route+"?type=CLIN&"+tc.context+"&"+query, "", nil)
				var result struct {
					Rows []struct {
						Code string `json:"code"`
					} `json:"rows"`
					Total int `json:"totalCount"`
				}
				if err := json.Unmarshal(data, &result); err != nil || status != 200 {
					t.Fatalf("%s: %d %s", query, status, data)
				}
				if result.Total != total || len(result.Rows) != len(want) {
					t.Fatalf("%s: %s", query, data)
				}
				for i, code := range want {
					if result.Rows[i].Code != code {
						t.Fatalf("%s: %s", query, data)
					}
				}
			}
			check("q=cap", 1, tc.linked)
			check("q=", 1, tc.linked)
			check("q=%2Bcap", 2, tc.linked, tc.unmapped)
			check("q=%2B", 2, tc.linked, tc.unmapped)
			check("q=%2Bcap&limit=1", 2, tc.linked)
			check("q=%2Bcap&limit=1&start=1", 2, tc.unmapped)
			check("q=%2Bcap&limit=1&start=2", 2)
			check("q=%2Bnealocat", 1, tc.unmapped)
			check("q=%2Babsent", 0)
			check("q=*cap", 3, tc.unmapped, tc.other, tc.linked)
			check("q=%2Bcap&q=*cap", 3, tc.unmapped, tc.other, tc.linked)
			check("q=*cap&q=%2Bcap", 3, tc.unmapped, tc.other, tc.linked)
			check("q=%2Bcap&minConfidence=1&relation=equivalent", 1, tc.unmapped)
			if tc.route == "cim10" {
				check("q=%2Bcap&includeParents=true&limit=1", 2, tc.linked)
			}
		})
	}
}
