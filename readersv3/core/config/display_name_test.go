package config

import "testing"

func TestEmptyDisplayLabelSurvivesDefaults(t *testing.T) {
	c := &Config{}
	c.Reader.ID = "siui-bridge"
	c.Reader.AnalyzerCode = "B69134"
	c.ApplyDefaults()
	if c.Reader.Label != "" || c.Reader.AnalyzerCode != "B69134" {
		t.Fatal("display fallback replaced configured identity", c.Reader)
	}
	c.Reader.AnalyzerCode = ""
	c.ApplyDefaults()
	if c.Reader.AnalyzerCode != "siui-bridge" || c.Reader.Label != "" {
		t.Fatal("legacy fallback", c.Reader)
	}
}
