package siuidata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const protocolLockKey = 731

type protocolImportResult struct {
	protocolSource
	Status    string `json:"status"`
	Imported  int    `json:"imported"`
	Unchanged int    `json:"unchanged"`
	Removed   int64  `json:"removed"`
	Error     string `json:"error,omitempty"`
}

var protocolVolumePart = regexp.MustCompile(`(?i)[(_ -](?:part(?:ea)?[_ -]*)?([1-9][0-9]?)[)_. -]`)

func protocolSourceGroup(name string) string {
	if v := protocolVolume.FindString(name); v != "" {
		group := strings.ToUpper(strings.Trim(strings.NewReplacer("_", "-", "–", "-").Replace(v), " -()."))
		if part := protocolVolumePart.FindStringSubmatch(name); part != nil {
			group += ":" + part[1]
		}
		return group
	}
	return strings.ToLower(name)
}
func stageProtocolPDF(r io.Reader, dir string) (filename, hash string, err error) {
	f, err := os.CreateTemp(dir, "source-*.pdf")
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, protocolMaxPDF+1))
	if err == nil && n > protocolMaxPDF {
		err = errors.New("PDF exceeds 256 MiB")
	}
	if err == nil {
		err = f.Close()
	}
	if err != nil {
		os.Remove(f.Name())
		return "", "", err
	}
	return f.Name(), hex.EncodeToString(h.Sum(nil)), nil
}

func importProtocolDocument(ctx context.Context, conn *pgxpool.Conn, source protocolSource, filename, dir string) (protocolImportResult, error) {
	result := protocolImportResult{protocolSource: source, Status: "imported"}
	if !validProtocolDate(source.Date) {
		return result, errors.New("sourceDate must be a publication date in YYYY-MM-DD format")
	}
	var newest string
	if err := conn.QueryRow(ctx, `SELECT COALESCE(max(source_date)::text,'') FROM siui_data_protocols WHERE source_group=$1`, protocolSourceGroup(source.Name)).Scan(&newest); err != nil {
		return result, err
	}
	if newest > source.Date {
		result.Status = "older"
		return result, nil
	}
	var known bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM siui_data_protocol_sources WHERE sha256=$1 AND source_date >= $2::date)`, source.Hash, source.Date).Scan(&known); err != nil {
		return result, err
	}
	if known {
		if source.URL != "" {
			_, err := conn.Exec(ctx, `UPDATE siui_data_protocol_sources SET source_url=$2,etag=$3,last_modified=$4 WHERE sha256=$1`, source.Hash, source.URL, source.ETag, source.Modified)
			if err != nil {
				return result, err
			}
		}
		result.Status = "unchanged"
		return result, nil
	}
	aliases := protocolHeadingAliases()
	rows, err := conn.Query(ctx, `SELECT upper(trim(regexp_replace(c.attributes->>'descProtocolTherap','^DCI[: ]*','','i'))), min(e.code)
 FROM siui_data_entities e JOIN siui_data_common_records c ON c.entity_id=e.id
 WHERE e.kind='CopaymentListProtocolTherapeutic' AND EXISTS(SELECT 1 FROM siui_data_memberships m WHERE m.record_id=c.id)
 GROUP BY 1 HAVING count(DISTINCT e.code)=1`)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var name *string
		var code string
		if err = rows.Scan(&name, &code); err != nil {
			rows.Close()
			return result, err
		}
		if name != nil && *name != "" {
			aliases[*name] = code
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return result, err
	}
	protocols, err := extractProtocolPDF(ctx, filename, dir, aliases)
	if err != nil {
		return result, err
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback(context.Background())
	codes := make([]string, 0, len(protocols))
	group := protocolSourceGroup(source.Name)
	for _, p := range protocols {
		codes = append(codes, p.Code)
		pdf, err := os.ReadFile(p.File)
		if err != nil {
			return result, err
		}
		ranges, _ := json.Marshal(p.Ranges)
		tag, err := tx.Exec(ctx, `INSERT INTO siui_data_protocols(id,code,title,body,pdf,page_ranges,source_group,source_name,source_url,source_date,source_sha256)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
   ON CONFLICT(code) DO UPDATE SET title=excluded.title,body=excluded.body,pdf=excluded.pdf,page_ranges=excluded.page_ranges,
   source_group=CASE WHEN siui_data_protocols.source_group ~ '^(A-C|D-L|M-V)(:[0-9]+)?$' AND excluded.source_group !~ '^(A-C|D-L|M-V)(:[0-9]+)?$' THEN siui_data_protocols.source_group ELSE excluded.source_group END,source_name=excluded.source_name,source_url=excluded.source_url,source_date=excluded.source_date,source_sha256=excluded.source_sha256,updated_at=now()
   WHERE siui_data_protocols.source_date<=excluded.source_date AND (siui_data_protocols.source_sha256<>excluded.source_sha256 OR siui_data_protocols.source_date<excluded.source_date)`, uuid.NewString(), p.Code, p.Title, p.Text, pdf, ranges, group, source.Name, source.URL, source.Date, source.Hash)
		if err != nil {
			return result, err
		}
		if tag.RowsAffected() > 0 {
			result.Imported++
		} else {
			result.Unchanged++
		}
	}
	// A replacement volume is authoritative for its own set, including removals.
	// Newer supplements for a code are not overwritten or removed by an old set.
	tag, err := tx.Exec(ctx, `DELETE FROM siui_data_protocols WHERE source_group=$1 AND source_date<=$2::date AND NOT(code=ANY($3::text[]))`, group, source.Date, codes)
	if err != nil {
		return result, err
	}
	result.Removed = tag.RowsAffected()
	_, err = tx.Exec(ctx, `INSERT INTO siui_data_protocol_sources(sha256,source_url,source_name,source_date,etag,last_modified) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(sha256) DO UPDATE SET source_url=excluded.source_url,source_date=greatest(siui_data_protocol_sources.source_date,excluded.source_date),etag=excluded.etag,last_modified=excluded.last_modified`, source.Hash, source.URL, source.Name, source.Date, source.ETag, source.Modified)
	if err != nil {
		return result, err
	}
	_, err = tx.Exec(ctx, `DELETE FROM siui_data_protocol_sources s WHERE NOT EXISTS(SELECT 1 FROM siui_data_protocols p WHERE p.source_sha256=s.sha256)`)
	if err != nil {
		return result, err
	}
	if err = tx.Commit(ctx); err != nil {
		return result, err
	}
	return result, nil
}

func (m *Module) scanProtocols(ctx context.Context, conn *pgxpool.Conn, dir string, progress func([]protocolImportResult)) ([]protocolImportResult, error) {
	return m.scanProtocolsWithClient(ctx, conn, dir, progress, protocolHTTPClient())
}
func (m *Module) scanProtocolsWithClient(ctx context.Context, conn *pgxpool.Conn, dir string, progress func([]protocolImportResult), client *http.Client) ([]protocolImportResult, error) {
	resp, err := protocolFetch(ctx, client, protocolCNASURL, "", "")
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if len(b) > 8<<20 {
		return nil, errors.New("CNAS page exceeds limit")
	}
	sources, err := protocolSources(strings.NewReader(string(b)))
	if err != nil {
		return nil, err
	}
	var results []protocolImportResult
	var failures int
	for _, s := range sources {
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		result := protocolImportResult{protocolSource: s}
		err = func() error {
			var newest string
			if e := conn.QueryRow(ctx, `SELECT COALESCE(max(source_date)::text,'') FROM siui_data_protocols WHERE source_group=$1`, protocolSourceGroup(s.Name)).Scan(&newest); e != nil {
				return e
			}
			if newest > s.Date {
				result.Status = "older"
				return nil
			}
			// Conditional requests apply only to a currently stored, successful source.
			e := conn.QueryRow(ctx, `SELECT etag,last_modified FROM siui_data_protocol_sources WHERE source_url=$1 AND source_date=$2::date LIMIT 1`, s.URL, s.Date).Scan(&s.ETag, &s.Modified)
			if e != nil {
				s.ETag = ""
				s.Modified = ""
			}
			response, e := protocolFetch(ctx, client, s.URL, s.ETag, s.Modified)
			if e != nil {
				return e
			}
			defer response.Body.Close()
			if response.StatusCode == 304 {
				result.Status = "unchanged"
				return nil
			}
			subdir, e := os.MkdirTemp(dir, "document-")
			if e != nil {
				return e
			}
			defer os.RemoveAll(subdir)
			filename, hash, e := stageProtocolPDF(response.Body, subdir)
			if e != nil {
				return e
			}
			s.Hash = hash
			s.ETag = response.Header.Get("ETag")
			s.Modified = response.Header.Get("Last-Modified")
			result, e = importProtocolDocument(ctx, conn, s, filename, subdir)
			if errors.Is(e, errProtocolIndex) {
				result.Status = "index_skipped"
				return nil
			}
			return e
		}()
		if err != nil {
			result.Status = "failed"
			result.Error = err.Error()
			failures++
		}
		results = append(results, result)
		progress(results)
	}
	if failures > 0 {
		return results, fmt.Errorf("%d CNAS PDF imports failed; see results", failures)
	}
	return results, nil
}

func (m *Module) acquireProtocolWork(ctx context.Context) (*pgxpool.Conn, error) {
	m.workMu.Lock()
	if m.closing || m.running >= 2 {
		m.workMu.Unlock()
		return nil, errors.New("import capacity busy; retry later")
	}
	m.running++
	m.workWG.Add(1)
	m.workMu.Unlock()
	db, err := m.database(ctx)
	if err != nil {
		m.finishWork()
		return nil, err
	}
	conn, err := db.Acquire(ctx)
	if err != nil {
		m.finishWork()
		return nil, err
	}
	var locked bool
	err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(1936288117,$1)`, protocolLockKey).Scan(&locked)
	if err != nil || !locked {
		conn.Release()
		m.finishWork()
		return nil, errors.New("a protocol import is already running")
	}
	return conn, nil
}
func (m *Module) releaseProtocolWork(conn *pgxpool.Conn) {
	releaseImportConn(conn, protocolLockKey)
	m.finishWork()
}
func (m *Module) protocolWorkDir() (string, error) {
	m.cfgMu.RLock()
	dir := m.rt.ResolvePath(m.cfg.UploadDir)
	m.cfgMu.RUnlock()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return os.MkdirTemp(filepath.Clean(dir), "protocol-import-")
}
func (m *Module) runProtocolJob(conn *pgxpool.Conn, id, dir string, work func(context.Context, func([]protocolImportResult)) ([]protocolImportResult, error)) {
	defer m.releaseProtocolWork(conn)
	defer os.RemoveAll(dir)
	m.cfgMu.RLock()
	minutes := m.cfg.ImportMinutes
	m.cfgMu.RUnlock()
	ctx, cancel := context.WithTimeout(m.workCtx, time.Duration(minutes)*time.Minute)
	defer cancel()
	progress := func(v []protocolImportResult) {
		b, _ := json.Marshal(v)
		_, _ = conn.Exec(ctx, `UPDATE siui_data_protocol_job SET result=$2 WHERE id=$1`, id, b)
	}
	result, err := work(ctx, progress)
	status, message := "ready", ""
	if err != nil {
		status = "failed"
		message = err.Error()
		m.rt.Logf("siui-data protocol import: %v", err)
	}
	if result == nil {
		result = []protocolImportResult{}
	}
	b, _ := json.Marshal(result)
	finish, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	_, _ = conn.Exec(finish, `UPDATE siui_data_protocol_job SET status=$2,result=$3,error=$4,finished_at=now() WHERE id=$1`, id, status, b, message)
}
