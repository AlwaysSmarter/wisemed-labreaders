package siuidata

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

var priceDecimal = regexp.MustCompile(`^\d+(\.\d+)?$`)

const priceMaxRows = 2000

func openPriceWorkbook(data []byte) (*excelize.File, error) {
	// Bound decompressed XML before Excelize loads it. XLSM, macros and external
	// links are not needed for this narrowly defined price export workflow.
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		return nil, fmt.Errorf("încărcați un fișier .xlsx valid")
	}
	var total uint64
	for _, f := range z.File {
		if f.UncompressedSize64 > 64<<20 {
			return nil, fmt.Errorf("fișier Excel prea mare")
		}
		total += f.UncompressedSize64
		if total > 128<<20 {
			return nil, fmt.Errorf("fișier Excel prea mare")
		}
		if strings.Contains(f.Name, "vbaProject") || strings.HasPrefix(f.Name, "xl/externalLinks/") {
			return nil, fmt.Errorf("folosiți exportul .xlsx fără macrocomenzi sau legături externe")
		}
	}
	return excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: 128 << 20, UnzipXMLSizeLimit: 64 << 20})
}

// Stream rows with limits, including sparse row indexes, before materializing
// cells. A small ZIP with a far-away cell must not allocate a huge worksheet.
func priceReadRows(f *excelize.File, sheet string, limit int) ([][]string, error) {
	iter, e := f.Rows(sheet)
	if e != nil {
		return nil, e
	}
	defer iter.Close()
	out := [][]string{}
	for iter.Next() {
		if len(out) >= limit {
			return nil, fmt.Errorf("foaia %s depășește limita de %d rânduri", sheet, limit)
		}
		r, e := iter.Columns(excelize.Options{RawCellValue: true})
		if e != nil {
			return nil, e
		}
		if len(r) > 128 {
			return nil, fmt.Errorf("prea multe coloane în %s", sheet)
		}
		for _, v := range r {
			if len(v) > 8192 {
				return nil, fmt.Errorf("text prea lung în %s", sheet)
			}
		}
		out = append(out, r)
	}
	return out, iter.Error()
}

func splitPriceName(value string) (string, string) {
	i := strings.LastIndex(strings.ToLower(value), "(root")
	if i < 0 || !strings.HasSuffix(strings.TrimSpace(value), ")") {
		return strings.TrimSpace(value), ""
	}
	return strings.TrimSpace(value[:i]), strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(value[i+1:]), ")"))
}
func priceCell(row []string, col int) string {
	if col < 0 || col >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[col])
}
func readPriceWorkbook(data []byte, j *priceMatchJob) error {
	f, e := openPriceWorkbook(data)
	if e != nil {
		return e
	}
	defer f.Close()
	if index, _ := f.GetSheetIndex("SPECMED"); index >= 0 {
		values, err := priceReadRows(f, "SPECMED", 1000)
		if err != nil {
			return err
		}
		for _, r := range values {
			if n := priceCell(r, 0); n != "" {
				j.WiseSpecialties = append(j.WiseSpecialties, n)
			}
		}
	}
	j.sheet = "Preturi WiseMED"
	j.headers = map[string]int{}
	rows, e := priceReadRows(f, j.sheet, priceMaxRows+1)
	if e != nil || len(rows) < 2 {
		return fmt.Errorf("lipsește foaia «Preturi WiseMED» sau nu conține rânduri")
	}
	if len(rows) > priceMaxRows+1 {
		return fmt.Errorf("maximum %d rânduri de prețuri", priceMaxRows)
	}
	for i, h := range rows[0] {
		k := priceNorm(h)
		if _, exists := j.headers[k]; exists {
			switch k {
			case priceNorm("Serviciu Medical"), priceNorm("Unitate Decontare"), priceNorm("Unitate Medicala"), priceNorm("Pachet Asigurari"), priceNorm("Pret"), priceNorm("Punctaj"), priceNorm("Cod decontare"), priceNorm("Nume serviciu decontare"), priceNorm("Specializare Medic Consult"), priceNorm("Sterge"):
				return fmt.Errorf("coloană duplicată: %s", h)
			default:
				continue // Legacy contrast headers repeat; they are preserved, never interpreted.
			}
		}
		j.headers[k] = i
	}
	for _, h := range []string{"Serviciu Medical", "Unitate Decontare", "Unitate Medicala", "Pachet Asigurari", "Pret", "Punctaj", "Cod decontare", "Nume serviciu decontare"} {
		if _, ok := j.headers[priceNorm(h)]; !ok {
			return fmt.Errorf("lipsește coloana %s", h)
		}
	}
	get := func(row []string, h string) string {
		col, ok := j.headers[priceNorm(h)]
		if !ok {
			return ""
		}
		return priceCell(row, col)
	}
	contexts := map[string]string{}
	seen := map[string]bool{}
	for i, row := range rows[1:] {
		value := get(row, "Serviciu Medical")
		if value == "" {
			continue
		}
		if get(row, "Sterge") != "" {
			return fmt.Errorf("rândul %d este marcat pentru ștergere; eliminați marcajul înainte de potrivire", i+2)
		}
		name, path := splitPriceName(value)
		if path == "" {
			return fmt.Errorf("rândul %d: lipsește calea (Root>...) din Serviciu Medical", i+2)
		}
		payer, unit, pack := get(row, "Unitate Decontare"), get(row, "Unitate Medicala"), get(row, "Pachet Asigurari")
		if payer == "" || unit == "" {
			return fmt.Errorf("rândul %d: unitatea medicală și decontarea sunt obligatorii", i+2)
		}
		if strings.Contains(strings.ToUpper(payer), "-SPT") || strings.Contains(strings.ToUpper(payer), "-LAB") {
			return fmt.Errorf("rândul %d aparține SPT/LAB; încărcați numai prețuri CLIN", i+2)
		}
		if pack == "" {
			pack = "BAZA"
		}
		explicit := get(row, "Specializare Medic Consult")
		key := path + "\x1f" + unit + "\x1f" + payer + "\x1f" + pack + "\x1f" + explicit
		id, ok := contexts[key]
		if !ok {
			id = strconv.Itoa(len(j.Contexts))
			contexts[key] = id
			sp := priceInferSpecialty(explicit, j.Specialties)
			if sp == "" {
				sp = priceInferSpecialty(path, j.Specialties)
			}
			j.Contexts = append(j.Contexts, priceContext{Key: id, Path: path, Unit: unit, Payer: payer, Package: pack, Specialty: sp, WiseSpecialty: priceImportSpecialty(j, sp), PointsField: "points", IncludeConsults: true})
		}
		j.Rows = append(j.Rows, priceRow{OriginalCode: get(row, "Cod decontare"), Row: i + 2, Name: name, Context: id, Status: "pending"})
		seen[id+"|"+priceNorm(name)] = true
	}
	if len(j.Rows) == 0 {
		return fmt.Errorf("nu există servicii de procesat")
	}
	// The SM sheet is the existing WiseMED catalogue, including services whose
	// price rows were deleted. Account for it before declaring a CNAS code missing.
	if index, _ := f.GetSheetIndex("SM"); index >= 0 {
		catalog, e := priceReadRows(f, "SM", 10000)
		if e != nil {
			return e
		}
		if len(catalog) > 10000 {
			return fmt.Errorf("foaia SM depășește 10000 de servicii")
		}
		for _, row := range catalog {
			name, path := splitPriceName(priceCell(row, 0))
			for _, c := range j.Contexts {
				key := c.Key + "|" + priceNorm(name)
				if path != "" && priceNorm(c.Path) == priceNorm(path) && !seen[key] {
					j.Rows = append(j.Rows, priceRow{Name: name, Context: c.Key, CatalogOnly: true, Status: "pending"})
					seen[key] = true
				}
			}
		}
	}
	if len(j.Rows) > 5000 {
		return fmt.Errorf("maximum 5000 de servicii, incluzând foaia SM")
	}
	j.original = data
	return nil
}

func priceSet(f *excelize.File, sheet string, col, row int, value string) error {
	cell, _ := excelize.CoordinatesToCellName(col+1, row)
	return f.SetCellStr(sheet, cell, value)
}
func priceNumber(f *excelize.File, sheet string, col, row int, value string) error {
	cell, _ := excelize.CoordinatesToCellName(col+1, row)
	if value == "" {
		return f.SetCellStr(sheet, cell, "")
	}
	n, e := strconv.ParseFloat(value, 64)
	if e != nil {
		return e
	}
	return f.SetCellValue(sheet, cell, n)
}
func priceTable(f *excelize.File, name string, headers []string, rows [][]string) error {
	if _, e := f.NewSheet(name); e != nil {
		return e
	}
	for ri, row := range append([][]string{headers}, rows...) {
		for ci, v := range row {
			if e := priceSet(f, name, ci, ri+1, v); e != nil {
				return e
			}
		}
	}
	end, _ := excelize.CoordinatesToCellName(len(headers), len(rows)+1)
	last, _ := excelize.ColumnNumberToName(len(headers))
	style, e := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF"}, Fill: excelize.Fill{Type: "pattern", Color: []string{"087D80"}, Pattern: 1}, Alignment: &excelize.Alignment{WrapText: true, Vertical: "center"}})
	if e != nil {
		return e
	}
	if e = f.SetCellStyle(name, "A1", last+"1", style); e != nil {
		return e
	}
	if e = f.SetRowHeight(name, 1, 32); e != nil {
		return e
	}
	if e = f.SetColWidth(name, "A", last, 24); e != nil {
		return e
	}
	if e = f.SetPanes(name, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); e != nil {
		return e
	}
	return f.AutoFilter(name, "A1:"+end, nil)
}
func priceExport(j *priceMatchJob, kind string) ([]byte, error) {
	var f *excelize.File
	var e error
	if kind == "matched" {
		f, e = openPriceWorkbook(j.original)
	} else {
		f = excelize.NewFile()
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	if kind == "matched" {
		keep := map[int]priceRow{}
		for _, r := range j.Rows {
			if !r.CatalogOnly && (priceAccepted(j, r) || priceIgnored(j, r)) {
				keep[r.Row] = r
			}
		}
		rows, e := f.GetRows(j.sheet)
		if e != nil {
			return nil, e
		}
		for n := len(rows); n >= 2; n-- {
			r, ok := keep[n]
			if !ok {
				if e = f.RemoveRow(j.sheet, n); e != nil {
					return nil, e
				}
				continue
			}
			if priceIgnored(j, r) {
				continue
			}
			c := priceEffectiveContext(j, r)
			s, _ := priceServiceByCode(j, r.Code)
			points, lei, e := priceValues(s, c)
			if e != nil {
				return nil, e
			}
			for h, value := range map[string]string{"Cod decontare": s.Code, "Nume serviciu decontare": s.Name, "Pachet Asigurari": c.Package} {
				if e = priceSet(f, j.sheet, j.headers[priceNorm(h)], n, value); e != nil {
					return nil, e
				}
			}
			for h, value := range map[string]string{"Pret": lei, "Punctaj": points} {
				if e = priceNumber(f, j.sheet, j.headers[priceNorm(h)], n, value); e != nil {
					return nil, e
				}
			}
		}
		index, _ := f.GetSheetIndex(j.sheet)
		f.SetActiveSheet(index)
	} else if kind == "missing" {
		headers := []string{"TIP SERVICIU MEDICAL", "UNITATE MEDICALA", "UNITATE PLATA", "GRUP", "SPECIALIZARE", "COD", "DENUMIRE", "Medici-Pret1", "CodPret1", "Pret1", "Punctaj1", "PachetAsigurari1"}
		rows := [][]string{}
		for _, v := range priceMissingServices(j) {
			points, lei, e := priceValues(v.Service, v.Context)
			if e != nil {
				return nil, fmt.Errorf("%s / %s: %w", v.Context.Path, v.Service.Code, e)
			}
			typ := "Servicii aditionale"
			if v.Service.IsExam {
				typ = "Servicii consult"
			}
			specialty := v.Context.WiseSpecialty
			if specialty == "" {
				specialty = priceImportSpecialty(j, v.Context.Specialty)
			}
			if specialty == "" {
				return nil, fmt.Errorf("%s: selectați denumirea specialității WiseMED pentru import", v.Context.Path)
			}
			rows = append(rows, []string{typ, v.Context.Unit, v.Context.Payer, v.Context.Path, specialty, v.Service.Code, v.Service.Name, "", v.Service.Code, lei, points, v.Context.Package})
		}
		if e = priceTable(f, "ServiciiMedicale", headers, rows); e != nil {
			return nil, e
		}
		if e = f.DeleteSheet("Sheet1"); e != nil {
			return nil, e
		}
		for i, r := range rows {
			for _, c := range []int{9, 10} {
				if e = priceNumber(f, "ServiciiMedicale", c, i+2, r[c]); e != nil {
					return nil, e
				}
			}
		}
	} else {
		return nil, fmt.Errorf("export necunoscut")
	}
	// Original export columns remain untouched; decisions and provenance are kept
	// in separate sheets so the existing WiseMED price importer sees its own schema.
	audit := [][]string{}
	for _, r := range j.Rows {
		c := priceEffectiveContext(j, r)
		src := "Prețuri"
		if r.CatalogOnly {
			src = "Catalog SM"
		}
		audit = append(audit, []string{src, strconv.Itoa(r.Row), r.Name, c.Path, c.Specialty, r.Code, strconv.FormatFloat(r.Confidence, 'f', 1, 64), r.Status, r.Reason, c.PointsField, r.ProposedCode, r.Method})
	}
	if idx, _ := f.GetSheetIndex("Match review"); idx >= 0 {
		if e = f.DeleteSheet("Match review"); e != nil {
			return nil, e
		}
	}
	if e = priceTable(f, "Match review", []string{"Sursă", "Rând", "Serviciu WiseMED", "Grup", "Specialitate CNAS", "Cod selectat", "Certitudine AI (%)", "Stare", "Motiv", "Variantă punctaj", "Cod inițial", "Metodă"}, audit); e != nil {
		return nil, e
	}
	notes := [][]string{{"Catalog", "CLIN"}, {"Snapshot", j.Snapshot}, {"Valabil la", j.AsOf}, {"Data sursei", j.SourceDate}, {"Model", j.Model}, {"Prag (%)", strconv.FormatFloat(j.Threshold, 'f', 1, 64)}, {"Punctaje", "points / pointsSrg / pointsCtrl sunt distincte; punctele nu sunt convertite în lei."}, {"Revizuire", "Certitudinea AI este o estimare necalibrată. Selecția manuală nu înseamnă certitudine AI 100%."}, {"Servicii lipsă", "Se ține cont și de SM. Propunerile sub prag rezervă codul până la revizuire, pentru a evita duplicatele."}, {"Import", "Punctaj1 și PachetAsigurari1 necesită versiunea actualizată a importatorului ServiciiMedicale. Specializarea trebuie să existe cu această denumire în WiseMED."}}
	if idx, _ := f.GetSheetIndex("Match sources"); idx >= 0 {
		if e = f.DeleteSheet("Match sources"); e != nil {
			return nil, e
		}
	}
	if e = priceTable(f, "Match sources", []string{"Câmp", "Valoare"}, notes); e != nil {
		return nil, e
	}
	var b bytes.Buffer
	if e = f.Write(&b); e != nil {
		return nil, e
	}
	return io.ReadAll(&b)
}
