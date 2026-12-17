package appupdateserver

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestRepairWindowsManagedArtifactsReleasesRowsOnScanError(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE app_versions (
		id, file_name, file_path, checksum_sha256, file_size,
		installer_file_name, installer_file_path, target_os);
		INSERT INTO app_versions VALUES (1, NULL, 'app.zip', 'hash', 1, 'setup.exe', 'setup.exe', 'windows');`)
	if err != nil {
		t.Fatal(err)
	}
	m := &Module{db: db}
	if err := m.repairWindowsManagedArtifacts(); err == nil {
		t.Fatal("expected malformed row to fail scanning")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("repair retained the only database connection: %v", err)
	}
}
