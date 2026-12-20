package siuidata

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"wisemed-labreaders/readersv3/core/module"
)

//go:embed protocols.html
var protocolsPage string

const protocolDownloadPath = "/siui-data-protocol-download"

func (m *Module) registerProtocols() {
	m.rt.Handle("/siui-data-protocols", m.guard.RequireSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			failure(w, 405, "GET required")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprint(w, protocolsPage)
	})))
	m.rt.Handle(protocolDownloadPath, http.HandlerFunc(m.protocolDownloadHTTP))
	m.rt.AddMenu(module.MenuEntry{ID: "siui-data-protocols", Group: "core", Label: "Protocoale terapeutice", Path: "/siui-data-protocols", Order: 6})
}
func (m *Module) protocolsHTTP(w http.ResponseWriter, r *http.Request, route string) {
	switch route {
	case "protocols/import", "protocols/scan":
		m.protocolImportHTTP(w, r, route == "protocols/scan")
	case "protocols/download-url":
		m.protocolLinkHTTP(w, r)
	case "protocols", "protocols/document", "protocols/job":
		m.protocolQueryHTTP(w, r, route)
	default:
		failure(w, 404, "unknown protocol endpoint")
	}
}
func (m *Module) protocolImportHTTP(w http.ResponseWriter, r *http.Request, scan bool) {
	if r.Method != "POST" {
		failure(w, 405, "POST required")
		return
	}
	actor, admin := m.identity(r)
	if !admin {
		failure(w, 403, "administrator required")
		return
	}
	if !m.requestHTTPS(r) {
		failure(w, 400, "protocol import requires HTTPS")
		return
	}
	if err := protocolPDFTools(); err != nil {
		failure(w, 503, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	conn, err := m.acquireProtocolWork(ctx)
	if err != nil {
		failure(w, 409, err.Error())
		return
	}
	transferred := false
	dir, err := m.protocolWorkDir()
	defer func() {
		if !transferred {
			m.releaseProtocolWork(conn)
			if dir != "" {
				os.RemoveAll(dir)
			}
		}
	}()
	if err != nil {
		failure(w, 500, "cannot create PDF staging directory")
		return
	}
	var work func(context.Context, func([]protocolImportResult)) ([]protocolImportResult, error)
	if scan {
		work = func(ctx context.Context, progress func([]protocolImportResult)) ([]protocolImportResult, error) {
			return m.scanProtocols(ctx, conn, dir, progress)
		}
	} else {
		// Date is required: upload time and filesystem mtime do not prove freshness.
		source := protocolSource{Name: filepath.Base(r.Header.Get("X-Protocol-Filename")), Date: r.URL.Query().Get("sourceDate")}
		if !validProtocolDate(source.Date) {
			failure(w, 400, "sourceDate=YYYY-MM-DD publication date is required")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, protocolMaxPDF+(1<<20))
		stop := context.AfterFunc(ctx, func() { r.Body.Close() })
		defer stop()
		stopWork := context.AfterFunc(m.workCtx, func() { r.Body.Close() })
		defer stopWork()
		media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if e != nil {
			failure(w, 400, "invalid Content-Type")
			return
		}
		var filename string
		if media == "multipart/form-data" {
			mr, e := r.MultipartReader()
			if e != nil {
				failure(w, 400, "invalid multipart upload")
				return
			}
			count := 0
			for {
				part, e := mr.NextPart()
				if e == io.EOF {
					break
				}
				if e != nil {
					failure(w, 400, "invalid multipart upload")
					return
				}
				if part.FormName() != "file" || part.FileName() == "" || count != 0 {
					part.Close()
					failure(w, 400, "exactly one file field is required")
					return
				}
				count++
				source.Name = filepath.Base(part.FileName())
				filename, source.Hash, e = stageProtocolPDF(part, dir)
				part.Close()
				if e != nil {
					failure(w, 400, e.Error())
					return
				}
			}
			if count != 1 {
				failure(w, 400, "PDF file required")
				return
			}
		} else if media == "application/pdf" {
			filename, source.Hash, e = stageProtocolPDF(r.Body, dir)
			if e != nil {
				failure(w, 400, e.Error())
				return
			}
		} else {
			failure(w, 415, "application/pdf or multipart/form-data required")
			return
		}
		if source.Name == "." || source.Name == "" {
			source.Name = "uploaded.pdf"
		}
		if len(source.Name) > 255 {
			failure(w, 400, "filename too long")
			return
		}
		work = func(ctx context.Context, _ func([]protocolImportResult)) ([]protocolImportResult, error) {
			result, err := importProtocolDocument(ctx, conn, source, filename, dir)
			if err != nil {
				result.Status = "failed"
				result.Error = err.Error()
			}
			return []protocolImportResult{result}, err
		}
	}
	id := uuid.NewString()
	_, err = conn.Exec(ctx, `INSERT INTO siui_data_protocol_job(singleton,id,status,actor) VALUES(true,$1,'running',$2)
 ON CONFLICT(singleton) DO UPDATE SET id=excluded.id,status='running',actor=excluded.actor,result='[]',error='',started_at=now(),finished_at=NULL`, id, actor)
	if err != nil {
		failure(w, 500, "cannot start protocol job")
		return
	}
	transferred = true
	go m.runProtocolJob(conn, id, dir, work)
	output(w, 202, map[string]any{"id": id, "status": "running", "statusUrl": prefix + "protocols/job"})
}

type protocolDocument struct {
	ID         string          `json:"id"`
	Code       string          `json:"code"`
	Title      string          `json:"title"`
	Text       string          `json:"text,omitempty"`
	SourceName string          `json:"sourceName"`
	SourceDate string          `json:"sourceDate"`
	SourceURL  string          `json:"sourceUrl,omitempty"`
	Ranges     json.RawMessage `json:"pages"`
	UpdatedAt  time.Time       `json:"updatedAt"`
}

// Numeric IDs from the existing nomenclature and UUIDs returned by this API are
// both accepted. A code is explicit, so numeric-looking codes stay unambiguous.
const protocolSelector = `(($1<>'' AND p.code=upper($1)) OR ($2<>'' AND (p.id::text=$2 OR EXISTS(
 SELECT 1 FROM siui_data_entities e WHERE e.kind='CopaymentListProtocolTherapeutic' AND upper(e.code)=p.code AND e.id::text=$2))))`

func protocolLookup(r *http.Request) (string, string, error) {
	code, id := strings.TrimSpace(r.URL.Query().Get("code")), strings.TrimSpace(r.URL.Query().Get("id"))
	if (code == "") == (id == "") || len(code) > 40 || len(id) > 64 {
		return "", "", errors.New("supply exactly one code or id")
	}
	return code, id, nil
}
func (m *Module) protocolQueryHTTP(w http.ResponseWriter, r *http.Request, route string) {
	if r.Method != "GET" {
		failure(w, 405, "GET required")
		return
	}
	if route == "protocols/job" {
		_, admin := m.identity(r)
		if !admin {
			failure(w, 403, "administrator required")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	db, err := m.database(ctx)
	if err != nil {
		failure(w, 503, err.Error())
		return
	}
	if route == "protocols/job" {
		// A previous process may have stopped without finishing its job. A free
		// transaction advisory lock proves there is no active import worker.
		tx, e := db.Begin(ctx)
		if e != nil {
			failure(w, 503, "database busy")
			return
		}
		defer tx.Rollback(context.Background())
		var idle bool
		if e = tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(1936288117,$1)`, protocolLockKey).Scan(&idle); e != nil {
			failure(w, 500, "cannot read protocol job")
			return
		}
		if idle {
			if _, e = tx.Exec(ctx, `UPDATE siui_data_protocol_job SET status='failed',error='import worker interrupted; retry the import',finished_at=now() WHERE status='running'`); e != nil {
				failure(w, 500, "cannot recover protocol job")
				return
			}
		}
		var b []byte
		err = tx.QueryRow(ctx, `SELECT row_to_json(j) FROM siui_data_protocol_job j`).Scan(&b)
		if err == nil {
			err = tx.Commit(ctx)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			output(w, 200, nil)
			return
		}
		if err != nil {
			failure(w, 500, "cannot read protocol job")
			return
		}
		output(w, 200, json.RawMessage(b))
		return
	}
	fields := `p.id::text,p.code,p.title,p.source_name,p.source_date::text,p.source_url,p.page_ranges,p.updated_at`
	if route == "protocols/document" {
		code, id, e := protocolLookup(r)
		if e != nil {
			failure(w, 400, e.Error())
			return
		}
		var d protocolDocument
		err = db.QueryRow(ctx, `SELECT `+fields+`,p.body FROM siui_data_protocols p WHERE `+protocolSelector, code, id).Scan(&d.ID, &d.Code, &d.Title, &d.SourceName, &d.SourceDate, &d.SourceURL, &d.Ranges, &d.UpdatedAt, &d.Text)
		if errors.Is(err, pgx.ErrNoRows) {
			failure(w, 404, "protocol PDF not imported")
			return
		}
		if err != nil {
			failure(w, 500, "cannot read protocol")
			return
		}
		output(w, 200, d)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 200 {
		failure(w, 400, "query too long")
		return
	}
	limit := protocolPageInt(r.URL.Query().Get("limit"), 50)
	if limit < 1 || limit > 200 {
		limit = 50
	}
	start := protocolPageInt(r.URL.Query().Get("start"), 0)
	filter := `($1='' OR p.code ILIKE '%'||$1||'%' OR p.title ILIKE '%'||$1||'%')`
	var total int64
	if err = db.QueryRow(ctx, `SELECT count(*) FROM siui_data_protocols p WHERE `+filter, q).Scan(&total); err != nil {
		failure(w, 500, "cannot count protocols")
		return
	}
	rows, err := db.Query(ctx, `SELECT `+fields+` FROM siui_data_protocols p WHERE `+filter+` ORDER BY p.code LIMIT $2 OFFSET $3`, q, limit, start)
	if err != nil {
		failure(w, 500, "cannot list protocols")
		return
	}
	defer rows.Close()
	docs := []protocolDocument{}
	for rows.Next() {
		var d protocolDocument
		if err = rows.Scan(&d.ID, &d.Code, &d.Title, &d.SourceName, &d.SourceDate, &d.SourceURL, &d.Ranges, &d.UpdatedAt); err != nil {
			failure(w, 500, "cannot read protocols")
			return
		}
		docs = append(docs, d)
	}
	if rows.Err() != nil {
		failure(w, 500, "cannot read protocols")
		return
	}
	_, admin := m.identity(r)
	listOutput(w, 200, docs, total, map[string]any{"canImport": admin, "limit": limit, "start": start})
}
func (m *Module) protocolLinkHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		failure(w, 405, "GET required")
		return
	}
	code, id, err := protocolLookup(r)
	if err != nil {
		failure(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	db, err := m.database(ctx)
	if err != nil {
		failure(w, 503, err.Error())
		return
	}
	var documentID, documentCode string
	err = db.QueryRow(ctx, `SELECT p.id::text,p.code FROM siui_data_protocols p WHERE `+protocolSelector, code, id).Scan(&documentID, &documentCode)
	if errors.Is(err, pgx.ErrNoRows) {
		failure(w, 404, "protocol PDF not imported")
		return
	}
	if err != nil {
		failure(w, 500, "cannot find protocol")
		return
	}
	now := time.Now().Truncate(time.Second)
	expires := now.Add(24 * time.Hour)
	token, err := m.protocolDownloadToken(documentID, now, expires)
	if err != nil {
		failure(w, 500, "cannot create download URL")
		return
	}
	scheme := "http"
	if m.requestHTTPS(r) {
		scheme = "https"
	}
	u := url.URL{Scheme: scheme, Host: r.Host, Path: protocolDownloadPath, RawQuery: url.Values{"token": {token}}.Encode()}
	output(w, 200, map[string]any{"id": documentID, "code": documentCode, "url": u.String(), "expiresAt": expires, "expiresIn": 86400})
}
func (m *Module) protocolDownloadToken(id string, now, expires time.Time) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{Issuer: "wisemed-siui-data", Audience: jwt.ClaimStrings{"siui-data-protocol-download"}, Subject: id, IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(expires)}).SignedString(m.key)
}
func (m *Module) protocolDownloadHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != "GET" && r.Method != "HEAD" {
		failure(w, 405, "GET or HEAD required")
		return
	}
	raw := r.URL.Query().Get("token")
	if raw == "" || len(raw) > 4096 {
		failure(w, 401, "invalid or expired download URL")
		return
	}
	c := &jwt.RegisteredClaims{}
	token, err := jwt.ParseWithClaims(raw, c, func(*jwt.Token) (any, error) { return m.key, nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("wisemed-siui-data"), jwt.WithAudience("siui-data-protocol-download"), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if err != nil || !token.Valid || c.IssuedAt == nil || c.ExpiresAt == nil || !c.ExpiresAt.After(c.IssuedAt.Time) || c.ExpiresAt.Sub(c.IssuedAt.Time) > 24*time.Hour {
		failure(w, 401, "invalid or expired download URL")
		return
	}
	if _, err = uuid.Parse(c.Subject); err != nil {
		failure(w, 401, "invalid download URL")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	db, err := m.database(ctx)
	if err != nil {
		failure(w, 503, "database unavailable")
		return
	}
	var pdf []byte
	var code string
	var updated time.Time
	err = db.QueryRow(ctx, `SELECT code,pdf,updated_at FROM siui_data_protocols WHERE id=$1`, c.Subject).Scan(&code, &pdf, &updated)
	if errors.Is(err, pgx.ErrNoRows) {
		failure(w, 404, "protocol is no longer available")
		return
	}
	if err != nil {
		failure(w, 500, "cannot read protocol PDF")
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	name := "protocol-" + strings.NewReplacer("/", "-", "\\", "-").Replace(code) + ".pdf"
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeContent(w, r, name, updated, bytes.NewReader(pdf))
}
