package siuidata

import (
	"bytes"
	"context"
	"testing"
)

func TestReferringContractValidityRetained(t *testing.T) {
	for _, tc := range []struct {
		from, to string
		keep     bool
	}{
		{"2026-01-01+02:00", "2026-12-31", true},
		{"2026-01-01", "", true},
		{"2027-01-01", "", false},
		{"2025-01-01", "2025-12-31", false},
		{"2026-12-05", "2026-12-05", true},
	} {
		r := xmlRecord{Kind: "PhysicianSpeciality", Attributes: record{"validFrom": tc.from, "validTo": tc.to}}
		keep, err := currentRecord(&r, "2026-12-05")
		if err != nil || keep != tc.keep {
			t.Fatalf("%+v: %v %v", tc, keep, err)
		}
		if keep && (r.Attributes["validFrom"] != tc.from[:10] || r.Attributes["validTo"] != tc.to) {
			t.Fatalf("validity lost: %+v", r)
		}
	}
}

func TestReferringValidityReplayAndContractFeed(t *testing.T) {
	m, s := newTestModule(t, testPostgresSettings(t))
	first := upload(t, s, "PHYS", bytes.NewReader(physicianArchive(t)))
	awaitImport(t, s, first, "ready")
	status, body := apiCall(t, s, "GET", prefix+"simple-physicians?source=CNAS&contractsOnly=1", "", nil)
	page := readFlatPage(t, body, status, 2, 2)
	for _, row := range page.Rows {
		if row["association_validFrom"] != "2020-01-01" || row["contractNo"] == "OLD" {
			t.Fatalf("contract validity: %s", body)
		}
	}
	awaitImport(t, s, upload(t, s, "PHYS", bytes.NewReader(physicianArchive(t))), "unchanged")
	db, err := m.database(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(context.Background(), `UPDATE siui_data_records SET attributes=attributes-'validFrom'-'validTo' WHERE kind='PhysicianSpeciality'`); err != nil {
		t.Fatal(err)
	}
	awaitImport(t, s, upload(t, s, "PHYS", bytes.NewReader(physicianArchive(t))), "ready")
	status, body = apiCall(t, s, "GET", prefix+"simple-physicians?source=CNAS&contractsOnly=1", "", nil)
	page = readFlatPage(t, body, status, 2, 2)
	if page.Rows[0]["association_validFrom"] != "2020-01-01" {
		t.Fatalf("replay lost dates: %s", body)
	}
	awaitImport(t, s, upload(t, s, "PHYS", bytes.NewReader(physicianArchive(t))), "unchanged")
}
