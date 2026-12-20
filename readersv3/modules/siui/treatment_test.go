package siui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const treatmentTestXML = `<request xmlns="http://www.cnas.ro/siui/2.0" providerCode="123" providerName="Test" insuranceHouse="CAS-DJ" contractNo="1" contractType="CLIN" formDate="2026-12-10" formType="J05AP" stencilNo="AB123"><therapeuticalForm AppID="test-1" medicalSheetDate="2026-12-10" pid="1000000000000" cid="12345678901234567890" diseaseCategoryCode="G4" schemaCode="J05AP.26-G4-E" treatmentState="0" startDate="2026-12-10" endDate="2027-03-04"/></request>`
const treatmentTestFields = `{"providerCode":"123","providerName":"Test","insuranceHouse":"CAS-DJ","contractNo":"1","contractType":"CLIN","formDate":"2026-12-10","formType":"J05AP","stencilNo":"AB123","therapeuticalForm":{"AppID":"test-1","medicalSheetDate":"2026-12-10","pid":"1000000000000","cid":"12345678901234567890","diseaseCategoryCode":"G4","schemaCode":"J05AP.26-G4-E","treatmentState":"0","startDate":"2026-12-10","endDate":"2027-03-04"}}`

func TestTreatmentFieldsAndValidation(t *testing.T) {
	op, _ := findOperation("tratament", "sendTreatmentForm")
	args, err := treatmentFields(json.RawMessage(treatmentTestFields))
	if err != nil {
		t.Fatal(err)
	}
	if err = validateParameters(op, args); err != nil {
		t.Fatal(err)
	}
	if err = validateSchema(context.Background(), op.RequestSchema, []byte(args["xmlForm"])); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ old, new string }{
		{`schemaCode="J05AP.26-G4-E"`, ``}, {`treatmentState="0"`, `treatmentState="3"`}, {`pid="1000000000000"`, `pid="12"`}, {`medicalSheetDate="2026-12-10"`, `medicalSheetDate="invalid"`},
	} {
		if err = validateSchema(context.Background(), op.RequestSchema, []byte(strings.Replace(treatmentTestXML, tc.old, tc.new, 1))); err == nil {
			t.Fatal("invalid XSD accepted", tc)
		}
	}
	for _, key := range []string{"formTypeCode", "providerCode", "cid"} {
		bad := sampleParameters(op)
		bad[key] = "different"
		if validateParameters(op, bad) == nil {
			t.Fatal("mismatch accepted", key)
		}
	}
	if _, err = treatmentFields(json.RawMessage(strings.Replace(treatmentTestFields, `"providerName":"Test"`, `"unknown":"Test"`, 1))); err == nil {
		t.Fatal("unknown field accepted")
	}
	args["xmlForm"] = `<!DOCTYPE request [<!ENTITY x SYSTEM "file:///etc/passwd">]>` + treatmentTestXML
	if validateParameters(op, args) == nil {
		t.Fatal("DTD accepted")
	}
}

type treatmentBackend struct {
	posts      atomic.Int32
	fail       bool
	invalidPDF bool
}

func (b *treatmentBackend) Validate(ctx context.Context, s string, data []byte) error {
	return validateSchema(ctx, s, data)
}
func (b *treatmentBackend) Do(_ context.Context, method, address string, h http.Header, data []byte) (int, http.Header, []byte, error) {
	if strings.Contains(address, "/OCSP/") {
		return 200, http.Header{"Oscp_response": []string{"test-session"}}, nil, nil
	}
	b.posts.Add(1)
	if b.fail {
		return 0, nil, nil, errors.New("connection lost after submission")
	}
	root, _ := parseXML(data)
	name := root.child("Body").Children[0].XMLName.Local
	value := "REF-123"
	if name != "sendTreatmentForm" {
		value = base64.StdEncoding.EncodeToString([]byte("%PDF-1.4\nsynthetic test\n%%EOF"))
		if b.invalidPDF {
			value = "not-pdf"
		}
	}
	return 200, nil, []byte(`<s:Envelope xmlns:s="` + soapNS + `"><s:Body><m:` + name + `Response xmlns:m="` + treatmentNS + `"><` + name + `Return>` + value + `</` + name + `Return></m:` + name + `Response></s:Body></s:Envelope>`), nil
}

func TestTreatmentLifecycle(t *testing.T) {
	b := &treatmentBackend{}
	m, rt := serviceTestModule(t, b)
	call := func(method, path string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/siui/"+path, strings.NewReader(string(body)))
		r.Header.Set("Authorization", "test-local-session")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		rt.mux.ServeHTTP(w, r)
		return w
	}
	// Query through the authenticated route so the test follows the actual owner mapping.
	waitHTTP := func(id string) serviceCall {
		for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
			w := call("GET", "calls/"+id, nil)
			var v struct {
				Call serviceCall `json:"call"`
			}
			_ = json.Unmarshal(w.Body.Bytes(), &v)
			if v.Call.Status != "" && v.Call.Status != "queued" && v.Call.Status != "running" {
				return v.Call
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("call timed out")
		return serviceCall{}
	}
	payload := []byte(`{"operation_id":"treatment-send","fields":` + treatmentTestFields + `}`)
	w := call("POST", "tratament/sendTreatmentForm", payload)
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	var reply struct {
		Call serviceCall `json:"call"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	c := waitHTTP(reply.Call.ID)
	if c.Status != "completed" || !strings.Contains(string(c.Result), `"refID":"REF-123"`) {
		t.Fatal(c)
	}
	if w = call("POST", "tratament/sendTreatmentForm", payload); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if b.posts.Load() != 1 {
		t.Fatal("duplicate submit")
	}
	for _, op := range treatmentOperations() {
		if op.Name == "sendTreatmentForm" {
			continue
		}
		args := sampleParameters(op)
		args["refID"] = "REF-123"
		body, _ := json.Marshal(map[string]any{"operation_id": op.Name, "parameters": args})
		w = call("POST", "tratament/"+op.Name, body)
		if w.Code != 202 {
			t.Fatal(w.Code, w.Body.String())
		}
		_ = json.Unmarshal(w.Body.Bytes(), &reply)
		c = waitHTTP(reply.Call.ID)
		if c.Status != "completed" {
			t.Fatal(c)
		}
		w = call("GET", "calls/"+c.ID+"/file?offset=0", nil)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		data, e := os.ReadFile(existingDownloadPath(m.cfg.Database, c.ID))
		if e != nil || string(data) != "%PDF-1.4\nsynthetic test\n%%EOF" {
			t.Fatal("original CNAS PDF bytes were not preserved", e)
		}
		var chunk struct {
			Data string `json:"data_base64"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &chunk); err != nil {
			t.Fatal(err)
		}
		downloaded, err := base64.StdEncoding.DecodeString(chunk.Data)
		if err != nil || string(downloaded) != string(data) {
			t.Fatal("download changed original PDF", err)
		}
		if !strings.Contains(string(c.Result), `"document_source":"cnas"`) {
			t.Fatal("missing PDF provenance")
		}
		if op.Name == "confirmTreatmentForm" && !strings.Contains(string(c.Result), `"state":"confirmed"`) {
			t.Fatal("missing confirmation state")
		}
	}
	invalid := strings.Replace(string(payload), `"pid":"1000000000000"`, `"pid":"12"`, 1)
	before := b.posts.Load()
	w = call("POST", "tratament/sendTreatmentForm", []byte(invalid))
	if w.Code != 400 || b.posts.Load() != before {
		t.Fatal("invalid form reached CNAS", w.Code)
	}
}

func TestTreatmentNoSubmissionOnInvalidXML(t *testing.T) {
	b := &treatmentBackend{}
	c := client{backend: b}
	op, _ := findOperation("tratament", "sendTreatmentForm")
	args := sampleParameters(op)
	args["xmlForm"] = strings.Replace(treatmentTestXML, `schemaCode="J05AP.26-G4-E"`, "", 1)
	_, submitted, err := c.invokeOperation(context.Background(), op, args)
	if err == nil || submitted || b.posts.Load() != 0 {
		t.Fatal("invalid request submitted", err)
	}
}

func TestTreatmentFailureAndAccess(t *testing.T) {
	for _, mode := range []string{"transport", "invalid-pdf"} {
		t.Run(mode, func(t *testing.T) {
			b := &treatmentBackend{fail: mode == "transport", invalidPDF: mode == "invalid-pdf"}
			m, _ := serviceTestModule(t, b)
			op, _ := findOperation("tratament", "confirmTreatmentForm")
			payload, _ := json.Marshal(map[string]any{"operation_id": "confirm-failure", "parameters": sampleParameters(op)})
			invoke := func(admin bool) *httptest.ResponseRecorder {
				r := httptest.NewRequest("POST", "/api/siui/tratament/confirmTreatmentForm", strings.NewReader(string(payload)))
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				m.serviceHTTP(w, r, "tratament/confirmTreatmentForm", "owner", admin)
				return w
			}
			if w := invoke(false); w.Code != 403 {
				t.Fatal("non-admin mutation allowed", w.Code)
			}
			w := invoke(true)
			if w.Code != 202 {
				t.Fatal(w.Code, w.Body.String())
			}
			var reply struct {
				Call serviceCall `json:"call"`
			}
			_ = json.Unmarshal(w.Body.Bytes(), &reply)
			for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
				c, e := readServiceCall(m.db, "owner", reply.Call.ID)
				if e == nil && c.Status == "unknown" {
					if b.posts.Load() != 1 {
						t.Fatal("write retried")
					}
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatal("ambiguous write did not remain unknown")
		})
	}
}
