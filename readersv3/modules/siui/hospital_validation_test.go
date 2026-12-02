package siui

import (
	"context"
	"strings"
	"testing"
)

func TestHospitalValidationProfilesUseExactRequestAndResponseSchemas(t *testing.T) {
	op, _ := findOperation("general", "validateReport")
	// Independent expected values from the local 2026 CNAS protocol table.
	for report, expected := range map[string]struct{ request, schema string }{
		"SPT_ACUT": {"RQ_SPT_ACUTE", "HospitalAcutePatientsValidate"},
		"SPT_CHR":  {"RQ_SPT_CHRONIC", "HospitalChronicPatientsValidate"},
		"SPT_DRG":  {"RQ_SPT_DRG", "HospitalDRGPatientsValidate"},
		"SPT_PAL":  {"RQ_SPT_PAL", "HospitalPaliativePatientsValidate"},
	} {
		t.Run(report, func(t *testing.T) {
			profile := validationReportProfiles[report]
			if profile.requestType != expected.request || profile.schema != expected.schema {
				t.Fatal("hospital profile differs from CNAS specification")
			}
			xml := `<request xmlns="http://www.cnas.ro/siui/2.0" AppKey="WiseMED" providerCode="123" providerName="Test" insuranceHouse="CAS-B" contractNo="C1" contractType="SPT" reportDate="2026-12-01" reportType="` + report + `"><PidLists><PidList AppID="hospital-1" pid="1234567890123" internmentDate="2026-12-01" hospitalDeptCode="1010" sheetNo="1" case_id="A7B8C9D0-1234-4ABC-8DEF-0123456789AB" internmentCriteriaCode="1" birthDate="1980-01-01"/></PidLists></request>`
			args := map[string]string{"reportType": report, "requestType": profile.requestType, "reportXml": xml}
			if err := validateParameters(op, args); err != nil {
				t.Fatal(err)
			}
			if resultFileSchema("validateReport", args) != profile.schema+"Response.xsd" {
				t.Fatal("wrong response schema")
			}
			if operationSchema(op, args) != profile.schema+"Request.xsd" {
				t.Fatal("wrong request schema")
			}
			if err := validateSchema(context.Background(), operationSchema(op, args), []byte(xml)); err != nil {
				t.Fatal(err)
			}
			response := `<response xmlns="http://www.cnas.ro/siui/2.0" validationDate="2026-12-02T00:00:00" state="1"><PidLists><PidList AppID="hospital-1" state="1"/></PidLists></response>`
			if err := validateSchema(context.Background(), resultFileSchema("validateReport", args), []byte(response)); err != nil {
				t.Fatal("bundled response schema/dependencies unusable:", err)
			}
			if err := validateSchema(context.Background(), resultFileSchema("validateReport", args), []byte(strings.Replace(response, `state="1"`, `state="9"`, 1))); err == nil {
				t.Fatal("invalid CNAS feedback state accepted")
			}
			args["requestType"] = "RQ_PARA_SRV"
			if validateParameters(op, args) == nil {
				t.Fatal("wrong hospital request type accepted")
			}
			if err := validateSchema(context.Background(), profile.schema+"Request.xsd", []byte(strings.Replace(xml, "A7B8C9D0-1234-4ABC-8DEF-0123456789AB", "short", 1))); err == nil {
				t.Fatal("invalid case ID accepted")
			}
		})
	}
	for _, report := range []string{"HSP", "SPT", "SPT_SPZ", "UNKNOWN"} {
		if validateParameters(op, map[string]string{"reportType": report, "requestType": "RQ_" + report, "reportXml": `<request reportType="` + report + `"/>`}) == nil {
			t.Fatal("ambiguous/unsupported hospital profile accepted", report)
		}
	}
}
