package siuidata

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
	"wisemed-labreaders/readersv3/core/config"
)

// ImportLawFile is the offline operator path. Access to the private service
// configuration authorizes database writes, just as for ImportFile. Parsing and
// optional JSON export happen before opening the database. Dry runs never open it.
func ImportLawFile(ctx context.Context, configPath, filename, exportPath string, dryRun bool, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	f, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer f.Close()
	pdf, err := io.ReadAll(io.LimitReader(f, (32<<20)+1))
	if err != nil {
		return err
	}
	if len(pdf) > 32<<20 {
		return fmt.Errorf("PDF exceeds 32 MiB")
	}
	d, err := readLawPDF(ctx, pdf)
	if err != nil {
		return err
	}
	d.Source.Filename = filepath.Base(filename)
	if exportPath != "" {
		data, err := json.MarshalIndent(d, "", "  ")
		if err != nil {
			return err
		}
		if err = os.WriteFile(exportPath, append(data, '\n'), 0644); err != nil {
			return err
		}
	}
	if !dryRun {
		cfg, err := config.Load(configPath)
		if err != nil {
			return err
		}
		c := defaultSettings()
		b, err := json.Marshal(cfg.ModuleSettings("siui-data"))
		if err != nil {
			return err
		}
		if err = json.Unmarshal(b, &c); err != nil {
			return err
		}
		if err = c.validate(); err != nil {
			return err
		}
		if c.PGRootCert != "" && !filepath.IsAbs(c.PGRootCert) {
			c.PGRootCert = filepath.Join(filepath.Dir(configPath), c.PGRootCert)
		}
		db, err := connectPostgres(ctx, c)
		if err != nil {
			return err
		}
		defer db.Close()
		if err = replaceLaw(ctx, db, d, pdf, "local-operator"); err != nil {
			return err
		}
	}
	return json.NewEncoder(out).Encode(map[string]any{"dryRun": dryRun, "source": d.Source, "positions": len(d.Medicines), "groups": len(d.Groups), "warnings": d.Warnings})
}
