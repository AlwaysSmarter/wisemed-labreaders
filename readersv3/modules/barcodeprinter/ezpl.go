package barcodeprinter

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/charmap"
)

// renderEZPL implements the DT2/DT2x native language described in EZPL_EN_J_20180226.
// Layout coordinates stay in dots; ^Q and ^W use millimetres.
func (p *ZPLPrinter) renderEZPL(params map[string]string) (string, error) {
	if err := validateEZPLOptions(params, p.Settings.BarcodeType); err != nil {
		return "", err
	}
	s := p.Settings
	ox := intParam(params, "bc_label_ox", "othercfg_label_ox", 0, true, s.PrinterResolution)
	oy := intParam(params, "bc_label_oy", "othercfg_label_oy", 0, true, s.PrinterResolution)
	s.BarcodeCodeX += ox
	s.BarcodeCodeY += oy
	s.BarcodeTxtX += ox
	s.BarcodeTxtY += oy
	s.PatientNameX += ox
	s.PatientNameY += oy
	s.TubeCodeX += ox
	s.TubeCodeY += oy
	copyPrinter := *p
	copyPrinter.Settings = s
	p = &copyPrinter
	width := intParam(params, "bc_label_width", "othercfg_label_width", 50, false, 0)
	height := intParam(params, "bc_label_height", "othercfg_label_height", 25, false, 0)
	gap := intParam(params, "bc_label_gap", "othercfg_label_gap", 3, false, 0)
	if width < 1 || width > 54 || height < 4 || height > 1727 || gap < 0 || gap > 100 {
		return "", fmt.Errorf("GODEX DT2: invalid media size (width 1–54 mm, height 4–1727 mm, gap 0–100 mm)")
	}
	if strings.EqualFold(s.BarcodeOptInterpAbove, "Y") {
		return "", fmt.Errorf("GODEX DT2: interpretation line above is not supported; use barcode text X/Y")
	}
	narrow, err := strconv.Atoi(s.BarcodeWidth)
	if err != nil || narrow < 1 || narrow > 10 {
		return "", fmt.Errorf("GODEX DT2: module width must be 1–10 dots")
	}
	ratio, err := strconv.ParseFloat(s.BarcodeWideNarrow, 64)
	if err != nil || math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio < 2 || ratio > 3 {
		return "", fmt.Errorf("GODEX DT2: wide/narrow ratio must be 2–3")
	}
	if s.BarcodeHeight < 1 {
		return "", fmt.Errorf("GODEX DT2: barcode height must be positive")
	}
	rotation, err := ezplRotation(s.BarcodeOptOrientation)
	if err != nil {
		return "", err
	}
	readable := 0
	if strings.EqualFold(s.BarcodeOptInterpLine, "Y") {
		readable = 1
	}
	var b strings.Builder
	fmt.Fprintf(&b, "^Q%d,%d\r\n^W%d\r\n^AD\r\n^P1\r\n^R0\r\n^XSET,CODEPAGE,15\r\n^L\r\n", height, gap, width)
	barcode, err := p.ezplBarcode(params, narrow, int(math.Round(float64(narrow)*ratio)), rotation, readable)
	if err != nil {
		return "", err
	}
	b.WriteString(barcode)
	text := func(value string, x, y int, font, orientation string, h, w int) error {
		if value == "" {
			return nil
		}
		rot, err := ezplRotation(orientation)
		if err != nil {
			return err
		}
		// Use resident bitmap fonts; round requested dot sizes to whole magnifications.
		points := map[string]int{"A": 6, "B": 8, "C": 10, "D": 12, "E": 14, "F": 18, "G": 24, "H": 30}
		font = strings.ToUpper(font)
		pt, ok := points[font]
		if !ok && font != "0" {
			return fmt.Errorf("GODEX: unsupported font %q", font)
		}
		baseH := float64(maxInt(1, pt)) * 203 / 72
		xm := maxInt(1, minInt(8, int(math.Round(float64(w)/(baseH*0.6)))))
		ym := maxInt(1, minInt(8, int(math.Round(float64(h)/baseH))))
		value = strings.NewReplacer("ș", "ş", "Ș", "Ş", "ț", "ţ", "Ț", "Ţ").Replace(value)
		for _, r := range value {
			if r < 32 || r == 127 || r == '^' || r == '~' {
				return fmt.Errorf("GODEX DT2: text contains EZPL control characters")
			}
		}
		encoded, err := charmap.Windows1250.NewEncoder().String(value)
		if err != nil {
			return fmt.Errorf("GODEX DT2: text cannot be encoded in Windows-1250: %w", err)
		}
		if font == "0" {
			if w < 8 || h < 8 || w > 2000 || h > 2000 {
				return fmt.Errorf("GODEX: TrueType width/height must be 8–2000 dots")
			}
			fmt.Fprintf(&b, "AT,%d,%d,%d,%d,0,%d,0,1,%s\r\n", x, y, w, h, rot, encoded)
			return nil
		}
		fmt.Fprintf(&b, "A%s,%d,%d,%d,%d,0,%d,%s\r\n", font, x, y, xm, ym, rot, encoded)
		return nil
	}
	if err := text(p.Barcode, s.BarcodeTxtX, s.BarcodeTxtY, s.BarcodeTxtFont, s.BarcodeTxtOrientation, s.BarcodeTxtHeight, s.BarcodeTxtWidth); err != nil {
		return "", err
	}
	if err := text(p.PatientName, s.PatientNameX, s.PatientNameY, s.PatientNameFont, s.PatientNameOrient, s.PatientNameHeight, s.PatientNameWidth); err != nil {
		return "", err
	}
	if p.TubeCode != "" {
		if s.TubeCodeBoxWidth < 1 || s.TubeCodeBoxHeight < 1 || s.TubeCodeBoxThickness < 1 {
			return "", fmt.Errorf("GODEX: tube box dimensions and border must be positive")
		}
		if !strings.EqualFold(s.TubeCodeBoxColor, "B") {
			return "", fmt.Errorf("GODEX DT2: tube box supports black borders only")
		}
		fmt.Fprintf(&b, "R%d,%d,%d,%d,%d,%d\r\n", s.TubeCodeX, s.TubeCodeY, s.TubeCodeX+s.TubeCodeBoxWidth, s.TubeCodeY+s.TubeCodeBoxHeight, s.TubeCodeBoxThickness, s.TubeCodeBoxThickness)
		if err := text(p.TubeCode, s.TubeCodeX+8, s.TubeCodeY+8, s.TubeCodeFont, s.TubeCodeOrientation, s.TubeCodeHeight, s.TubeCodeWidth); err != nil {
			return "", err
		}
	}
	b.WriteString("E\r\n")
	return b.String(), nil
}

func ezplRotation(value string) (int, error) {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "N", "0":
		return 0, nil
	case "R", "1":
		return 1, nil
	case "I", "2":
		return 2, nil
	case "B", "3":
		return 3, nil
	default:
		return 0, fmt.Errorf("GODEX DT2: invalid orientation %q", value)
	}
}
