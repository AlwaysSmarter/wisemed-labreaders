package siuidata

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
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
	for _, q := range []string{"skip=1&start=2", "skip=-1", "limit=1001", "unknown=1", "listOptions=0", "listOptions=1&listOptions=2"} {
		status, _ := apiCall(t, s, "GET", prefix+"cldrugs?"+q, "", nil)
		if status != 400 {
			t.Fatalf("accepted %s: %d", q, status)
		}
	}
}
