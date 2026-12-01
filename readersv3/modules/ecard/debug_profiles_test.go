package ecard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wisemed-labreaders/readersv3/shared/apibridge"
)

func TestDebugProfilesPersistEncryptedAndDeduplicate(t *testing.T) {
	dir := t.TempDir()
	s, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := testRequest().Contract
	c.Number = "contract-private-demo"
	for i := 0; i < 2; i++ {
		if _, err = s.saveDebugProfile("wsm:tenant:user", debugProfile{Kind: "contract", Contract: &c}); err != nil {
			t.Fatal(err)
		}
	}
	patient := debugPatient{CID: "12345678901234567890", CNP: "patient-private-demo", LastName: "Demo", CardNumber: "CARD-DEMO"}
	if _, err = s.saveDebugProfile("wsm:tenant:user", debugProfile{Kind: "patient", Patient: &patient}); err != nil {
		t.Fatal(err)
	}
	partial := debugPatient{CID: patient.CID}
	if _, err = s.saveDebugProfile("wsm:tenant:user", debugProfile{Kind: "patient", Patient: &partial}); err != nil {
		t.Fatal(err)
	}
	var payload []byte
	if err = s.db.QueryRow(`SELECT payload FROM debug_profiles WHERE kind='contract'`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), c.Number) {
		t.Fatal("unencrypted contract")
	}
	s.db.Close()
	s, err = openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	profiles, err := s.debugProfiles("wsm:tenant:user", false)
	if err != nil || len(profiles) != 2 {
		t.Fatalf("%+v %v", profiles, err)
	}
	for _, p := range profiles {
		if p.Patient != nil && (p.Patient.LastName != "Demo" || p.Patient.CardNumber != "CARD-DEMO" || p.Patient.CID != patient.CID) {
			t.Fatal(p)
		}
	}
	other, err := s.debugProfiles("wsm:other:user", false)
	if err != nil || len(other) != 0 {
		t.Fatal("owner isolation")
	}
}

func TestContractSavedOnlyAfterObtineTokenOnlineSuccess(t *testing.T) {
	m := testModule(t)
	c := testRequest().Contract
	for _, event := range []Reply{
		{Event: "um_token_request_started"}, {Event: "um_token_request_failed"},
		{Event: "um_token_request_finished", Data: json.RawMessage(`{"received":false,"offline":false}`)},
		{Event: "um_token_request_finished", Data: json.RawMessage(`{"received":true,"offline":true}`)},
		{Event: "um_token_request_finished", Data: json.RawMessage(`{"received":true}`)},
	} {
		m.rememberTokenContract("owner", c, event)
	}
	list, _ := m.store.debugProfiles("owner", false)
	if len(list) != 0 {
		t.Fatal("failure/offline stored as success")
	}
	m.rememberTokenContract("owner", c, Reply{Event: "um_token_request_finished", Data: json.RawMessage(`{"received":true,"offline":false}`)})
	list, _ = m.store.debugProfiles("owner", false)
	if len(list) != 1 || list[0].Source != "obtine_token" || *list[0].Contract != c {
		t.Fatal(list)
	}
}

type profileBackend struct {
	fakeBackend
	sink func(Reply)
}

func (b *profileBackend) SetEventSink(sink func(Reply)) { b.sink = sink }
func (b *profileBackend) Call(ctx context.Context, p map[string]interface{}, pin func(string) (string, error)) (Reply, error) {
	if p["action"] == "open" {
		b.sink(Reply{Event: "um_token_request_finished", Data: json.RawMessage(`{"received":true,"offline":false}`)})
	}
	return b.fakeBackend.Call(ctx, p, pin)
}
func TestWorkerSavesTokenContractEvenWhenLaterCardReadFails(t *testing.T) {
	m := testModule(t)
	req := testRequest()
	req.Operation = "read"
	seed(t, m.store, "profile-job", req, 0)
	m.factory = func(context.Context, string, Settings) (backend, error) {
		return &profileBackend{fakeBackend: fakeBackend{open: Reply{OK: false, Code: "card_changed", SDKCode: -61}}}, nil
	}
	m.run(context.Background(), "profile-job")
	job, _ := m.store.job("profile-job", "owner")
	if job.State == "completed" {
		t.Fatal(job)
	}
	profiles, err := m.store.debugProfiles("owner", false)
	if err != nil || len(profiles) != 1 || profiles[0].Contract == nil {
		t.Fatalf("%+v %v", profiles, err)
	}
}
func TestDebugPatientProjectionNeverStoresSecrets(t *testing.T) {
	m := testModule(t)
	req := testRequest()
	req.Operation = "read"
	raw := json.RawMessage(`{"A1":"CARD-DEMO","B1":"TEST","B2":"PATIENT","B4":"CNP-DEMO","C1":"99999999999999999999","pin":"SECRET-PIN","token":"SECRET-TOKEN"}`)
	m.rememberDebugPatient("owner", req, Reply{OK: false, Data: raw})
	profiles, _ := m.store.debugProfiles("owner", false)
	if len(profiles) != 0 {
		t.Fatal("failed read stored")
	}
	m.rememberDebugPatient("owner", req, Reply{OK: true, Data: raw})
	profiles, _ = m.store.debugProfiles("owner", false)
	encoded, _ := json.Marshal(profiles)
	if len(profiles) != 1 || profiles[0].Patient.CID != "99999999999999999999" || strings.Contains(string(encoded), "SECRET") {
		t.Fatal(string(encoded))
	}
}
func TestDebugProfilesAPIAdminAndLocalAggregate(t *testing.T) {
	m := testModule(t)
	m.guard = wsmGuard{}
	c := testRequest().Contract
	for _, owner := range []string{"wsm:a:user", "wsm:b:user"} {
		if _, err := m.store.saveDebugProfile(owner, debugProfile{Kind: "contract", Contract: &c}); err != nil {
			t.Fatal(err)
		}
	}
	invoke := func(admin bool, method, body string) apibridge.Response {
		res, err := apibridge.Invoke(context.Background(), http.HandlerFunc(m.handle), apibridge.Principal{Subject: "user", TenantID: "a", ConnectionID: "browser", Admin: admin}, apibridge.Request{Method: method, Path: "/api/ecard/debug/profiles", Body: json.RawMessage(body)})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if invoke(false, "GET", "").Status != 403 {
		t.Fatal("non-admin allowed")
	}
	if invoke(true, "DELETE", `{"kind":"contract","id":"`+profileID(&c)+`"}`).Status != 200 {
		t.Fatal("delete failed")
	}
	profiles, _ := m.store.debugProfiles("wsm:b:user", false)
	if len(profiles) != 1 {
		t.Fatal("cross-owner deletion")
	}
	m.guard = guard{user: "admin", admin: true}
	w := httptest.NewRecorder()
	m.handle(w, httptest.NewRequest("GET", "/api/ecard/debug/profiles", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), c.Number) {
		t.Fatal(w.Body.String())
	}
	if invoke(true, "POST", `{"kind":"patient","patient":{"cid":"demo","pin":"secret"}}`).Status != 400 {
		t.Fatal("unknown sensitive fields accepted")
	}
}

func TestExplicitTokenValidatesContractAndSavesProfile(t *testing.T) {
	m := testModule(t)
	req := testRequest()
	req.Operation = "token"
	req.Expected = Identity{}
	if err := req.Validate(); err != nil {
		t.Fatal(err)
	}
	invalid := req
	invalid.Contract = Contract{}
	if invalid.Validate() == nil {
		t.Fatal("token accepted without contract")
	}
	seed(t, m.store, "token-job", req, 0)
	m.factory = func(context.Context, string, Settings) (backend, error) {
		return &profileBackend{fakeBackend: fakeBackend{open: Reply{OK: true, Data: json.RawMessage(`{"received":true,"offline":false}`)}}}, nil
	}
	m.run(context.Background(), "token-job")
	job, _ := m.store.job("token-job", "owner")
	if job.State != "completed" {
		t.Fatal(job)
	}
	profiles, err := m.store.debugProfiles("owner", false)
	if err != nil || len(profiles) != 1 {
		t.Fatalf("%+v %v", profiles, err)
	}
}

func TestTokenEnrollmentFilenamesSurviveManualSave(t *testing.T) {
	m := testModule(t)
	contract := testRequest().Contract
	event := Reply{Event: "um_token_request_finished", Data: json.RawMessage(`{"received":true,"offline":false,"enrollment_host":"TEST-PC","enrollment_endpoint":"127.0.0.1:443","token":"not-for-profile"}`)}
	m.rememberTokenContract("owner", contract, event)
	m.rememberTokenContract("owner", contract, event)
	_, err := m.store.saveDebugProfile("owner", debugProfile{Kind: "contract", Contract: &contract})
	if err != nil {
		t.Fatal(err)
	}
	profiles, err := m.store.debugProfiles("owner", false)
	expected, _ := (TDXIdentity{Contract: contract, Host: "TEST-PC", UMEndpoint: "127.0.0.1:443"}).filename()
	if err != nil || len(profiles) != 1 || len(profiles[0].EnrollmentFiles) != 1 || profiles[0].EnrollmentFiles[0] != expected {
		t.Fatalf("%+v %v", profiles, err)
	}
	raw, _ := json.Marshal(profiles)
	if strings.Contains(string(raw), "not-for-profile") {
		t.Fatal("profile contains token")
	}
}
