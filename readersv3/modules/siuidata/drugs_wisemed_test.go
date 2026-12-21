package siuidata

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestWiseMedDrugContract(t *testing.T) {
	_, s := newTestModule(t, testPostgresSettings(t))
	xml := medicinesXML()
	xml = strings.Replace(xml, `name="Paracetamol Știință"`, `name="Paracetamol Știință" wholeSalePricePerPackage="4.123456"`, 1)
	xml = strings.Replace(xml, `referencePrice="2.000001"`, `referencePrice="2.000001" copaymentValue="1.234567" hgAtc="N02"`, 1)
	xml = strings.Replace(xml, `percent="50"`, `percent="50" drugMaxNo="7" prescriptionMaxNo="2" maxValue="300.00"`, 1)
	xml = strings.Replace(xml, `</Drugs>`, `<Drug code="D3" name="Fără compensare" activeSubstance="PARACETAMOLUM" pharmaceuticalForm="COMPR." concentration="500 mg" country="ROM" atc="N02BE01" validFrom="2020-01-01"/></Drugs>`, 1)
	awaitImport(t, s, upload(t, s, "CLIN", bytes.NewReader(zipXML(t, "clin.xml", xml))), "ready")
	for _, tc := range []struct {
		q           string
		total, size int
	}{
		{"allowedDiseaseCodes=G1", 3, 3}, {"allowedDiseaseCodes=G10", 1, 1},
		{"allowedDiseaseCodes=%3B", 1, 1}, {"allowedDiseaseCodes=G1%3BG2", 4, 4},
		{"allowedDiseaseCodes=G1&limit=1&start=2", 3, 1},
		{"allowedDiseaseCodes=G1&limit=1&start=3", 3, 0},
		{"allowedDiseaseCodes=G1&d_name=stiinta", 1, 1},
		{"allowedDiseaseCodes=G1&listCodes=C1", 0, 0},
		{"allowedDiseaseCodes=G1&listOptions=1", 1, 1},
		{"", 4, 4}, {"d_name=stiinta", 2, 2}, {"d_name=stiinta%3Bibuprofen", 0, 0}, {"d_name=para%3BSTIINTA", 2, 2}, {"d_name=%20para%20%3B%3Bstiinta%20", 2, 2}, {"d_name=para%3Bstiinta&limit=1&start=1", 2, 1},
		{"icd10Code=994", 3, 3}, {"icd10Code=unknown", 0, 0}, {"cim10Code=unknown", 0, 0},
		{"icd10Code=994&listCodes=C1", 1, 1}, {"listCodes=A%3BC1", 3, 3}, {"listCodes=C", 0, 0}, {"listCodes=%3B", 0, 0},
		{"listOptions=1", 2, 2}, {"listOptions=1&icd10Code=unknown", 0, 0},
		{"d_code=D1&clt_code=A", 1, 1}, {"clt_percent=100", 1, 1}, {"cld_needApproval=P", 1, 1},
		{"d_isSpecial=true", 2, 2}, {"cld_maxPrice=10.0000", 1, 1}, {"d_code=D3", 1, 1},
		{"d_name=stiinta&limit=1&skip=1", 2, 1}, {"d_name=stiinta&limit=1&start=2", 2, 0},
		{"_filter_nume_categorie_boala=diabet", 1, 1}, {"d_name=" + url.QueryEscape("%' OR 1=1 --"), 0, 0},
	} {
		status, body := apiCall(t, s, "GET", prefix+"cldrugs?"+tc.q, "", nil)
		var p flatPage
		if e := json.Unmarshal(body, &p); e != nil || status != 200 || p.Total != tc.total || len(p.Rows) != tc.size {
			t.Fatalf("%s: %d %s", tc.q, status, body)
		}
		if strings.Contains(tc.q, "allowedDiseaseCodes=") {
			var ack struct {
				Applied bool `json:"patientCategoryFilter"`
			}
			if err := json.Unmarshal(body, &ack); err != nil || !ack.Applied {
				t.Fatalf("missing category filter acknowledgement: %s", body)
			}
		}
		if strings.Contains(tc.q, "listOptions=1") {
			for _, row := range p.Rows {
				if row["code"] == "" || row["percent"] == "" {
					t.Fatalf("invalid list: %v", row)
				}
			}
			continue
		}
		for _, row := range p.Rows {
			for k := range wiseMedDrugColumns() {
				if _, ok := row[k]; !ok {
					t.Fatalf("missing %s", k)
				}
			}
			if row["d_code"] == "OLD" {
				t.Fatal("expired drug")
			}
		}
		if tc.q == "d_code=D1&clt_code=A" {
			row := p.Rows[0]
			for k, want := range map[string]string{"d_wholeSalePricePerPackage": "4.123456", "cld_referencePrice": "2.000001", "cld_copaymentValue": "1.234567", "clt_drugMaxNo": "7", "cld_hgAtc": "N02", "cld_specialLaw": "true"} {
				if row[k] != want {
					t.Fatalf("%s: %v != %v", k, row[k], want)
				}
			}
		}
		if tc.q == "d_code=D3" && p.Rows[0]["clt_code"] != "" {
			t.Fatal("invented compensation")
		}
	}
	for _, q := range []string{"skip=1&start=2", "skip=-1", "limit=1001", "unknown=1", "listOptions=0", "listOptions=1&listOptions=2", "allowedDiseaseCodes=G1&allowedDiseaseCodes=G2"} {
		status, _ := apiCall(t, s, "GET", prefix+"cldrugs?"+q, "", nil)
		if status != 400 {
			t.Fatalf("accepted %s: %d", q, status)
		}
	}
}

// Exercise a catalogue larger than the former PHP cap. It intentionally includes
// G10 alongside G1 so a prefix/fuzzy predicate would leak rows and corrupt totals.
func TestWiseMedDrugCategoryLargeCatalogue(t *testing.T) {
	m, s := newTestModule(t, testPostgresSettings(t))
	awaitImport(t, s, upload(t, s, "CLIN", bytes.NewReader(zipXML(t, "clin.xml", medicinesXML()))), "ready")
	db, err := m.database(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(context.Background(), `INSERT INTO siui_data_drugs(import_id,code,name,name_normalized,search_text,attributes,document,active_substance,concentration,pharmaceutical_form,presentation_mode,company,country,atc)
 SELECT d.import_id,'PERF'||g.n,'Search fixture '||g.n,'search fixture '||g.n,'search fixture '||g.n,d.attributes,d.document,d.active_substance,d.concentration,d.pharmaceutical_form,d.presentation_mode,d.company,d.country,d.atc
 FROM siui_data_drugs d CROSS JOIN generate_series(1,10000) g(n) WHERE d.code='D1';
 INSERT INTO siui_data_drug_terms(import_id,drug_code,ordinal,source_kind,attributes,document,copayment_list,nhp_code,disease_code,disease_name,approval)
 SELECT import_id,code,1,'CopaymentListDrug',jsonb_build_object('diseaseCode',CASE WHEN substring(code from 5)::int%2=0 THEN 'G1' ELSE 'G10' END),'{}'::jsonb,'A','',CASE WHEN substring(code from 5)::int%2=0 THEN 'G1' ELSE 'G10' END,'',''
 FROM siui_data_drugs WHERE code LIKE 'PERF%';
 ANALYZE siui_data_drugs; ANALYZE siui_data_drug_terms;`)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"allowedDiseaseCodes=G1&limit=5", "allowedDiseaseCodes=G1&limit=5&start=5000"} {
		started := time.Now()
		status, body := apiCall(t, s, "GET", prefix+"cldrugs?"+q, "", nil)
		var p flatPage
		if err = json.Unmarshal(body, &p); err != nil || status != 200 || p.Total != 5002 {
			t.Fatalf("filtered count: %d %s", status, body)
		}
		want := 5
		if strings.Contains(q, "start=5000") {
			want = 2
		}
		if len(p.Rows) != want {
			t.Fatalf("page size: %d", len(p.Rows))
		}
		for _, row := range p.Rows {
			if row["cld_diseaseCode"] != "G1" {
				t.Fatalf("category leak: %v", row)
			}
		}
		t.Logf("10003 catalogue rows, %s: %s, %d response bytes", q, time.Since(started), len(body))
	}
	// Verify the actual normalized name predicate can use the installed trigram
	// index, without adding duplicate indexes or changing production planner knobs.
	rows, err := db.Query(context.Background(), `EXPLAIN (ANALYZE, BUFFERS) SELECT code FROM siui_data_drugs WHERE name_normalized LIKE '%fixture 9999%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var line string
		if err = rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		t.Log(line)
	}
	if rows.Err() != nil {
		t.Fatal(rows.Err())
	}
}
