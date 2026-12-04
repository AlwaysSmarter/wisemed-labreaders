package siuidata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"io"
	"os"
	"path/filepath"
	"time"
	"wisemed-labreaders/readersv3/core/config"
)

// ImportFile is the offline operator entry point, using the same category lock,
// freshness checks, transactional publication and validation as HTTPS and WSM.
// Access requires the private server configuration (including database credentials).
func ImportFile(ctx context.Context, configPath, filename, typ string, out io.Writer) error {
	typ, e := catalogueType(typ)
	if e != nil {
		return e
	}
	cfg, e := config.Load(configPath)
	if e != nil {
		return e
	}
	c := defaultSettings()
	b, e := json.Marshal(cfg.ModuleSettings("siui-data"))
	if e != nil {
		return e
	}
	if e = json.Unmarshal(b, &c); e != nil {
		return e
	}
	if e = c.validate(); e != nil {
		return e
	}
	if c.PGRootCert != "" && !filepath.IsAbs(c.PGRootCert) {
		c.PGRootCert = filepath.Join(filepath.Dir(configPath), c.PGRootCert)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.ImportMinutes)*time.Minute)
	defer cancel()
	db, e := connectPostgres(ctx, c)
	if e != nil {
		return e
	}
	defer db.Close()
	conn, e := db.Acquire(ctx)
	if e != nil {
		return e
	}
	key := catalogueLockKey(typ)
	var locked bool
	if e = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(1936288117,$1)`, key).Scan(&locked); e != nil || !locked {
		conn.Release()
		return fmt.Errorf("category busy or lock failed: %v", e)
	}
	defer releaseImportConn(conn, key)
	source, e := os.Open(filename)
	if e != nil {
		return e
	}
	defer source.Close()
	// Snapshot the input, so a writer cannot change it between hashing, checking
	// issueDate and COPY. Original basename is retained for physician provenance.
	dir, e := os.MkdirTemp("", "siui-import-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	stage := filepath.Join(dir, filepath.Base(filename))
	f, e := os.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(f, h), io.LimitReader(contextReader{ctx, source}, (c.MaxXMLMiB<<20)+1))
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if n > c.MaxXMLMiB<<20 {
		return fmt.Errorf("source exceeds XML limit")
	}
	loc, e := time.LoadLocation("Europe/Bucharest")
	if e != nil {
		return e
	}
	asOf := time.Now().In(loc).Format("2006-01-02")
	id := uuid.NewString()
	_, e = conn.Exec(ctx, `INSERT INTO siui_data_imports(id,catalogue_type,status,as_of,source_date,source_sha256,source_filename,source_kind) VALUES($1,$2,'queued',$3,$4,$5,$6,'cli')`, id, typ, asOf, filenameSourceDate(filename, typ), hex.EncodeToString(h.Sum(nil)), filepath.Base(filename))
	if e != nil {
		return e
	}
	fmt.Fprintf(out, "Starting %s %s importId=%s\n", typ, filepath.Base(filename), id)
	started := time.Now()
	e = runImport(ctx, conn, id, typ, asOf, stage, c.MaxXMLMiB<<20)
	if e != nil {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		conn.Exec(c, `UPDATE siui_data_imports SET status='failed',finished_at=now(),error=$2 WHERE id=$1`, id, e.Error())
		return e
	}
	var result []byte
	e = conn.QueryRow(ctx, `SELECT jsonb_build_object('importId',id,'type',catalogue_type,'status',status,'sourceDate',source_date,'records',record_count,'services',service_count,'drugs',drug_count,'physicians',physician_count,'statistics',statistics) FROM siui_data_imports WHERE id=$1`, id).Scan(&result)
	if e == nil {
		fmt.Fprintf(out, "%s\nElapsed: %s\n", result, time.Since(started))
	}
	return e
}
