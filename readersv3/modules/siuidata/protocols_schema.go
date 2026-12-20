package siuidata

// Only the current document is retained. Source fingerprints are import metadata,
// not archived PDFs. Updating a code replaces both its text and original PDF pages.
const protocolSchema = `
CREATE TABLE IF NOT EXISTS siui_data_protocols (
 id uuid PRIMARY KEY, code text NOT NULL UNIQUE, title text NOT NULL,
 body text NOT NULL, pdf bytea NOT NULL, page_ranges jsonb NOT NULL,
 source_group text NOT NULL, source_name text NOT NULL, source_url text NOT NULL DEFAULT '',
 source_date date NOT NULL, source_sha256 text NOT NULL,
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS siui_data_protocol_source ON siui_data_protocols(source_sha256);
CREATE TABLE IF NOT EXISTS siui_data_protocol_sources (
 sha256 text PRIMARY KEY, source_url text NOT NULL, source_name text NOT NULL,
 source_date date NOT NULL, etag text NOT NULL DEFAULT '', last_modified text NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS siui_data_protocol_job (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), id uuid NOT NULL,
 status text NOT NULL, actor text NOT NULL, result jsonb NOT NULL DEFAULT '[]',
 error text NOT NULL DEFAULT '', started_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz
);
INSERT INTO siui_data_schema_version VALUES(13) ON CONFLICT DO NOTHING;
`
