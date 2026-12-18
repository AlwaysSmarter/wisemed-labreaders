package cashregister

import (
	"context"
	"strings"
	"testing"
)

func TestDaisyDepartmentFormats(t *testing.T) {
	for _, raw := range []string{"P,1,Servicii\n ,0.00,0,0.00,0,0.00,8,1", "P,01,Servicii\r\n ,0.00,0,0.00,0,0.00,8,01\r\n"} {
		d, err := parseDaisyDepartment(raw, 1)
		if err != nil || d.ID != 1 || d.Name != "Servicii" || d.VATGroup != 5 || d.Unit != 1 {
			t.Fatalf("%q: %+v %v", raw, d, err)
		}
	}
	for _, raw := range []string{"P,2,Servicii\n ,0.00,0,0.00,0,0.00,8,1", "P,01,Servicii\n ,0.00,8,1"} {
		_, err := parseDaisyDepartment(raw, 1)
		if err == nil || !strings.Contains(err.Error(), "131 R1") || !strings.Contains(err.Error(), "răspuns primit") {
			t.Fatalf("missing actionable error: %v", err)
		}
	}
}

func TestReadDepartmentsEnumeratesWithoutSelectedDepartment(t *testing.T) {
	fields := make([]string, 22)
	fields[15] = "2"
	var requests []string
	out, err := readDaisyDepartments(context.Background(), func(_ context.Context, cmd int, data string) (response, error) {
		var raw string
		switch cmd {
		case 128:
			raw = strings.Join(fields, ",")
		case 131:
			requests = append(requests, data)
			raw = "F"
		default:
			t.Fatalf("unexpected command %d", cmd)
		}
		return response{fields: []string{raw}}, nil
	})
	if err != nil || len(out) != 0 || strings.Join(requests, ",") != "R1,R2" {
		t.Fatal(out, requests, err)
	}
}

func TestDaisyOptionalPassword(t *testing.T) {
	d := daisyDevice()
	d.Password = ""
	if err := validateDevices([]Device{d}); err != nil {
		t.Fatal(err)
	}
	d.Password = "0"
	if err := validateDevices([]Device{d}); err != nil {
		t.Fatal(err)
	}
	d.Password = "abc"
	if err := validateDevices([]Device{d}); err == nil {
		t.Fatal("nonnumeric Daisy password accepted")
	}
}
