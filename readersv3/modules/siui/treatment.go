package siui

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const treatmentNS = "http://specialFiles.webservices.utils.svapnt.siveco.ro"

func treatmentForm() *docMedFormNode {
	data, _ := assets.ReadFile("assets/treatment_form.json")
	var model docMedFormNode
	_ = json.Unmarshal(data, &model)
	return &model
}

// Contracts from CNAS DefinitiiServiciiWeb-14.10.2026/SiuiTreatmentFormWS.wsdl.
func treatmentOperations() []Operation {
	var out []Operation
	for _, spec := range []struct {
		name, label, params string
		mutating            bool
	}{
		{"sendTreatmentForm", "Transmitere formular de tratament", "formTypeCode providerCode cid xmlForm", true},
		{"confirmTreatmentForm", "Confirmare și începere tratament", "formTypeCode providerCode stencilNo cid refID", true},
		{"interruptTreatmentForm", "Întrerupere tratament", "formTypeCode providerCode stencilNo cid refID", true},
		{"interruptTreatmentFormWithReason", "Întrerupere tratament cu motiv", "formTypeCode providerCode stencilNo cid refID interruptionReasonCode", true},
		{"getJustificationTreatmentForm", "Preluare raport de confirmare / întrerupere", "formTypeCode providerCode cid fromDate toDate refID", false},
	} {
		op := Operation{Name: spec.name, Label: spec.label, Group: "tratament", Service: "SiuiTreatmentFormWS", Namespace: treatmentNS, Style: "rpc", Mutating: spec.mutating}
		for _, name := range strings.Fields(spec.params) {
			typ := "string"
			if name == "fromDate" || name == "toDate" {
				typ = "dateTime"
			}
			op.Parameters = append(op.Parameters, Parameter{Name: name, Type: typ})
		}
		op.Download = op.Name != "sendTreatmentForm"
		if op.Name == "sendTreatmentForm" {
			op.Form = treatmentForm()
			op.RequestSchema = "TherapeuticalFormRequest.xsd"
			op.RequestElement = "request"
		}
		out = append(out, op)
	}
	return out
}

func treatmentFields(raw json.RawMessage) (map[string]string, error) {
	text, err := buildStructuredRequest(treatmentForm(), raw, "Formular de tratament", piasNS, maxData)
	if err != nil {
		return nil, err
	}
	root, err := parseXML([]byte(text))
	if err != nil {
		return nil, err
	}
	return map[string]string{"formTypeCode": root.attr("formType"), "providerCode": root.attr("providerCode"), "cid": root.child("therapeuticalForm").attr("cid"), "xmlForm": text}, nil
}

func validateTreatmentParameters(op Operation, args map[string]string) error {
	for _, p := range op.Parameters {
		if strings.TrimSpace(args[p.Name]) == "" {
			return fmt.Errorf("%s is required", p.Name)
		}
	}
	if op.Name != "sendTreatmentForm" {
		return nil
	}
	root, err := parseXML([]byte(args["xmlForm"]))
	if err != nil {
		return err
	}
	if root.XMLName.Local != "request" || root.XMLName.Space != piasNS || len(root.Children) != 1 || root.Children[0].XMLName.Local != "therapeuticalForm" || root.Children[0].XMLName.Space != piasNS {
		return errors.New("expected request with one therapeuticalForm in PIAS namespace")
	}
	form := root.Children[0]
	if root.attr("formType") != args["formTypeCode"] || root.attr("providerCode") != args["providerCode"] || form.attr("cid") != args["cid"] {
		return errors.New("formTypeCode, providerCode and cid must match xmlForm")
	}
	if start, e := time.Parse("2006-01-02", form.attr("startDate")); e == nil {
		if end, e := time.Parse("2006-01-02", form.attr("endDate")); e == nil && end.Before(start) {
			return errors.New("endDate must not precede startDate")
		}
	}
	return nil
}

func (m *Module) storeTreatmentResult(job serviceWork, values []string, result map[string]any) error {
	if len(values) != 1 || strings.TrimSpace(values[0]) == "" {
		return errors.New("CNAS treatment response is empty or invalid")
	}
	if job.Operation.Name == "sendTreatmentForm" {
		result["treatment"] = map[string]any{"refID": values[0], "formTypeCode": job.Parameters["formTypeCode"], "providerCode": job.Parameters["providerCode"], "cid": job.Parameters["cid"]}
		return nil
	}
	data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(values[0]), ""))
	if err != nil || len(data) > maxDownload || !bytes.HasPrefix(data, []byte("%PDF-")) {
		return errors.New("CNAS treatment response must be a Base64 PDF")
	}
	path := datedDownloadPath(job.Config.Database, job.ID, time.Now().UTC())
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return errors.New("cannot create treatment PDF directory")
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		return errors.New("cannot persist treatment PDF")
	}
	result["values"] = []string{}
	state := "justification"
	if job.Operation.Name == "confirmTreatmentForm" {
		state = "confirmed"
	} else if strings.HasPrefix(job.Operation.Name, "interruptTreatmentForm") {
		state = "interrupted"
	}
	// Keep the exact CNAS bytes; consumers must never rebuild the confirmation.
	result["treatment"] = map[string]any{"refID": job.Parameters["refID"], "state": state, "document_source": "cnas"}
	result["file"] = map[string]any{"filename": job.Operation.Name + ".pdf", "size": len(data), "content_type": "application/pdf", "chunk_size": downloadChunk, "path": "/api/siui/calls/" + job.ID + "/file"}
	return nil
}
