package siuidata

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"github.com/xuri/excelize/v2"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func priceTestService(code, name, spec string) priceService {
	s := priceService{Code: code, Name: name, Group: map[string]string{"code": "G"}, Specialties: []map[string]any{{"code": spec}}}
	json.Unmarshal([]byte(`[{"attributes":{"medSrvPack":"BAZA","points":"10.8","pointsSrg":"11.5","valueLei":"0"}}]`), &s.Packages)
	return s
}
func priceTestFile(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	f.SetSheetName("Sheet1", "Preturi WiseMED")
	rows := [][]string{{"Sterge", "Serviciu Medical", "Unitate Decontare", "Unitate Medicala", "Pachet Asigurari", "Pret", "Punctaj", "Cod decontare", "Nume serviciu decontare", "Medic Consult"}, {"", "Consultatie de neurologie(Root>CARDIOLOGIE)", "CAS-DJ-CLIN(CAS)", "Main", "", "", "", "", "", "Medic existent"}, {"", "Procedura privata(Root>CARDIOLOGIE)", "CAS-DJ-CLIN(CAS)", "Main", "", "999", "", "", "", ""}}
	for i, r := range rows {
		for c, v := range r {
			if e := priceSet(f, "Preturi WiseMED", c, i+1, v); e != nil {
				t.Fatal(e)
			}
		}
	}
	f.NewSheet("SM")
	f.SetCellStr("SM", "A1", "Ecografie(Root>CARDIOLOGIE)")
	f.SetCellStr("SM", "A2", "Consultatie de neurologie(Root>CARDIOLOGIE)")
	b, e := f.WriteToBuffer()
	if e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func priceTestJob(t *testing.T) *priceMatchJob {
	j := &priceMatchJob{Threshold: 85, Specialties: []priceSpecialty{{"CARDIOLOGIE", "Cardiologie"}, {"NEUROLOGIE", "Neurologie"}}, Services: []priceService{priceTestService("1C", "Consultatie de neurologie", "NEUROLOGIE"), priceTestService("2", "Ecografie", "CARDIOLOGIE"), priceTestService("3", "Lipsa", "CARDIOLOGIE")}, Snapshot: "fixture", AsOf: "2026-12-21"}
	if e := readPriceWorkbook(priceTestFile(t), j); e != nil {
		t.Fatal(e)
	}
	return j
}
func TestPriceSpecialty(t *testing.T) {
	j := priceTestJob(t)
	if len(j.Rows) != 3 || !j.Rows[2].CatalogOnly {
		t.Fatal(j.Rows)
	}
	c := priceEffectiveContext(j, j.Rows[0])
	if c.Specialty != "NEUROLOGIE" || priceAllowed(j.Services[1], c) {
		t.Fatal(c)
	}
	if priceInferSpecialty("consultatie", j.Specialties) != "" {
		t.Fatal("invented specialty")
	}
	s := j.Services[0]
	s.Group = nil
	s.IsExam = true
	c.IncludeConsults = false
	if priceAllowed(s, c) {
		t.Fatal("unapproved consult")
	}
	c.IncludeConsults = true
	if !priceAllowed(s, c) {
		t.Fatal("consult excluded")
	}
	s.IsExam = false
	if priceAllowed(s, c) {
		t.Fatal("ungrouped procedure guessed")
	}
}
func TestPriceExports(t *testing.T) {
	j := priceTestJob(t)
	j.Rows[0].Code = "1C"
	j.Rows[0].Status = "matched"
	j.Rows[0].Confidence = 90
	j.Rows[2].Code = "2"
	j.Rows[2].Status = "review"
	j.Rows[2].Confidence = 60
	m := priceMissingServices(j)
	if len(m) != 1 || m[0].Service.Code != "3" {
		t.Fatalf("SM/low score must reserve code: %+v", m)
	}
	for _, kind := range []string{"matched", "missing"} {
		raw, e := priceExport(j, kind)
		if e != nil {
			t.Fatal(e)
		}
		f, e := openPriceWorkbook(raw)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		if kind == "matched" {
			rows, e := f.GetRows("Preturi WiseMED")
			if e != nil || len(rows) != 2 {
				t.Fatal(rows, e)
			}
			if rows[1][7] != "1C" || rows[1][6] != "10.8" || rows[1][5] != "0" || rows[1][9] != "Medic existent" {
				t.Fatal(rows[1])
			}
			if _, e = f.GetRows("SM"); e != nil {
				t.Fatal(e)
			}
		} else {
			rows, e := f.GetRows("ServiciiMedicale")
			if e != nil || len(rows) != 2 || rows[1][5] != "3" || rows[1][10] != "10.8" || rows[1][11] != "BAZA" {
				t.Fatal(rows, e)
			}
		}
	}
	j.Rows[0].Status = "review"
	j.Rows[0].Confidence = 84.9
	if priceAccepted(j, j.Rows[0]) {
		t.Fatal("below threshold accepted")
	}
	j.Rows[0].Status = "manual"
	if !priceAccepted(j, j.Rows[0]) {
		t.Fatal("manual ignored")
	}
	c := j.Contexts[0]
	c.PointsField = "pointsCtrl"
	if _, _, e := priceValues(j.Services[0], c); e == nil {
		t.Fatal("missing points variant fell back")
	}
}

type priceFakeAI struct{}

func (priceFakeAI) ProposePrice(context.Context, settings, string, string, []priceService) (priceProposal, int64, error) {
	return priceProposal{Reason: "Nu este echivalent"}, 10, nil
}
func TestPriceWorker(t *testing.T) {
	j := priceTestJob(t)
	j.State = "running"
	m := &Module{priceAI: priceFakeAI{}, running: 1}
	m.workWG.Add(1)
	m.runPriceMatch(context.Background(), j, defaultSettings())
	if j.State != "complete" || j.Processed != 3 || j.Rows[0].Code != "1C" || j.Rows[0].EffectiveSpecialty != "NEUROLOGIE" || j.Rows[1].Status != "unmatched" {
		t.Fatalf("%+v", j)
	}
}
func TestPriceAIValidation(t *testing.T) {
	for _, result := range []string{`{"code":"invented","confidence":99,"reason":"test"}`, `{"code":"1C","confidence":101,"reason":"test"}`, `{"code":"1C","confidence":90,"reason":""}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]any{"content": result}}}})
		}))
		p := openAIPriceProvider{srv.Client(), srv.URL}
		_, _, e := p.ProposePrice(context.Background(), defaultSettings(), "test", "NEUROLOGIE", []priceService{priceTestService("1C", "Consult", "NEUROLOGIE")})
		srv.Close()
		if e == nil {
			t.Fatal("invalid proposal accepted", result)
		}
	}
}
func TestPriceReview(t *testing.T) {
	j := priceTestJob(t)
	j.ID = "job"
	j.State = "complete"
	j.owner = "operator"
	j.created = time.Now()
	m := &Module{guard: fakeGuard{true, true}, priceMatches: &priceMatchStore{jobs: map[string]*priceMatchJob{"job": j}}}
	send := func(body, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://local/siui-data-match-prices/review?id=job", strings.NewReader(body))
		r.TLS = &tls.ConnectionState{}
		r.Header.Set("X-SIUI-Internal", "1")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		m.priceMatchHTTP(w, r)
		return w
	}
	if w := send(`{"index":0,"code":"2","revision":0,"pointsField":"points"}`, "https://local"); w.Code != 400 {
		t.Fatal("specialty bypass", w.Code)
	}
	if w := send(`{"index":0,"code":"1C","revision":0,"pointsField":"points"}`, "https://evil"); w.Code != 403 {
		t.Fatal("cross origin", w.Code)
	}
	if w := send(`{"index":0,"code":"1C","revision":0,"pointsField":"pointsSrg"}`, "https://local"); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if j.Rows[0].Confidence != 0 || j.Rows[0].Status != "manual" {
		t.Fatal("fabricated confidence")
	}
	if w := send(`{"index":0,"code":"","revision":0,"pointsField":"points"}`, "https://local"); w.Code != 409 {
		t.Fatal("stale revision accepted")
	}
	m.guard = fakeGuard{true, false}
	if w := send(`{}`, "https://local"); w.Code != 403 {
		t.Fatal("nonadmin allowed")
	}
}
func TestPriceRealWorkbook(t *testing.T) {
	path := os.Getenv("SIUI_PRICE_TEST_XLSX")
	if path == "" {
		t.Skip("optional attached export")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	j := &priceMatchJob{}
	if e = readPriceWorkbook(b, j); e != nil {
		t.Fatal(e)
	}
	prices := 0
	for _, r := range j.Rows {
		if !r.CatalogOnly {
			prices++
		}
	}
	if prices != 304 {
		t.Fatal(prices)
	}
	t.Logf("Parsed %d prices, %d catalogue services, %d contexts", prices, len(j.Rows)-prices, len(j.Contexts))
}
func TestPriceInvalidWorkbook(t *testing.T) {
	if _, e := openPriceWorkbook([]byte("not excel")); e == nil {
		t.Fatal("invalid zip accepted")
	}
	f, _ := openPriceWorkbook(priceTestFile(t))
	f.SetCellStr("Preturi WiseMED", "A2", "1")
	b, _ := f.WriteToBuffer()
	f.Close()
	if e := readPriceWorkbook(b.Bytes(), &priceMatchJob{}); e == nil {
		t.Fatal("delete flag accepted")
	}
}

// Real PostgreSQL + TLS browser routes, with an in-process AI stub (no paid calls).
func TestPriceHTTPIntegration(t *testing.T) {
	cfg := testPostgresSettings(t)
	cfg.AIAPIKey = "test-only"
	m, server := newTestModule(t, cfg)
	m.priceAI = priceFakeAI{}
	xml := `<Catalogues xmlns="http://www.cnas.ro/siui/2.0"><Specialities><Speciality code="NEUROLOGIE" name="Neurologie" validFrom="2000-01-01"/><Speciality code="CARDIOLOGIE" name="Cardiologie" validFrom="2000-01-01"/></Specialities><ClinicServiceGroups><ClinicServiceGroup code="G" description="Neurologie" validFrom="2000-01-01"/></ClinicServiceGroups><ClinSrvGrpSpecialties><ClinSrvGrpSpecialty serviceGroup="G" specialty="NEUROLOGIE" validFrom="2000-01-01"/></ClinSrvGrpSpecialties><MedSrvPacks><MedSrvPack code="BAZA" name="BAZA" validFrom="2000-01-01"/></MedSrvPacks><ClinicServices><ClinicService code="1C" name="Consultatie de neurologie" serviceGroup="G" isExam="true" opRoom="false" isConnectedService="false" validFrom="2000-01-01"/><ClinicService code="2C" name="Alta consultatie" serviceGroup="G" isExam="true" opRoom="false" isConnectedService="false" validFrom="2000-01-01"/></ClinicServices><ClinSrvMedPacks><ClinSrvMedPack service="1C" medSrvPack="BAZA" points="10.8" pointsSrg="11.5" valueLei="0" validFrom="2000-01-01"/><ClinSrvMedPack service="2C" medSrvPack="BAZA" points="12" pointsSrg="13" valueLei="0" validFrom="2000-01-01"/></ClinSrvMedPacks></Catalogues>`
	id := upload(t, server, "CLIN", bytes.NewReader(zipXML(t, "NomenclatoareClinice_20261001.xml", xml)))
	awaitImport(t, server, id, "ready")
	// An installed edition remains usable on later days, including upload and
	// both exports; only an actual snapshot change invalidates this session.
	db, e := m.database(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(context.Background(), `UPDATE siui_data_imports SET as_of='2026-10-01' WHERE id=$1`, id); e != nil {
		t.Fatal(e)
	}

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, _ := form.CreateFormFile("file", "prices.xlsx")
	part.Write(priceTestFile(t))
	form.WriteField("threshold", "85")
	form.Close()
	call := func(path, method, contentType string, body io.Reader) (int, []byte) {
		r, _ := http.NewRequest(method, server.URL+"/siui-data-match-prices"+path, body)
		r.Header.Set("X-SIUI-Internal", "1")
		r.Header.Set("Content-Type", contentType)
		res, e := server.Client().Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, b
	}
	status, raw := call("/upload", "POST", form.FormDataContentType(), &body)
	if status != 200 {
		t.Fatalf("upload %d %s", status, raw)
	}
	var job priceMatchJob
	decodeData(t, raw, &job)
	if job.Snapshot != id || job.AsOf != "2026-10-01" {
		t.Fatal("wrong catalogue snapshot")
	}
	req, _ := json.Marshal(map[string]any{"contexts": job.Contexts})
	status, raw = call("/start?id="+job.ID, "POST", "application/json", bytes.NewReader(req))
	if status != 202 {
		t.Fatal(status, string(raw))
	}
	for n := 0; n < 100; n++ {
		status, raw = call("/job?id="+job.ID, "GET", "", nil)
		decodeData(t, raw, &job)
		if job.State != "running" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if job.State != "complete" || job.Rows[0].Code != "1C" {
		t.Fatalf("%s %+v", job.State, job.Rows)
	}
	// A fresh module loads the completed process without a browser session
	// or any in-memory job; original workbook and manual review remain usable.
	restarted, restartedServer := newTestModule(t, cfg)
	reqLoad, _ := http.NewRequest("GET", restartedServer.URL+"/siui-data-match-prices/job?id="+job.ID, nil)
	restoredResponse, err := restartedServer.Client().Do(reqLoad)
	if err != nil {
		t.Fatal(err)
	}
	restoredRaw, _ := io.ReadAll(restoredResponse.Body)
	restoredResponse.Body.Close()
	if restoredResponse.StatusCode != 200 {
		t.Fatal(string(restoredRaw))
	}
	var restored priceMatchJob
	decodeData(t, restoredRaw, &restored)
	if restored.State != "complete" || restored.Processed != job.Processed {
		t.Fatal("completed history was not restored")
	}
	// Persist an interrupted checkpoint then resume through the public route.
	restarted.priceMatches.Lock()
	saved := restarted.priceMatches.jobs[job.ID]
	restarted.priceMatches.Unlock()
	saved.mu.Lock()
	saved.State = "cancelled"
	saved.Rows[0].Status = "pending"
	saved.Processed--
	err = restarted.savePriceJob(saved)
	saved.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	reqResume, _ := http.NewRequest("POST", restartedServer.URL+"/siui-data-match-prices/resume?id="+job.ID, strings.NewReader("{}"))
	reqResume.Header.Set("X-SIUI-Internal", "1")
	reqResume.Header.Set("Content-Type", "application/json")
	resumedResponse, err := restartedServer.Client().Do(reqResume)
	if err != nil {
		t.Fatal(err)
	}
	resumedRaw, _ := io.ReadAll(resumedResponse.Body)
	resumedResponse.Body.Close()
	if resumedResponse.StatusCode != 202 {
		t.Fatal(string(resumedRaw))
	}
	restarted.workWG.Wait()
	// Load the authoritative saved copy after another instance resumed it.
	m.priceMatches.Lock()
	delete(m.priceMatches.jobs, job.ID)
	m.priceMatches.Unlock()
	status, raw = call("/job?id="+job.ID, "GET", "", nil)
	if status != 200 {
		t.Fatal(string(raw))
	}
	decodeData(t, raw, &job)
	if job.State != "complete" {
		t.Fatal(job.State, job.Error)
	}
	for _, kind := range []string{"matched", "missing"} {
		req, _ = json.Marshal(map[string]any{"kind": kind, "revision": job.Revision, "reviewed": true})
		status, raw = call("/export?id="+job.ID, "POST", "application/json", bytes.NewReader(req))
		if status != 200 {
			t.Fatal(status, string(raw))
		}
		f, e := openPriceWorkbook(raw)
		if e != nil {
			t.Fatal(e)
		}
		f.Close()
	}
	if node := os.Getenv("SIUI_PRICE_BROWSER_NODE"); node != "" {
		file := filepath.Join(t.TempDir(), "prices.xlsx")
		os.WriteFile(file, priceTestFile(t), 0600)
		cmd := exec.Command(node, "price_match_ui_test.cjs")
		cmd.Env = append(os.Environ(), "PRICE_UI_URL="+server.URL, "PRICE_UI_FILE="+file)
		out, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("browser: %v\n%s", e, out)
		}
		t.Log(string(out))
	}
	db.Exec(context.Background(), `UPDATE siui_data_imports SET as_of=as_of-1 WHERE id=$1`, id)
	req, _ = json.Marshal(map[string]any{"kind": "matched", "revision": job.Revision, "reviewed": true})
	status, _ = call("/export?id="+job.ID, "POST", "application/json", bytes.NewReader(req))
	if status != 409 {
		t.Fatal("stale snapshot exported")
	}
}

func TestPriceGlobalPoints(t *testing.T) {
	j := priceTestJob(t)
	j.Rows[0].Code = "1C"
	j.Rows[0].Status = "manual"
	j.Rows[0].Confidence = 67
	j.Rows[0].PointsField = "points"
	j.Rows[2].Code = "2"
	j.Rows[2].Status = "matched"
	j.Rows[2].Confidence = 95
	if e := priceApplyPoints(j, "pointsSrg"); e != nil {
		t.Fatal(e)
	}
	for _, r := range j.Rows {
		if r.PointsField != "" || priceEffectiveContext(j, r).PointsField != "pointsSrg" {
			t.Fatal("not global", r)
		}
	}
	if j.Rows[0].Status != "manual" || j.Rows[0].Confidence != 67 || j.Rows[0].Code != "1C" {
		t.Fatal("review/AI decision modified")
	}
	for _, kind := range []string{"matched", "missing"} {
		raw, e := priceExport(j, kind)
		if e != nil {
			t.Fatal(e)
		}
		f, e := openPriceWorkbook(raw)
		if e != nil {
			t.Fatal(e)
		}
		sheet, cell := "Preturi WiseMED", "G2"
		if kind == "missing" {
			sheet, cell = "ServiciiMedicale", "K2"
		}
		v, e := f.GetCellValue(sheet, cell)
		f.Close()
		if e != nil || v != "11.5" {
			t.Fatal(kind, v, e)
		}
	}
	revision := j.Revision
	if e := priceApplyPoints(j, "pointsCtrl"); e == nil {
		t.Fatal("missing field accepted")
	}
	if j.Revision != revision || j.Contexts[0].PointsField != "pointsSrg" {
		t.Fatal("failed change was not atomic")
	}
	if e := priceApplyPoints(j, "points"); e != nil {
		t.Fatal(e)
	}
}
