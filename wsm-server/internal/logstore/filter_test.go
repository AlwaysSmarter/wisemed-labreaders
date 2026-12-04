package logstore

import (
	"strings"
	"testing"
)

func TestEquipmentFilters(t *testing.T) {
	line := `connected tenant=a equipment_id="42" equipment_type="sysmex" equipment_name="Laborator etaj 2" client_type="reader" client_id="station" reader_id="reader-1" remote_ip="2001:db8::1"`
	for _, f := range []Filter{{EquipmentID: "42"}, {EquipmentType: "SYSMEX"}, {Name: "etaj 2"}, {IP: "2001:0db8::1"}, {EquipmentID: "42", Name: "laborator", IP: "2001:db8::1"}} {
		if !f.Match(line) {
			t.Fatalf("missing match: %+v", f)
		}
	}
	for _, f := range []Filter{{EquipmentID: "4"}, {EquipmentType: "sys"}, {Name: "other"}, {IP: "2001:db8::2"}, {EquipmentID: "42", Name: "other"}} {
		if f.Match(line) {
			t.Fatalf("unexpected match: %+v", f)
		}
	}
	if (Filter{EquipmentID: "99"}).Match(`equipment_name="test equipment_id=99" equipment_id="42"`) {
		t.Fatal("label forged a field")
	}
	if !(Filter{IP: "127.0.0.1"}).Match(`rejected peer="127.0.0.1:1234"`) {
		t.Fatal("legacy peer")
	}
}

func TestFilteredPagingAndLiveAppend(t *testing.T) {
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Write([]byte(strings.Repeat("tenant=a equipment_id=99\n", 20000)))
	s.Write([]byte("tenant=b equipment_id=42\ntenant=a equipment_id=42 equipment_name=first\n"))
	cursor := int64(0)
	lines := []string{}
	for {
		page, err := s.Read(s.Today(), cursor, "a", Filter{EquipmentID: "42"})
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, page.Lines...)
		cursor = page.Cursor
		if !page.More {
			break
		}
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "first") {
		t.Fatal(lines)
	}
	s.Write([]byte("tenant=a equipment_id=42 equipment_name=live\ntenant=a equipment_id=99\n"))
	page, err := s.Read(s.Today(), cursor, "a", Filter{EquipmentID: "42"})
	if err != nil || len(page.Lines) != 1 || !strings.Contains(page.Lines[0], "live") {
		t.Fatal(page, err)
	}
}
