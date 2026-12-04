package siuidata

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestCatalogueSearchAllFields(t *testing.T) {
	_, s := newTestModule(t, testPostgresSettings(t))
	xml := sickXML("2026-12-01", `<SickLeaveIndemnization code="ALPHA" description="Știință" tariff="1307.49"><Extra external="needle-88"/></SickLeaveIndemnization><SickLeaveIndemnization code="BETA" description="Altceva" needle="nothing"/>`)
	awaitImport(t, s, upload(t, s, "SICK", bytes.NewReader(zipXML(t, "sick.xml", xml))), "ready")
	for _, tc := range []struct {
		q    string
		want int
	}{{"ALPHA", 1}, {"1307.49", 1}, {"stiinta", 1}, {"needle", 1}, {"1307.49 needle-88", 1}, {"1307.49 BETA", 0}, {"%", 0}, {"_", 0}, {"1", 1}} {
		status, data := apiCall(t, s, "GET", prefix+"nomenclatures/SickLeaveIndemnization?type=SICK&q="+url.QueryEscape(tc.q), "", nil)
		var result struct {
			Total int `json:"totalCount"`
		}
		if e := json.Unmarshal(data, &result); e != nil || status != 200 || result.Total != tc.want {
			t.Fatalf("q=%q: %d %s %v", tc.q, status, data, e)
		}
	}
	for _, tc := range []struct {
		query string
		want  int
	}{{"q[]=ALPHA&q[]=BETA", 2}, {"qAll[]=ALPHA&qAll[]=1307.49", 1}, {"q=1307.49&name=Altceva", 0}} {
		status, data := apiCall(t, s, "GET", prefix+"nomenclatures/SickLeaveIndemnization?type=SICK&"+tc.query, "", nil)
		var result struct {
			Total int `json:"totalCount"`
		}
		json.Unmarshal(data, &result)
		if status != 200 || result.Total != tc.want {
			t.Fatalf("%s: %d %s", tc.query, status, data)
		}
	}
	status, data := apiCall(t, s, "GET", prefix+"nomenclatures/SickLeaveIndemnization?type=SICK&q="+url.QueryEscape(strings.Repeat("word ", 9)), "", nil)
	if status != 400 {
		t.Fatalf("unbounded query: %d %s", status, data)
	}
}

func TestCatalogueSearchRestoreSearchPath(t *testing.T) {
	m, _ := newTestModule(t, testPostgresSettings(t))
	ctx := context.Background()
	db, e := m.database(ctx)
	if e != nil {
		t.Fatal(e)
	}
	tx, e := db.Begin(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, `SET LOCAL search_path=''`); e != nil {
		t.Fatal(e)
	}
	var value string
	if e = tx.QueryRow(ctx, `SELECT public.siui_data_catalogue_text('{"name":"Știință"}'::jsonb)`).Scan(&value); e != nil || !strings.Contains(value, "stiinta") {
		t.Fatalf("dump restore context: %q %v", value, e)
	}
}
