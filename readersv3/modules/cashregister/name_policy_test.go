package cashregister

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNamePolicy(t *testing.T) {
	d := testDevice()
	d.Encoding = "utf-8"
	name := strings.Repeat("ă", 37)
	got, err := itemName(d, name)
	if err != nil || len(got) != 72 || !utf8.ValidString(got) {
		t.Fatalf("truncate: %q %v", got, err)
	}
	d.LongNames = "error"
	if _, err = itemName(d, name); err == nil {
		t.Fatal("expected length error")
	}
	d.LongNames = "truncate"
	if _, err = itemName(d, strings.Repeat("x", 80)+"\t"); err == nil {
		t.Fatal("control character must not be hidden by truncation")
	}
	got, err = itemName(d, "  Test  ")
	if err != nil || got != "  Test  " {
		t.Fatal("spaces must be preserved")
	}
	d.Encoding = "windows-1250"
	got, err = itemName(d, strings.Repeat("ă", 72))
	if err != nil || got != strings.Repeat("ă", 72) {
		t.Fatalf("encoded length: %v", err)
	}
}

func TestModelNameLimits(t *testing.T) {
	for _, tc := range []struct {
		model string
		limit int
	}{{"dp25-ro-2018", 72}, {"dp50-ro-legacy", 22}} {
		t.Run(tc.model, func(t *testing.T) {
			d := testDevice()
			d.Model = tc.model
			d.Encoding = "windows-1250"
			name := strings.Repeat("ă", tc.limit+1)
			got, err := itemName(d, name)
			if err != nil || got != strings.Repeat("ă", tc.limit) {
				t.Fatalf("truncate %q: %v", got, err)
			}
			d.LongNames = "error"
			if _, err = itemName(d, name); err == nil {
				t.Fatal("over-limit name accepted")
			}
			if _, err = itemName(d, strings.Repeat("ă", tc.limit)); err != nil {
				t.Fatal(err)
			}
		})
	}
	d := testDevice()
	d.Model = "unknown"
	if err := validateDevices([]Device{d}); err == nil {
		t.Fatal("unknown model accepted")
	}
	d.Model = "dp50-ro-legacy"
	if _, err := receiptCommands(d, Receipt{}); err == nil || !strings.Contains(err.Error(), "protocol not implemented") {
		t.Fatal("legacy model must not emit using extended protocol", err)
	}
}
