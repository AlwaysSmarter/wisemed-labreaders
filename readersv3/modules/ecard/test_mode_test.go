package ecard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wisemed-labreaders/readersv3/core/config"
)

type superGuard struct{ guard }

func (superGuard) SessionSuperadmin(*http.Request) bool { return true }

func TestTestModeSuperadminAndPersistence(t *testing.T) {
	m := testModule(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("modules:\n  ecard: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m.rt = settingsRuntime{path: path}
	body := `{"test_mode":true,"sdk_order":["2.0.0.4"],"reader_name":"","um_host":"um-ceas.e-pias.ro","um_port":443}`
	save := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		m.saveSettings(w, httptest.NewRequest("PUT", "/api/ecard/settings", strings.NewReader(body)))
		return w
	}
	m.guard = wsmGuard{}
	if w := save(); w.Code != 403 {
		t.Fatalf("WSS admin may not change mode: %d", w.Code)
	}
	m.guard = guard{user: "admin", admin: true}
	if w := save(); w.Code != 403 {
		t.Fatalf("ordinary admin: %d %s", w.Code, w.Body)
	}
	m.guard = superGuard{guard{user: "super", admin: true}}
	if w := save(); w.Code != 200 {
		t.Fatalf("superadmin: %d %s", w.Code, w.Body)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := readSettings(cfg.ModuleSettings("ecard"))
	if err != nil || !saved.TestMode || !m.settings.TestMode {
		t.Fatal("test mode not persisted/applied", err)
	}
	m.guard = guard{user: "admin", admin: true}
	body = strings.Replace(body, `"test_mode":true,`, "", 1)
	if w := save(); w.Code != 200 || !m.settings.TestMode {
		t.Fatal("ordinary settings must preserve test mode", w.Body)
	}
}

func TestTestSigningWithoutCardPINOrSDK(t *testing.T) {
	for _, text := range []string{"", "abc", "Știință\n"} {
		t.Run(text, func(t *testing.T) {
			m := testModule(t)
			m.settings.TestMode = true
			req := testRequest()
			req.Expected = Identity{CNP: "arbitrary-cnp"}
			seed(t, m.store, "test", req, 1)
			blob, err := m.store.seal(Item{ID: "0", Text: text}, "test:0")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = m.store.db.Exec(`UPDATE items SET payload=? WHERE job='test'`, blob); err != nil {
				t.Fatal(err)
			}
			// A nil backend factory would panic if the test path touched an SDK.
			m.run(context.Background(), "test")
			job, err := m.store.job("test", "owner")
			if err != nil || job.State != "completed" || job.Completed != 1 || job.SDK != "test" {
				t.Fatalf("%+v %v", job, err)
			}
			if err = m.store.db.QueryRow(`SELECT result FROM items WHERE job='test'`).Scan(&blob); err != nil {
				t.Fatal(err)
			}
			var result map[string]interface{}
			if err = m.store.open(blob, "test:result:0", &result); err != nil {
				t.Fatal(err)
			}
			expected := map[string]string{"": "test-d41d8cd98f00b204e9800998ecf8427e", "abc": "test-900150983cd24fb0d6963f7d28e17f72", "Știință\n": "test-c13a3d63b674efd45eeed6c0c3e6b8d5"}[text]
			if result["signature"] != expected || result["signature_verified"] != false || result["test_mode"] != true {
				t.Fatalf("%#v expected %s", result, expected)
			}
		})
	}
}

func TestSimulatedInsertionRequiresModeAndReadsIdentity(t *testing.T) {
	m := testModule(t)
	insert := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		m.simulateCardInsert(w, httptest.NewRequest("POST", "/api/ecard/simulate-card-insert", strings.NewReader(`{"cnp":"123","cid":"cid","card_number":"00042"}`)))
		return w
	}
	if w := insert(); w.Code != 403 {
		t.Fatal(w.Code)
	}
	m.settings.TestMode = true
	if w := insert(); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if !minimalLiveEvent(map[string]interface{}{"source": "test", "event": "card_inserted"}) {
		t.Fatal("insertion not delivered live")
	}
	req := testRequest()
	req.Operation = "read"
	seed(t, m.store, "read", req, 0)
	m.run(context.Background(), "read")
	var blob []byte
	if err := m.store.db.QueryRow(`SELECT result FROM items WHERE job='read'`).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	var result Reply
	if err := m.store.open(blob, "read:result:0", &result); err != nil {
		t.Fatal(err)
	}
	var fields map[string]string
	if err := json.Unmarshal(result.Data, &fields); err != nil {
		t.Fatal(err)
	}
	job, err := m.store.job("read", "owner")
	if err != nil {
		t.Fatal(err)
	}
	report, err := m.operationReport("owner", job)
	if err != nil {
		t.Fatal(err)
	}
	public := compactOperationReport(report)
	response := public["response"].(map[string]interface{})
	data, ok := response["data"].(map[string]interface{})
	if !ok || data["B4"] != "123" {
		t.Fatalf("public report lost card identity: %#v", public)
	}
	if fields["B4"] != "123" || fields["C1"] != "cid" || fields["A1"] != "00042" {
		t.Fatal(fields)
	}
}
