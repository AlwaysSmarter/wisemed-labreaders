package siuidata

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func sickXML(day, rows string) string {
	return `<Catalogues xmlns="http://www.cnas.ro/siui/2.0" issueDate="` + day + `T00:00:00"><SickLeaveIndemnizations>` + rows + `</SickLeaveIndemnizations><Countries><Country code="ROM" name="Romania"/></Countries></Catalogues>`
}
func TestUnionPublicationAndFreshness(t *testing.T) {
	m, s := newTestModule(t, testPostgresSettings(t))
	row := `<SickLeaveIndemnization code="1" description="Concediu" indemnizationGroup="G" validFrom="2020-01-01"/>`
	first := upload(t, s, "SICK", bytes.NewReader(zipXML(t, "sick.xml", sickXML("2026-12-01", row))))
	awaitImport(t, s, first, "ready")
	clin := strings.Replace(currentFixture(), `<Catalogues `, `<Catalogues issueDate="2026-12-01T00:00:00" `, 1)
	clin = strings.Replace(clin, `</Catalogues>`, `<Countries><Country code="ROM" name="Romania"/></Countries></Catalogues>`, 1)
	awaitImport(t, s, upload(t, s, "CLIN", bytes.NewReader(zipXML(t, "clin.xml", clin))), "ready")
	for _, path := range []string{"nomenclatures?type=ALL", "nomenclatures/Country?type=ALL&expand=true", "nomenclatures/SickLeaveIndemnization?type=SICK&code=1&expand=true", "nomenclatures/Country?type=ALL&name=rom"} {
		status, data := apiCall(t, s, "GET", prefix+path, "", nil)
		if status != 200 {
			t.Fatalf("%s: %d %s", path, status, data)
		}
	}
	status, data := apiCall(t, s, "GET", prefix+"nomenclatures/Country?type=ALL", "", nil)
	var response struct {
		Rows []struct {
			Types    []string
			Variants []json.RawMessage
		}
		Total int `json:"totalCount"`
	}
	if e := json.Unmarshal(data, &response); e != nil || status != 200 || response.Total != 1 || len(response.Rows[0].Types) != 2 || len(response.Rows[0].Variants) != 1 {
		t.Fatalf("dedup: %s %v", data, e)
	}
	for _, day := range []string{"2026-12-01", "2026-11-30"} {
		awaitImport(t, s, upload(t, s, "SICK", bytes.NewReader(zipXML(t, "other.zip.xml", sickXML(day, row)))), "unchanged")
	}
	// New version removes the SICK membership while CLIN still retains ROM.
	next := strings.Replace(sickXML("2026-12-02", strings.Replace(row, `code="1"`, `code="2"`, 1)), `<Country code="ROM" name="Romania"/>`, "", 1)
	awaitImport(t, s, upload(t, s, "SICK", bytes.NewReader(zipXML(t, "sick.xml", next))), "ready")
	db, e := m.database(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	var n int
	for query, want := range map[string]int{
		`SELECT count(*) FROM siui_data_entities WHERE kind='Country' AND code='ROM'`:                                                    1,
		`SELECT count(*) FROM siui_data_entities WHERE kind='SickLeaveIndemnization' AND code='1'`:                                       0,
		`SELECT count(*) FROM siui_data_common_records c WHERE NOT EXISTS(SELECT 1 FROM siui_data_memberships m WHERE m.record_id=c.id)`: 0,
		`SELECT count(*) FROM siui_data_imports WHERE status='unchanged'`:                                                                2,
	} {
		if e = db.QueryRow(context.Background(), query).Scan(&n); e != nil || n != want {
			t.Fatal(fmt.Sprintf("%s: %d != %d (%v)", query, n, want, e))
		}
	}
	status, _ = apiCall(t, s, "GET", prefix+"nomenclatures/Country", "", nil)
	if status != 400 {
		t.Fatal("unscoped union accepted")
	}
	// An ordinary administrator cannot delete version history.
	status, _ = apiCall(t, s, "DELETE", prefix+"imports/"+first, "", nil)
	if status != 403 {
		t.Fatalf("delete without superadmin: %d", status)
	}
}

type superTestGuard struct{ fakeGuard }

func (g superTestGuard) SessionSuperadmin(*http.Request) bool { return g.allow && g.admin }

func TestXMLUploadAndCategoryReplacement(t *testing.T) {
	m, s := newTestModule(t, testPostgresSettings(t))
	body := sickXML("2026-12-01", `<SickLeaveIndemnization code="A" description="test"/>`)
	status, data := apiCall(t, s, "POST", prefix+"upload?type=SICK", "application/xml", strings.NewReader(body))
	if status != 202 {
		t.Fatalf("XML upload: %d %s", status, data)
	}
	var job map[string]any
	decodeData(t, data, &job)
	id := job["importId"].(string)
	awaitImport(t, s, id, "ready")
	m.guard = superTestGuard{fakeGuard{true, true}}
	if code, _ := apiCall(t, s, "DELETE", prefix+"imports/"+id, "", nil); code != 409 {
		t.Fatalf("active deletion: %d", code)
	}
	next := strings.Replace(body, "2026-12-01", "2026-12-02", 1)
	awaitImport(t, s, upload(t, s, "SICK", bytes.NewReader(zipXML(t, "next.xml", next))), "ready")
	if code, data := apiCall(t, s, "DELETE", prefix+"imports/"+id, "", nil); code != 200 {
		t.Fatalf("inactive deletion: %d %s", code, data)
	}
}

func TestHospitalBridgeAndMedicineProjection(t *testing.T) {
	m, s := newTestModule(t, testPostgresSettings(t))
	body := `<Catalogues xmlns="http://www.cnas.ro/siui/2.0" issueDate="2026-12-01T07:18:09"><HospitalServices><HospitalService code="HS" name="Spital" validFrom="2000-01-01"/></HospitalServices>` + drugFixture + `</Catalogues>`
	m.rt.(*testRuntime).bridge = &fakeBridge{data: zipXML(t, "NomenclatoareSpitale_20261201.xml", body)}
	code, data := apiCall(t, s, "POST", prefix+"bridge/sync", "application/json", strings.NewReader(`{"partnerCategory":"SPT"}`))
	if code != 202 {
		t.Fatalf("SPT bridge: %d %s", code, data)
	}
	var job map[string]any
	decodeData(t, data, &job)
	awaitImport(t, s, job["importId"].(string), "ready")
	for _, path := range []string{"services/HS?type=SPT", "drugs/D1?type=SPT", "nomenclatures/Drug?type=SPT&expand=true", "nomenclatures/HospitalService?type=ALL"} {
		code, data := apiCall(t, s, "GET", prefix+path, "", nil)
		if code != 200 {
			t.Fatalf("%s: %d %s", path, code, data)
		}
	}
}

func TestCurrentSnapshotDropsDatesAndNonCurrentRows(t *testing.T) {
	m, s := newTestModule(t, testPostgresSettings(t))
	today := time.Now().In(m.loc)
	yesterday := today.AddDate(0, 0, -1).Format("2006-01-02")
	tomorrow := today.AddDate(0, 0, 1).Format("2006-01-02")
	xml := sickXML("2026-12-01", `<SickLeaveIndemnization code="NOW" validFrom="2000-01-01"/><SickLeaveIndemnization code="OLD" validTo="`+yesterday+`"/><SickLeaveIndemnization code="FUTURE" validFrom="`+tomorrow+`"/>`)
	id := upload(t, s, "SICK", bytes.NewReader(zipXML(t, "sick.xml", xml)))
	awaitImport(t, s, id, "ready")
	db, e := m.database(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	var n int
	for query, want := range map[string]int{
		`SELECT count(*) FROM siui_data_records WHERE kind='SickLeaveIndemnization'`:                                                                                                 1,
		`SELECT count(*) FROM siui_data_records WHERE attributes ?| array['validFrom','validTo'] OR payload::text LIKE '%validFrom%' OR payload::text LIKE '%validTo%'`:              0,
		`SELECT count(*) FROM information_schema.columns WHERE table_name IN ('siui_data_records','siui_data_common_records') AND column_name IN ('valid_from','valid_to','active')`: 0,
	} {
		if e = db.QueryRow(context.Background(), query).Scan(&n); e != nil || n != want {
			t.Fatalf("%s: %d != %d (%v)", query, n, want, e)
		}
	}
	next := strings.Replace(xml, "2026-12-01", "2026-12-02", 1)
	nextID := upload(t, s, "SICK", bytes.NewReader(zipXML(t, "next.xml", next)))
	awaitImport(t, s, nextID, "ready")
	if e = db.QueryRow(context.Background(), `SELECT count(*) FROM siui_data_records WHERE import_id=$1`, id).Scan(&n); e != nil || n != 0 {
		t.Fatal("historical records retained", n, e)
	}
	if e = db.QueryRow(context.Background(), `SELECT count(*) FROM siui_data_imports`).Scan(&n); e != nil || n != 2 {
		t.Fatal("metadata lost", n, e)
	}
	for _, path := range []string{"nomenclatures/SickLeaveIndemnization?type=SICK&atDate=2020-01-01", "nomenclatures/SickLeaveIndemnization?type=SICK&includeInactive=true"} {
		if status, _ := apiCall(t, s, "GET", prefix+path, "", nil); status != 400 {
			t.Fatalf("historical filter accepted: %s %d", path, status)
		}
	}
}

func TestCurrentRecordPrunesNestedValidity(t *testing.T) {
	r := xmlRecord{Kind: "Parent", Attributes: record{"validFrom": "2026-12-04", "validTo": "2026-12-04"}, Children: []xmlRecord{
		{Kind: "Child", Attributes: record{"code": "keep", "validFrom": "2026-12-04", "validTo": "2026-12-04"}},
		{Kind: "Child", Attributes: record{"code": "old", "validTo": "2026-12-03"}},
		{Kind: "Child", Attributes: record{"code": "future", "validFrom": "2026-12-05"}},
	}}
	keep, e := currentRecord(&r, "2026-12-04")
	if e != nil || !keep || len(r.Children) != 1 || r.Children[0].Attributes["code"] != "keep" {
		t.Fatal(r, e)
	}
	b, _ := json.Marshal(r)
	if bytes.Contains(b, []byte("validFrom")) || bytes.Contains(b, []byte("validTo")) {
		t.Fatal(string(b))
	}
}

func TestPublicationDoesNotWaitForProjectionAnalyze(t *testing.T) {
	m, s := newTestModule(t, testPostgresSettings(t))
	db, e := m.database(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	blocker, e := db.Begin(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	defer blocker.Rollback(context.Background())
	if _, e = blocker.Exec(context.Background(), `ANALYZE siui_data_drugs`); e != nil {
		t.Fatal(e)
	}
	id := upload(t, s, "SICK", bytes.NewReader(zipXML(t, "sick.xml", sickXML("2026-12-01", `<SickLeaveIndemnization code="A"/>`))))
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var ready bool
		if e = db.QueryRow(context.Background(), `SELECT EXISTS(SELECT 1 FROM siui_data_active WHERE import_id=$1)`, id).Scan(&ready); e != nil {
			t.Fatal(e)
		}
		if ready {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("publication blocked behind projection ANALYZE")
}
