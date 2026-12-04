package barcodeprinter

import (
	"strings"
	"testing"
)

func TestBarcodePrinterProtocols(t *testing.T) {
	for _, profile := range []string{endpointBarcodeLegacy, endpointBarcodeAPI} {
		params := resolveEndpointSettings(map[string]string{"ep_barcode__bcp_type": "godexezpl", "bc": "123456", "pn": "Ștefan Țîră", "tc": "S", "copies": "2", "othercfg_sel_printer": "DT2", "bcp_resolution": "203", "bc_bcx": "2", "bc_bcy": "3"}, profile)
		job, err := buildBarcodePrintJob(profile, params)
		if err != nil {
			t.Fatal(err)
		}
		if job.Copies != 2 || job.PrinterName != "DT2" {
			t.Fatalf("job routing: %+v", job)
		}
		for _, want := range []string{"^Q25,3\r\n^W50\r\n", "^XSET,CODEPAGE,15\r\n^L\r\n", "BA,16,24,2,6,50,0,0,123456\r\n", "\xaa" + "tefan " + "\xde\xeer\xe3", "\r\nR", "E\r\n"} {
			if !strings.Contains(job.ZPL, want) {
				t.Errorf("missing %q in %q", want, job.ZPL)
			}
		}
		if strings.Contains(job.ZPL, "^XA") {
			t.Fatal("ZPL sent to GODEX")
		}
	}
	for _, typ := range []string{"", "zebrazpl"} {
		params := map[string]string{"bc": "123456", "bcp_type": typ}
		job, err := buildBarcodePrintJob(endpointBarcodeAPI, params)
		if err != nil {
			t.Fatal(err)
		}
		printer, _ := newZPLPrinterFromParams(params)
		if job.ZPL != printer.RenderZPL() {
			t.Fatal("Zebra output changed")
		}
	}
}

func TestEZPLBarcodeOptions(t *testing.T) {
	for code, want := range map[string]string{"B3": "BA2,", "BC": "BQ,", "B2": "BN2,", "BE": "BE,"} {
		job, err := buildBarcodePrintJob(endpointBarcodeAPI, map[string]string{"bcp_type": "godexezpl", "bc": "123456", "bc_bctype": code, "bc_opt_e": "Y", "bc_opt_o": "R", "bc_opt_f": "Y", "bc_label_height": "30", "bc_label_gap": "2"})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(job.ZPL, want) || !strings.Contains(job.ZPL, ",50,1,1,123456\r\n") || !strings.HasPrefix(job.ZPL, "^Q30,2\r\n") {
			t.Fatalf("wrong options: %q", job.ZPL)
		}
	}
}

func TestEZPLRejectsInvalidJobs(t *testing.T) {
	for key, value := range map[string]string{"bc": "123\r\nE", "pn": "^V00", "tc": "x\nE", "bcp_type": "unknown", "bc_bctype": "B1", "bc_label_width": "100", "bc_label_height": "0", "bc_label_gap": "-1", "bc_opt_o": "bad", "bc_opt_w": "0", "bc_widenarrowratio": "NaN", "bc_opt_g": "Y"} {
		t.Run(key, func(t *testing.T) {
			params := map[string]string{"bcp_type": "godexezpl", "bc": "123456"}
			params[key] = value
			if _, err := buildBarcodePrintJob(endpointBarcodeAPI, params); err == nil {
				t.Fatalf("accepted %s=%q", key, value)
			}
		})
	}
	job, err := buildBarcodePrintJob(endpointBarcodeAPI, map[string]string{"othercfg_printer_type": "godexezpl", "bc": "123"})
	if err != nil || !strings.HasPrefix(job.ZPL, "^Q") {
		t.Fatalf("legacy type alias: %v", err)
	}
}

func TestEZPLNativeMatrixAndSpecialCodes(t *testing.T) {
	tests := []struct {
		typ, prefix string
		options     map[string]string
	}{
		{"BQ", "W40,40,3,2,Q,0,2,10,0\r\n0006123456\r\n", nil},
		{"BX", "XRB40,40,2,0R,6\r\n123456\r\n", map[string]string{"bc_opt_dma": "2"}},
		{"B7", "P40,40,2,50,3,4,2,6,0\r\n123456\r\n", map[string]string{"bc_opt_re": "3", "bc_opt_ce": "4", "bc_opt_sl": "2"}},
		{"BF", "PM40,40,2,50,3,6,0\r\n123456\r\n", map[string]string{"bc_opt_nmod": "3"}},
		{"B0", "Z40,40,0,2,N,0,N,6\r\n123456\r\n", nil},
		{"BO", "Z40,40,0,2,N,0,N,6\r\n123456\r\n", nil},
		{"BD", "M40,40,1,1,2,000,000000000,000,0,123456\r\n", nil},
		{"BR", "B50,40,40,2,2,0,0,0,123456\r\n", nil},
		{"BK", "BO,40,40,2,6,50,0,0,A123456B\r\n", nil},
		{"BM", "BY4,40,40,2,6,50,0,0,123456\r\n", nil},
		{"BP", "B7,40,40,2,6,50,0,0,123456\r\n", nil},
		{"BZ", "BS,40,40,2,6,50,0,0,123456\r\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.typ, func(t *testing.T) {
			params := mergeMaps(map[string]string{"bcp_type": "godexezpl", "bc": "123456", "bc_bctype": tt.typ}, tt.options)
			job, err := buildBarcodePrintJob(endpointBarcodeAPI, params)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(job.ZPL, tt.prefix) {
				t.Fatalf("want %q, got %q", tt.prefix, job.ZPL)
			}
		})
	}
}

func TestEZPLOriginAndTrueType(t *testing.T) {
	params := map[string]string{"bcp_type": "godexezpl", "bc": "123", "pn": "Ion", "bc_label_ox": "1", "bc_label_oy": "2", "bc_patx": "2", "bc_paty": "3", "bc_patf": "0", "bc_path": "24", "bc_patw": "16", "bc_pato": "I"}
	job, err := buildBarcodePrintJob(endpointBarcodeAPI, params)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"BA,48,56,", "AT,24,40,16,24,0,2,0,1,Ion\r\n"} {
		if !strings.Contains(job.ZPL, want) {
			t.Fatalf("missing %q: %q", want, job.ZPL)
		}
	}
}

func TestEZPLUnavailableOptions(t *testing.T) {
	for _, extra := range []map[string]string{
		{"bc_bctype": "B7", "bc_opt_tr": "Y"},
		{"bc_bctype": "BX", "bc_opt_dmq": "50"},
		{"bc_bctype": "BX", "bc_opt_ce": "12"},
		{"bc_bctype": "BD", "bc_opt_upsm": "5"},
		{"bc_bctype": "B0", "bc_opt_n": "2"},
		{"bc_bctype": "BZ", "bc_opt_pct": "3"},
		{"bc_tubcod_boxr": "4"}, {"bcp_resolution": "300"},
	} {
		params := mergeMaps(map[string]string{"bcp_type": "godexezpl", "bc": "123456"}, extra)
		if _, err := buildBarcodePrintJob(endpointBarcodeAPI, params); err == nil {
			t.Errorf("accepted incompatible options %v", extra)
		}
	}
}
