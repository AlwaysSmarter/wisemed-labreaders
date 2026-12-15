package appupdateserver

import (
	"path/filepath"
	"testing"
)

func TestMonitorReleaseSourceMapping(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	mapping, err := discoverManagedReader(root, "wisemed-monitor")
	if err != nil || mapping.SourceAppID != "wisemed-monitor" || mapping.UpdateAppID != "wisemed-monitor" {
		t.Fatalf("%+v %v", mapping, err)
	}
}
