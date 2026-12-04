package barcodeprinter

import (
	"fmt"
	"strings"
)

// Native EZPL equivalents. Types without an equivalent stay disabled in the UI.
var ezplLinearTypes = map[string]string{
	"B3": "A", "BC": "Q", "B2": "N", "B8": "B", "BE": "E", "BU": "H", "B9": "K", "BA": "P", "BK": "O", "BM": "Y4", "BP": "7", "BZ": "S",
}

func (p *ZPLPrinter) ezplBarcode(params map[string]string, narrow, wide, rotation, readable int) (string, error) {
	s := p.Settings
	typ := strings.ToUpper(s.BarcodeType)
	opt := func(k, def string) string { return strParam(params, "bc_opt_"+k, "othercfg_print_bcodeopt_"+k, def) }
	num := func(k string, def int) int {
		return intParam(params, "bc_opt_"+k, "othercfg_print_bcodeopt_"+k, float64(def), false, 0)
	}
	x, y, h, data := s.BarcodeCodeX, s.BarcodeCodeY, s.BarcodeHeight, p.Barcode
	if len(data) > 2000 {
		return "", fmt.Errorf("GODEX: barcode data exceeds 2000 bytes")
	}
	for _, r := range data {
		if r < 32 || r > 126 || r == '^' || r == '~' {
			return "", fmt.Errorf("GODEX: barcode must contain printable ASCII without ^ or ~")
		}
	}
	if code, ok := ezplLinearTypes[typ]; ok {
		switch typ {
		case "B3", "B2":
			if strings.EqualFold(s.BarcodeOptCheckDigit, "Y") {
				code += "2"
			}
		case "BC":
			switch opt("cdm", "N") {
			case "N", "A":
			case "U":
				code = "R"
			case "D":
				code = "U"
			default:
				return "", fmt.Errorf("GODEX: invalid Code128 mode")
			}
		case "BM":
			if strings.EqualFold(s.BarcodeOptCheckDigit, "Y") {
				code = "Y"
			}
		case "BK":
			start, stop := strings.ToUpper(opt("ssc", "A")), strings.ToUpper(opt("stc", "B"))
			if len(start) != 1 || !strings.Contains("ABCD", start) || len(stop) != 1 || !strings.Contains("ABCD", stop) {
				return "", fmt.Errorf("GODEX: Codabar start/stop must be A, B, C or D")
			}
			data = start + data + stop
		case "BZ":
			if opt("pct", "0") != "0" {
				return "", fmt.Errorf("GODEX: only Postnet is supported")
			}
		}
		return fmt.Sprintf("B%s,%d,%d,%d,%d,%d,%d,%d,%s\r\n", code, x, y, narrow, wide, h, rotation, readable, data), nil
	}
	switch typ {
	case "BD":
		mode, index, count := num("upsm", 2), num("syn", 1), num("n", 1)
		country, zip, service := opt("ccode", "000"), opt("zip", "000000000"), opt("service", "000")
		if (mode != 2 && mode != 3 && mode != 4 && mode != 6) || index < 1 || index > count || count > 8 || len(data) > 84 {
			return "", fmt.Errorf("GODEX: invalid MaxiCode mode, symbol count or message length")
		}
		digits := func(v string) bool {
			for _, r := range v {
				if r < '0' || r > '9' {
					return false
				}
			}
			return true
		}
		if len(country) != 3 || !digits(country) || len(service) != 3 || !digits(service) {
			return "", fmt.Errorf("GODEX: MaxiCode country and service must have 3 digits")
		}
		if mode == 2 {
			if len(zip) == 5 {
				zip += "0000"
			}
			if len(zip) != 9 || !digits(zip) {
				return "", fmt.Errorf("GODEX: numeric MaxiCode postal code needs 5 or 9 digits")
			}
		}
		if mode == 3 && len(zip) != 6 {
			return "", fmt.Errorf("GODEX: alphanumeric MaxiCode postal code needs 6 characters")
		}
		for _, r := range zip {
			if !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z') {
				return "", fmt.Errorf("GODEX: invalid MaxiCode postal code")
			}
		}
		return fmt.Sprintf("M%d,%d,%d,%d,%d,%s,%s,%s,%d,%s\r\n", x, y, index, count, mode, country, zip, service, rotation, data), nil
	case "BQ":
		model, mask, ec := num("qm", 2), num("mv", 0), strings.ToUpper(opt("ec", "Q"))
		if (model != 1 && model != 2) || mask < 0 || mask > 8 || len(ec) != 1 || !strings.Contains("LMQH", ec) {
			return "", fmt.Errorf("GODEX: invalid QR model, mask or correction level")
		}
		// 8-bit input requires a four-digit byte count prefix (manual p.61).
		encoded := fmt.Sprintf("%04d%s", len(data), data)
		return fmt.Sprintf("W%d,%d,3,%d,%s,%d,%d,%d,%d\r\n%s\r\n", x, y, model, ec, mask, narrow, len(encoded), rotation, encoded), nil
	case "BX":
		rot := fmt.Sprint(rotation)
		if opt("dma", "1") == "2" {
			rot += "R"
		}
		return fmt.Sprintf("XRB%d,%d,%d,%s,%d\r\n%s\r\n", x, y, narrow, rot, len(data), data), nil
	case "B7":
		rows, cols, ec := num("re", 0), num("ce", 0), num("sl", 0)
		if (rows != 0 && (rows < 3 || rows > 90)) || cols < 0 || cols > 30 || ec < 0 || ec > 8 || len(data) > 1024 {
			return "", fmt.Errorf("GODEX: invalid PDF417 rows, columns, correction or data length")
		}
		return fmt.Sprintf("P%d,%d,%d,%d,%d,%d,%d,%d,%d\r\n%s\r\n", x, y, narrow, h, rows, cols, ec, len(data), rotation, data), nil
	case "BF":
		mode := num("nmod", 0)
		if mode < 0 || mode > 33 || h > 50 || len(data) > 400 {
			return "", fmt.Errorf("GODEX: MicroPDF417 needs mode 0–33, row height 1–50 and at most 400 bytes")
		}
		return fmt.Sprintf("PM%d,%d,%d,%d,%d,%d,%d\r\n%s\r\n", x, y, narrow, h, mode, len(data), rotation, data), nil
	case "B0", "BO":
		ec := num("d", 0)
		if !(ec >= 0 && ec <= 99 || ec >= 101 && ec <= 104 || ec >= 201 && ec <= 232 || ec == 300) {
			return "", fmt.Errorf("GODEX: invalid Aztec error control")
		}
		magnification := num("b", narrow)
		if magnification < 1 || magnification > 10 {
			return "", fmt.Errorf("GODEX: Aztec magnification must be 1–10")
		}
		eci, menu := strings.ToUpper(opt("c", "N")), strings.ToUpper(opt("m", "N"))
		if (eci != "N" && eci != "Y") || (menu != "N" && menu != "Y") {
			return "", fmt.Errorf("GODEX: invalid Aztec indicator")
		}
		return fmt.Sprintf("Z%d,%d,%d,%d,%s,%d,%s,%d\r\n%s\r\n", x, y, rotation, magnification, eci, ec, menu, len(data), data), nil
	case "BR":
		sym, segment := num("sym", 1), num("sw", 2)
		if sym < 1 || sym > 11 || segment < 2 || segment > 22 || segment%2 != 0 {
			return "", fmt.Errorf("GODEX: invalid GS1 type or segment width")
		}
		if sym <= 6 {
			return fmt.Sprintf("B5%d,%d,%d,%d,%d,0,%d,%d,%s\r\n", sym-1, x, y, narrow, segment, rotation, readable, data), nil
		}
		code := map[int]string{7: "H", 8: "K", 9: "E", 10: "B", 11: "U"}[sym]
		return fmt.Sprintf("B%s,%d,%d,%d,%d,%d,%d,%d,%s\r\n", code, x, y, narrow, wide, h, rotation, readable, data), nil
	default:
		return "", fmt.Errorf("GODEX DT2: unsupported barcode type %q", typ)
	}
}

// Disabled UI settings must not silently change a barcode submitted through API.
// Only validate explicitly supplied values; old defaults remain valid when absent.
func validateEZPLOptions(params map[string]string, typ string) error {
	typ = strings.ToUpper(typ)
	allowed := func(key string, values ...string) error {
		raw := firstNonEmpty(params["bc_opt_"+key], params["othercfg_print_bcodeopt_"+key])
		if raw == "" {
			return nil
		}
		for _, value := range values {
			if strings.EqualFold(raw, value) {
				return nil
			}
		}
		return fmt.Errorf("GODEX: option %s=%q is unavailable in native EZPL", key, raw)
	}
	if err := allowed("g", "N"); err != nil {
		return err
	}
	if v := firstNonEmpty(params["bc_tubcod_boxr"], params["othercfg_print_tubecode_boxr"]); v != "" && v != "0" {
		return fmt.Errorf("GODEX: rounded tube boxes are unavailable; set radius to 0")
	}
	checks := map[string][]string{}
	switch typ {
	case "B7":
		checks["tr"] = []string{"N"}
	case "BX":
		checks = map[string][]string{"ce": {"0"}, "re": {"0"}, "dmq": {"0", "200"}, "dmf": {"6"}, "dme": {""}}
	case "B0", "BO":
		checks = map[string][]string{"n": {"1"}, "s": {"0"}}
	case "BR":
		checks["sh"] = []string{"1"}
	case "BM":
		checks["gwc"] = []string{"N"}
	}
	for key, values := range checks {
		if err := allowed(key, values...); err != nil {
			return err
		}
	}
	return nil
}
