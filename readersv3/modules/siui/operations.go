package siui

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Parameter struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable bool   `json:"nullable,omitempty"`
}
type Operation struct {
	Form            *docMedFormNode `json:"form,omitempty"`
	RequestExample  string          `json:"request_example,omitempty"`
	RequestElement  string          `json:"request_element,omitempty"`
	ResponseElement string          `json:"response_element,omitempty"`
	RequestSchema   string          `json:"request_schema,omitempty"`
	ResponseSchema  string          `json:"response_schema,omitempty"`
	EndpointPath    string          `json:"endpoint_path,omitempty"`
	Label           string          `json:"label"`
	Name            string          `json:"name"`
	Group           string          `json:"group"`
	Service         string          `json:"service"`
	Namespace       string          `json:"namespace"`
	Style           string          `json:"style"`
	Parameters      []Parameter     `json:"parameters"`
	Mutating        bool            `json:"mutating"`
	Download        bool            `json:"download"`
}

func operations() []Operation {
	b, _ := assets.ReadFile("assets/operations.json")
	var out []Operation
	_ = json.Unmarshal(b, &out)
	out = append(out, docMedOperations()...)
	return append(out, treatmentOperations()...)
}
func findOperation(group, name string) (Operation, bool) {
	for _, op := range operations() {
		if op.Group == group && op.Name == name {
			return op, true
		}
	}
	return Operation{}, false
}
func validateParameters(op Operation, args map[string]string, nullParameters ...string) error {
	for _, name := range nullParameters {
		allowed := false
		for _, p := range op.Parameters {
			if p.Name == name && p.Nullable {
				allowed = true
			}
		}
		if !allowed {
			return fmt.Errorf("parameter %s does not accept null", name)
		}
	}
	if len(args) != len(op.Parameters) {
		return errors.New("supply exactly the parameters listed in the operation catalogue")
	}
	for _, p := range op.Parameters {
		v, ok := args[p.Name]
		if !ok {
			return fmt.Errorf("missing parameter %s", p.Name)
		}
		limit := maxData
		if op.Group == "docmed" {
			limit = docMedXMLLimit
		}
		if op.Group == "general" && op.Name == "sendReport" && p.Name == "reportXML" {
			if len(v) > maxReportParameter {
				return errors.New("reportXML exceeds signed report size limit")
			}
			if err := validateReportArchive(v); err != nil {
				return err
			}
			continue
		}
		if len(v) > limit {
			return fmt.Errorf("parameter %s exceeds %d bytes", p.Name, limit)
		}
		switch p.Type {
		case "dateTime":
			valid := false
			for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05"} {
				if _, err := time.Parse(layout, v); err == nil {
					valid = true
				}
			}
			if !valid {
				return fmt.Errorf("%s must be an XML dateTime, e.g. 2026-10-05T00:00:00+03:00", p.Name)
			}
		case "boolean":
			if v != "true" && v != "false" && v != "1" && v != "0" {
				return fmt.Errorf("%s must be an XML boolean string: true, false, 1 or 0", p.Name)
			}
		case "int":
			if _, err := strconv.ParseInt(v, 10, 32); err != nil {
				return fmt.Errorf("%s must be a signed 32-bit integer string", p.Name)
			}
		}
		if strings.HasSuffix(strings.ToLower(p.Name), "xml") {
			if _, err := parseXMLLimit([]byte(v), limit); err != nil {
				return fmt.Errorf("%s: %w", p.Name, err)
			}
		}
	}
	if op.Group == "docmed" {
		root, err := parseXMLLimit([]byte(args["requestXml"]), docMedXMLLimit)
		if err != nil {
			return err
		}
		if root.XMLName.Local != op.RequestElement || root.XMLName.Space != docMedNS {
			return fmt.Errorf("expected %s in namespace %s", op.RequestElement, docMedNS)
		}
	}
	if op.Group == "tratament" {
		if err := validateTreatmentParameters(op, args); err != nil {
			return err
		}
	}
	if op.Name == "validateReport" {
		profile, ok := validationReportProfiles[args["reportType"]]
		if !ok || args["requestType"] != profile.requestType {
			return errors.New("unsupported or mismatched validateReport reportType/requestType")
		}
		root, _ := parseXML([]byte(args["reportXml"]))
		if root.attr("reportType") != args["reportType"] {
			return errors.New("XML reportType must match reportType")
		}
	}
	return nil
}
func operationEnvelope(op Operation, args map[string]string, nullParameters ...string) []byte {
	var b bytes.Buffer
	b.WriteString(`<soap:Envelope xmlns:soap="` + soapNS + `" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema"><soap:Body>`)
	if op.Style == "rpc" {
		b.WriteString(`<m:` + op.Name + ` xmlns:m="` + op.Namespace + `" soap:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">`)
	} else {
		b.WriteString(`<` + op.Name + ` xmlns="` + op.Namespace + `">`)
	}
	for _, p := range op.Parameters {
		isNull := false
		for _, name := range nullParameters {
			if name == p.Name {
				isNull = true
			}
		}
		if isNull {
			b.WriteString("<" + p.Name + ` xsi:nil="true"/>`)
			continue
		}
		b.WriteString("<" + p.Name)
		if op.Style == "rpc" {
			b.WriteString(` xsi:type="xsd:` + p.Type + `"`)
		}
		b.WriteString(">")
		_ = xml.EscapeText(&b, []byte(args[p.Name]))
		b.WriteString("</" + p.Name + ">")
	}
	if op.Style == "rpc" {
		b.WriteString("</m:" + op.Name + ">")
	} else {
		b.WriteString("</" + op.Name + ">")
	}
	b.WriteString("</soap:Body></soap:Envelope>")
	return b.Bytes()
}

// Resolve only local Axis references. Return exact string values, including XML,
// file locations, empty strings and numeric cancellation/report receipts.
func operationValues(op Operation, data []byte) ([]string, error) {
	root, e := parseXML(data)
	if e != nil {
		return nil, e
	}
	if root.XMLName.Local != "Envelope" || root.XMLName.Space != soapNS {
		return nil, errors.New("invalid SOAP envelope")
	}
	body := root.child("Body")
	if body.XMLName.Space != soapNS {
		return nil, errors.New("invalid SOAP body")
	}
	if f := body.child("Fault"); f.XMLName.Local != "" {
		code := f.child("faultcode").Text
		message := f.child("faultstring").Text
		return nil, fmt.Errorf("CNAS SOAP fault %s: %s", code, message)
	}
	resp := body.child(op.Name + "Response")
	if resp.XMLName.Space != op.Namespace {
		return nil, errors.New("unexpected SOAP response operation")
	}
	var walk func(node, int) ([]string, error)
	walk = func(n node, depth int) ([]string, error) {
		if depth > 8 {
			return nil, errors.New("cyclic or deep SOAP reference")
		}
		if ref := n.attr("href"); ref != "" {
			if !strings.HasPrefix(ref, "#") {
				return nil, errors.New("external SOAP reference rejected")
			}
			var found []node
			for _, v := range body.Children {
				if v.attr("id") == ref[1:] {
					found = append(found, v)
				}
			}
			if len(found) != 1 {
				return nil, errors.New("ambiguous SOAP reference")
			}
			return walk(found[0], depth+1)
		}
		if len(n.Children) == 0 {
			return []string{n.Text}, nil
		}
		var out []string
		for _, v := range n.Children {
			values, err := walk(v, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, values...)
		}
		return out, nil
	}
	var values []string
	for _, n := range resp.Children {
		if n.XMLName.Local != op.Name+"Return" {
			return nil, errors.New("unexpected SOAP result element")
		}
		v, e := walk(n, 0)
		if e != nil {
			return nil, e
		}
		values = append(values, v...)
	}
	if len(values) == 0 {
		return nil, errors.New("missing SOAP result")
	}
	return values, nil
}

// Hospital routing codes: local CNAS PIAS interface specification 3.7.34,
// 20.10.2026, printed pp.67-68 (docs/CNAS/Specificatie Interfatare PIAS -
// Aplicatii_de_Raportare_pentru_Furnizori.pdf).
// A hospital profile is explicit; a generic HSP or SPT value is not enough.
var validationReportProfiles = map[string]struct{ requestType, schema string }{
	"CLIN":     {"RQ_CLIN_SRV", "ClinicSpecialityServicesValidate"},
	"PARA":     {"RQ_PARA_SRV", "ParaclinicServicesValidate"},
	"SPT_ACUT": {"RQ_SPT_ACUTE", "HospitalAcutePatientsValidate"},
	"SPT_CHR":  {"RQ_SPT_CHRONIC", "HospitalChronicPatientsValidate"},
	"SPT_DRG":  {"RQ_SPT_DRG", "HospitalDRGPatientsValidate"},
	"SPT_PAL":  {"RQ_SPT_PAL", "HospitalPaliativePatientsValidate"},
}

func operationSchema(op Operation, args map[string]string) string {
	switch op.Name {
	case "sendTreatmentForm":
		return "TherapeuticalFormRequest.xsd"
	case "validateReport":
		if profile, ok := validationReportProfiles[args["reportType"]]; ok {
			return profile.schema + "Request.xsd"
		}
		return ""
	case "validatePrescription":
		return "PhysicianPrescriptionsValidateRequest.xsd"
	case "validateClinicReferral", "validateLabReferral":
		return "PhysicianReferralsValidateRequest.xsd"
	case "processPrescribedPrescription":
		return "PhysicianDrugPERequest.xsd"
	case "processHospitalPrescription":
		return "HospitalRegisterPERequest.xsd"
	case "getPrescriptionsSeriesNo":
		return "getPrescriptionsSeriesNoRequest.xsd"
	case "getPrescribedPrescriptionsForCid":
		return "getPrescribedPrescriptionsForCidRequest.xsd"
	case "validateSickLeave":
		return "PhysicianCertificatesValidateRequest.xsd"
	}
	return ""
}
func (c *client) invokeOperation(ctx context.Context, op Operation, args map[string]string, nullParameters ...string) (values []string, submitted bool, err error) {
	if op.Group == "docmed" {
		return c.invokeDocMed(ctx, op, args, nullParameters...)
	}
	address := ""
	defer func() { err = withConnectionError(address, err) }()
	if err = validateParameters(op, args, nullParameters...); err != nil {
		return
	}
	if schema := operationSchema(op, args); schema != "" {
		if err = c.backend.Validate(ctx, schema, []byte(xmlParameter(args))); err != nil {
			return
		}
	}
	if op.Name == "processPrescribedPrescription" {
		if err = c.preparePrescriptionSubmission(ctx); err != nil {
			return
		}
	}
	h, e := c.sessionHeaders(ctx)
	if e != nil {
		return nil, false, e
	}
	defer func() {
		if err != nil {
			message := err.Error()
			for _, secret := range []string{c.cfg.Licence, h.Get("OSCP_RESPONSE")} {
				if secret != "" {
					message = strings.ReplaceAll(message, secret, "[redacted]")
				}
			}
			err = errors.New(message)
		}
	}()
	base := c.cfg.serviceBaseURL(op.Service)
	if e = ctx.Err(); e != nil {
		return nil, false, e
	}
	address = strings.TrimRight(base, "/") + "/svapntws/services/" + op.Service
	if c.prescriptionSubmission != nil {
		c.prescriptionSubmission.SubmittedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	status, responseHeaders, data, e := c.backend.Do(ctx, "POST", address, h, operationEnvelope(op, args, nullParameters...))
	c.recordPrescriptionResponse(status, responseHeaders.Get("Content-Type"), data)
	submitted = op.Mutating
	if e != nil {
		if connectionFailedBeforeSend(e) {
			submitted = false
		}
		return nil, submitted, e
	}
	if status != 200 && status != 500 {
		return nil, submitted, fmt.Errorf("CNAS HTTP %d", status)
	}
	values, e = operationValues(op, data)
	if e != nil {
		return nil, submitted, e
	}
	if status != 200 {
		return nil, submitted, fmt.Errorf("CNAS HTTP %d", status)
	}
	if op.Name == "getEInvoiceId" && len(values) > 1 {
		// The legacy response is [ID, error]; the three-value response has data
		// in the first two positions and the validation message in the third.
		message := values[len(values)-1]
		if strings.TrimSpace(message) != "" {
			return nil, false, fmt.Errorf("CNAS getEInvoiceId: %s", message)
		}
	}
	return values, submitted, nil
}
func downloadAddress(raw, base string) (string, error) {
	origin, e := url.Parse(base)
	if e != nil {
		return "", e
	}
	ref, e := url.Parse(raw)
	if e != nil {
		return "", e
	}
	u := origin.ResolveReference(ref)
	if u.Scheme != "https" || !strings.EqualFold(u.Host, origin.Host) || u.User != nil || u.Fragment != "" || strings.Contains(u.Path, "\\") {
		return "", errors.New("download must remain on configured CNAS HTTPS origin")
	}
	return u.String(), nil
}

func xmlParameter(args map[string]string) string {
	for _, k := range []string{"reportXml", "requestXml", "reportXML", "xmlForm"} {
		if v, ok := args[k]; ok {
			return v
		}
	}
	return ""
}

func (s settings) serviceBaseURL(service string) string {
	if _, ok := s.docMedEndpoints()[service]; ok {
		if s.DocMedBaseURL != "" {
			return s.DocMedBaseURL
		}
		return DefaultDocMedBaseURL
	}
	if service == "EPrescriptionWS" {
		return s.PEBaseURL
	}
	if service == "SiuiEInvoiceWS" && s.EInvoiceBaseURL != "" {
		return s.EInvoiceBaseURL
	}
	return s.BaseURL
}
