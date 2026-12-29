package siui

import (
	"fmt"
	"strings"
)

// Barcode attribute names are contextual: PD.CT is citizenship, P.CT is the
// contract type, and PD.DT is duration whereas D.DT is the diagnosis type.
// Keep validation read-only and preserve the schema/mapping rejection below it.
func prescriptionPrintFields(data []byte) error {
	root, err := parseXML(data)
	if err != nil {
		return err
	}
	if root.XMLName.Local != "P" || root.XMLName.Space != "http://www.cnas.ro/pel/1.0" {
		return nil // The existing schema/root validation handles other documents.
	}
	labels := map[string]string{
		"P.SC": "Seria rețetei", "P.SN": "Numărul rețetei", "P.PS": "Parafa medicului",
		"P.CC": "CUI furnizor", "P.CN": "Numărul contractului CAS", "P.CT": "Tipul contractului CAS",
		"P.OU": "Casa de asigurări", "P.ID": "Data rețetei",
		"PD.CD": "CID pacient", "PD.FN": "Prenume pacient", "PD.LN": "Nume pacient",
		"PD.CT": "Cetățenia pacientului", "PD.MR": "Numărul de înregistrare în registrul de consultații (numar_registru_cons)",
		"PD.S": "Sursa rețetei", "PD.PT": "Categoria pacientului", "PD.DT": "Numărul zilelor de tratament",
		"D.AS": "Cod substanță activă", "D.C": "Concentrație", "D.PF": "Forma farmaceutică",
		"D.LT": "Lista de compensare", "D.DT": "Tipul diagnosticului (acut / subacut / cronic)",
		"D.BP": "Prescriere conform protocolului (rm_pe_protocol)", "D.TM": "Numărul lunilor de tratament pentru teste",
		"D.Q": "Cantitatea prescrisă", "D.DC": "Cod diagnostic", "D.TD": "Numărul zilelor de tratament",
	}
	required := map[string][]string{
		"P":  {"SC", "SN", "PS", "CC", "CN", "CT", "OU", "ID"},
		"PD": {"CD", "FN", "LN", "CT", "MR", "S", "PT"},
		"D":  {"AS", "C", "PF", "LT"},
	}
	var issues []string
	check := func(n node, position int) {
		seen := map[string]bool{}
		add := func(field string) {
			if seen[field] {
				return
			}
			seen[field] = true
			key := n.XMLName.Local + "." + field
			label := labels[key]
			if label == "" {
				label = "Câmp CNAS"
			}
			prefix := ""
			if position > 0 {
				prefix = fmt.Sprintf("Medicamentul %d: ", position)
			}
			issues = append(issues, prefix+label+" ["+key+"]")
		}
		for _, field := range required[n.XMLName.Local] {
			if strings.TrimSpace(n.attr(field)) == "" {
				add(field)
			}
		}
		for _, attr := range n.Attrs {
			if strings.Contains(attr.Value, "???") {
				add(attr.Name.Local)
			}
		}
	}
	check(root, 0)
	position := 0
	for _, child := range root.Children {
		if child.XMLName.Local == "PD" {
			check(child, 0)
		}
		if child.XMLName.Local == "D" {
			position++
			check(child, position)
		}
	}
	if len(issues) > 0 {
		return fmt.Errorf("Rețeta nu poate fi tipărită. Câmpuri lipsă sau cu mapare CNAS necompletată: %s. Completați datele și reîncercați tipărirea.", strings.Join(issues, "; "))
	}
	return nil
}
