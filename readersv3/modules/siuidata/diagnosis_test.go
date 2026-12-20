package siuidata

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func diagnosisAdminCall(t *testing.T, s *httptest.Server, method, path string, v any) (int, []byte) {
	t.Helper()
	b, _ := json.Marshal(v)
	r, _ := http.NewRequest(method, s.URL+path, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-SIUI-Internal", "1")
	res, e := s.Client().Do(r)
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, data
}
func TestDiagnosisMappingReviewAndContext(t *testing.T) {
	m, s := newTestModule(t, testPostgresSettings(t))
	ctx := context.Background()
	xml := strings.Replace(medicinesXML(), "</Catalogues>", `<Cim10s><Cim10 code="4_70_E11.9" name="Diabet tip doi" entityLevel="2"/><Cim10 code="5_111_F45.1" name="Tulburare somatoforma" entityLevel="2"/></Cim10s></Catalogues>`, 1)
	xml = strings.ReplaceAll(xml, `"D2"`, `"A0"`)
	xml = strings.Replace(xml, "</ICD10S>", `<ICD10 code="995" name="Alt diagnostic" validFrom="2020-01-01"/></ICD10S>`, 1)
	xml = strings.Replace(xml, "</ActSubstICD10S>", `<ActSubstICD10 activeSubstance="PARACETAMOLUM" icd10="995" validFrom="2020-01-01"/></ActSubstICD10S>`, 1)
	xml = strings.Replace(xml, "</CopaymentListDrugs>", `<CopaymentListDrug drug="D1" copaymentListType="A" hgIcd10="995" maxPrice="45" validFrom="2020-01-01"/></CopaymentListDrugs>`, 1)
	awaitImport(t, s, upload(t, s, "CLIN", bytes.NewReader(zipXML(t, "clin.xml", xml))), "ready")
	m.workWG.Wait()
	db, e := m.database(ctx)
	if e != nil {
		t.Fatal(e)
	}
	status, data := diagnosisAdminCall(t, s, "POST", "/siui-data-diagnoses/jobs", diagnosisJobRequest{Mode: "lexical", Limit: 2000})
	if status != 202 {
		t.Fatalf("job: %d %s", status, data)
	}
	m.workWG.Wait()
	var l diagnosisLink
	l.ICD10 = "994"
	l.CIM10 = "4_70_E11.9"
	l.Confidence = .95
	l.Relation = "equivalent"
	l.Rationale = "Denumire identică, verificată în fixture"
	l.Status = "confirmed"
	if e = db.QueryRow(ctx, `SELECT revision FROM siui_data_diagnosis_links WHERE icd10=$1 AND cim10=$2`, l.ICD10, l.CIM10).Scan(&l.Revision); e != nil {
		t.Fatal(e)
	}
	check := func(path string, want int) {
		t.Helper()
		status, data := apiCall(t, s, "GET", prefix+path, "", nil)
		var d struct {
			Total int `json:"totalCount"`
		}
		json.Unmarshal(data, &d)
		if status != 200 || d.Total != want {
			t.Fatalf("%s: %d %s", path, status, data)
		}
	}
	check("diagnoses/cim10?type=CLIN&icd10Code=994", 0)
	check("cldrugs?type=CLIN&cim10Code=4_70_E11.9", 0)
	check("diagnoses/cim10?type=CLIN&icd10Code=994&mappingStatus=suggested", 1)
	status, data = diagnosisAdminCall(t, s, "PUT", "/siui-data-diagnoses/review", l)
	if status != 200 {
		t.Fatalf("review: %d %s", status, data)
	}
	check("diagnoses/cim10?type=CLIN&icd10Code=994", 1)
	check("diagnoses/cim10?type=CLIN&icd10Code=994&minConfidence=0.99", 0)
	check("diagnoses/cim10?type=CLIN&q=Diabet+doi", 1)
	check("diagnoses/cim10?type=CLIN&q[]=Diabet&q[]=somatoforma", 2)
	check("diagnoses/icd10?type=CLIN&cim10Code=4_70_E11.9", 1)
	check("diagnoses/cim10?type=SPT&icd10Code=994", 0)
	check("drugs?type=CLIN&cim10Code=4_70_E11.9", 2)
	check("cldrugs?type=CLIN&cim10Code=4_70_E11.9", 2)
	check("cldrugs?type=CLIN&icd10Code=994", 2)
	check("cldrugs?type=CLIN&cim10Code=5_111_F45.1", 0)
	check("cldrugs?type=CLIN&icd10Code=994&listCodes=C1", 1)
	check("drugs?type=CLIN&icd10Code=994", 2)
	check("drug-relations?type=CLIN&icd10Code=994", 7)
	check("simple-drugs?type=CLIN&icd10Code=994", 7)
	check("drug-relations?type=CLIN&cim10Code=4_70_E11.9", 7)
	check("drugs?type=CLIN&cim10Code=5_111_F45.1", 1)
	check("drugs?type=CLIN&cim10Code=5_111_F45.1&name=Paracetamol", 0)
	check("drugs?type=CLIN&cim10Code=5_111_F45.1&name=Ibuprofen", 1)
	for start, expected := range []string{"D1", "A0"} {
		status, data := apiCall(t, s, "GET", prefix+fmt.Sprintf("drugs?type=CLIN&icd10Code=994&limit=1&start=%d", start), "", nil)
		var d struct {
			Rows []struct {
				Code  string `json:"code"`
				Match string `json:"diagnosisContextMatch"`
			} `json:"rows"`
		}
		json.Unmarshal(data, &d)
		if status != 200 || len(d.Rows) != 1 || d.Rows[0].Code != expected || (start == 1 && d.Rows[0].Match != "unrestricted") {
			t.Fatalf("context ordering/pagination: %s", data)
		}
	}

	status, _ = diagnosisAdminCall(t, s, "PUT", "/siui-data-diagnoses/review", l)
	if status != 409 {
		t.Fatalf("stale revision accepted: %d", status)
	}
	l.Revision++
	status, data = diagnosisAdminCall(t, s, "DELETE", "/siui-data-diagnoses/review", l)
	if status != 200 {
		t.Fatalf("delete: %d %s", status, data)
	}
	check("drugs?type=CLIN&cim10Code=4_70_E11.9&mappingStatus=all", 1)
	check("cldrugs?type=CLIN&cim10Code=4_70_E11.9", 0)
	status, data = diagnosisAdminCall(t, s, "POST", "/siui-data-diagnoses/jobs", diagnosisJobRequest{Mode: "lexical", Limit: 2000, Force: true})
	if status != 202 {
		t.Fatalf("rerun %d %s", status, data)
	}
	m.workWG.Wait()
	var state string
	db.QueryRow(ctx, `SELECT status FROM siui_data_diagnosis_links WHERE icd10=$1 AND cim10=$2`, l.ICD10, l.CIM10).Scan(&state)
	if state != "rejected" {
		t.Fatal("automation resurrected rejected link")
	}
	l.Revision++
	status, data = diagnosisAdminCall(t, s, "PUT", "/siui-data-diagnoses/review", l)
	if status != 200 {
		t.Fatalf("restore: %d %s", status, data)
	}
	_, e = db.Exec(ctx, `UPDATE siui_data_diagnosis_nodes SET fingerprint='changed' WHERE kind='Cim10' AND code=$1`, l.CIM10)
	if e != nil {
		t.Fatal(e)
	}
	check("diagnoses/cim10?type=CLIN&icd10Code=994", 0)
	check("drugs?type=CLIN&cim10Code=4_70_E11.9", 1)
	status, data = apiCall(t, s, "GET", prefix+"diagnosis-mappings?type=ALL&icd10Code=994", "", nil)
	if status != 200 || !bytes.Contains(data, []byte(`"stale":true`)) {
		t.Fatalf("staleness missing %s", data)
	}
	status, data = diagnosisAdminCall(t, s, "GET", "/siui-data-diagnoses/audit?icd10=994", nil)
	if status != 200 || !bytes.Contains(data, []byte("before_value")) {
		t.Fatalf("audit: %s", data)
	}
	m.guard = fakeGuard{false, false}
	status, _ = diagnosisAdminCall(t, s, "PUT", "/siui-data-diagnoses/review", l)
	if status != 403 {
		t.Fatalf("unauthenticated mutation %d", status)
	}
}
func TestDiagnosisAIValidation(t *testing.T) {
	cfg := defaultSettings()
	cfg.AIAPIKey = "test-secret"
	n := diagnosisNode{Code: "111", Name: "Tumora maligna a bronhiilor si pulmonului", Fingerprint: "i"}
	c := []diagnosisNode{{Code: "2_10_C34.9", Name: "Tumora maligna a bronhiilor", Fingerprint: "c"}}
	for _, tc := range []struct {
		name, content, finish string
		status                int
		wantErr               bool
	}{
		{"valid", `{"matches":[{"code":"2_10_C34.9","confidence":0.9,"relation":"cim_narrower","rationale":"Localizare compatibilă"}],"note":"Necesită revizuire"}`, "stop", 200, false},
		{"invented", `{"matches":[{"code":"5_111_F45.1","confidence":1,"relation":"equivalent","rationale":"Număr identic"}],"note":""}`, "stop", 200, true},
		{"duplicate-agree", `{"matches":[{"code":"2_10_C34.9","confidence":0.9,"relation":"cim_narrower","rationale":"Subset"},{"code":"2_10_C34.9","confidence":0.8,"relation":"cim_narrower","rationale":"Subset"}],"note":"Review"}`, "stop", 200, false},
		{"duplicate-conflict", `{"matches":[{"code":"2_10_C34.9","confidence":0.9,"relation":"cim_narrower","rationale":"Subset"},{"code":"2_10_C34.9","confidence":0.8,"relation":"equivalent","rationale":"Same"}],"note":"Review"}`, "stop", 200, true},
		{"nul-text", `{"matches":[{"code":"2_10_C34.9","confidence":0.9,"relation":"cim_narrower","rationale":"Localizare\u0000 compatibilă"}],"note":"Review\u0000"}`, "stop", 200, false},
		{"truncated", `{"matches":[],"note":""}`, "length", 200, true},
		{"quota", "secret-response", "stop", 429, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer test-secret" {
					t.Error("missing key")
				}
				var req map[string]any
				json.NewDecoder(r.Body).Decode(&req)
				if req["model"] != "gpt-5-mini" {
					t.Error("model not configured")
				}
				w.WriteHeader(tc.status)
				json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": tc.content}, "finish_reason": tc.finish}}, "usage": map[string]int{"prompt_tokens": 100, "completion_tokens": 20}})
			}))
			defer server.Close()
			p := openAIDiagnosisProvider{client: server.Client(), endpoint: server.URL}
			links, _, in, out, e := p.Propose(context.Background(), cfg, n, c)
			if (e != nil) != tc.wantErr {
				t.Fatalf("error %v", e)
			}
			if e != nil && (strings.Contains(e.Error(), "test-secret") || strings.Contains(e.Error(), "secret-response")) {
				t.Fatal("provider data leaked")
			}
			if !tc.wantErr && (len(links) != 1 || in != 100 || out != 20 || links[0].Source != "ai" || strings.ContainsRune(links[0].Rationale, 0)) {
				t.Fatal("invalid proposal")
			}
		})
	}
}
func TestDiagnosisKeyRedaction(t *testing.T) {
	cfg := testPostgresSettings(t)
	cfg.AIAPIKey = "private-test-key-never-echo"
	m, s := newTestModule(t, cfg)
	// Settings intentionally reject writes while startup migrations are running.
	if _, err := m.database(context.Background()); err != nil {
		t.Fatal(err)
	}
	status, data := apiCall(t, s, "GET", prefix+"settings", "", nil)
	if status != 200 || bytes.Contains(data, []byte(cfg.AIAPIKey)) || !bytes.Contains(data, []byte(`"ai_api_key_configured":true`)) {
		t.Fatalf("key exposure: %s", data)
	}
	status, data = apiCall(t, s, "PUT", prefix+"settings", "application/json", strings.NewReader(`{"ai_api_key":"","ai_model":"gpt-5-mini"}`))
	if status != 200 {
		t.Fatalf("save %d %s", status, data)
	}
	m.cfgMu.RLock()
	key := m.cfg.AIAPIKey
	m.cfgMu.RUnlock()
	if key != cfg.AIAPIKey {
		t.Fatal("blank erased key")
	}
}

type testDiagnosisProvider struct {
	active  atomic.Int64
	maximum atomic.Int64
	calls   atomic.Int64
}

func (p *testDiagnosisProvider) Propose(ctx context.Context, cfg settings, n diagnosisNode, c []diagnosisNode) ([]diagnosisLink, string, int64, int64, error) {
	current := p.active.Add(1)
	defer p.active.Add(-1)
	p.calls.Add(1)
	for {
		old := p.maximum.Load()
		if old >= current || p.maximum.CompareAndSwap(old, current) {
			break
		}
	}
	select {
	case <-ctx.Done():
		return nil, "", 0, 0, ctx.Err()
	case <-time.After(20 * time.Millisecond):
	}
	return []diagnosisLink{}, "Abstention in test", 3, 2, nil
}
func TestDiagnosisBoundedWorkersAndRecovery(t *testing.T) {
	cfg := testPostgresSettings(t)
	cfg.AIAPIKey = "synthetic-test"
	cfg.AIWorkers = 3
	m, s := newTestModule(t, cfg)
	ctx := context.Background()
	db, e := m.database(ctx)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(ctx, `INSERT INTO siui_data_diagnosis_nodes(kind,code,name,names,normalized,fingerprint,types) SELECT 'ICD10',i::text,'Example','[]','example',i::text,ARRAY['CLIN'] FROM generate_series(1,12) i`)
	if e != nil {
		t.Fatal(e)
	}
	provider := &testDiagnosisProvider{}
	m.diagnosisAI = provider
	status, data := diagnosisAdminCall(t, s, "POST", "/siui-data-diagnoses/jobs", diagnosisJobRequest{Mode: "ai", Limit: 12})
	if status != 202 {
		t.Fatalf("job %d %s", status, data)
	}
	m.workWG.Wait()
	if provider.calls.Load() != 12 || provider.maximum.Load() > 3 || provider.maximum.Load() < 2 {
		t.Fatalf("worker bounds: %d calls, peak %d", provider.calls.Load(), provider.maximum.Load())
	}
	status, data = diagnosisAdminCall(t, s, "POST", "/siui-data-diagnoses/jobs", diagnosisJobRequest{Mode: "ai", Limit: 12})
	if status != 200 || !bytes.Contains(data, []byte("unchanged")) {
		t.Fatalf("repeated billable work: %s", data)
	}
	_, e = db.Exec(ctx, `INSERT INTO siui_data_diagnosis_jobs(id,mode,status,actor,total) VALUES('00000000-0000-0000-0000-000000000420','ai','running','test',1)`)
	if e != nil {
		t.Fatal(e)
	}
	recovered, e := connectPostgres(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	recovered.Close()
	var state string
	db.QueryRow(ctx, `SELECT status FROM siui_data_diagnosis_jobs WHERE id='00000000-0000-0000-0000-000000000420'`).Scan(&state)
	if state != "interrupted" {
		t.Fatal("dead job blocks restart")
	}
}

func TestCim10SearchIncludesParents(t *testing.T) {
	_, s := newTestModule(t, testPostgresSettings(t))
	xml := strings.Replace(medicinesXML(), "</Catalogues>", `<Cim10s>
      <Cim10 code="ROOT" name="Capitol" entityLevel="0"/>
      <Cim10 code="GROUP" name="Categorie" parentCode="ROOT" entityLevel="1"/>
      <Cim10 code="A" name="Rezultat unu" parentCode="GROUP" entityLevel="2"/>
      <Cim10 code="B" name="Rezultat doi" parentCode="GROUP" entityLevel="2"/>
      <Cim10 code="OTHER" name="Alta ramura" parentCode="ROOT" entityLevel="1"/>
    </Cim10s></Catalogues>`, 1)
	awaitImport(t, s, upload(t, s, "CLIN", bytes.NewReader(zipXML(t, "clin.xml", xml))), "ready")
	for _, start := range []int{0, 1} {
		status, data := apiCall(t, s, "GET", prefix+fmt.Sprintf("diagnoses/cim10?type=ALL&q=Rezultat&limit=1&start=%d&includeParents=true", start), "", nil)
		var response struct {
			Total int `json:"totalCount"`
			Rows  []struct {
				Code    string `json:"code"`
				Parents []struct {
					Code string `json:"code"`
					Name string `json:"name"`
				} `json:"parents"`
			} `json:"rows"`
		}
		if e := json.Unmarshal(data, &response); e != nil {
			t.Fatal(e)
		}
		if status != 200 || response.Total != 2 || len(response.Rows) != 1 {
			t.Fatalf("pagination: %d %s", status, data)
		}
		row := response.Rows[0]
		if row.Code != []string{"A", "B"}[start] || len(row.Parents) != 2 || row.Parents[0].Code != "ROOT" || row.Parents[1].Code != "GROUP" || row.Parents[0].Name != "Capitol" {
			t.Fatalf("ancestors: %s", data)
		}
	}
	status, data := apiCall(t, s, "GET", prefix+"diagnoses/cim10?type=ALL&code=A", "", nil)
	if status != 200 || bytes.Contains(data, []byte(`"parents"`)) {
		t.Fatalf("default contract changed: %d %s", status, data)
	}
	for _, route := range []string{"diagnoses/icd10?type=ALL&includeParents=true", "diagnoses/cim10?type=ALL&includeParents=invalid"} {
		status, data = apiCall(t, s, "GET", prefix+route, "", nil)
		if status != 400 {
			t.Fatalf("invalid option: %d %s", status, data)
		}
	}
}
