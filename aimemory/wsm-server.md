# WSM Server — AI memory

Updated: 2026-09-24. This describes the current checked-out implementation, not a
running production deployment. Paths are relative to the repository root. The
application directory/binary is `wsm-server` (also called WSM/WiseMED WSS).
Read `wsm-server/AGENTS.md` first. This memory supersedes the 2026-09-21 audit:
its unauthenticated test-token endpoint, permissive role checks, missing TLS,
copylocks diagnostics and payload logging are no longer the current architecture.

## Start here

- `wsm-server/docs/remote-control.md`: equipment initialization, credentials,
  presence, generic API messages, control-window handoff and exclusions.
- `wsm-server/docs/protocol.md`: JWT, hello, 1:1/1:N, replies, scopes and failures.
- `wsm-server/docs/operations.md`: external TLS, installation, secrets and reload.
- `readersv3/docs/wss-control.md`: shared reader/utility setup and test commands.

## Architecture and boundaries

A central Go HTTPS/WSS process routes JSON between independently networked clients.
Each authenticated connection belongs to exactly one WiseMED instance (`tenant_id`).
Routing, presence, lists, topics, statistics and optional WiseMED HTTP upstreams
are tenant isolated. The hub has no analyzer business logic or patient database.
State is in memory; there is no durable queue, replay, offline command delivery,
cluster bus or exactly-once execution. An ACK confirms queue admission only.

All 26 equipment applications in `readersv3` share this transport: 22 readers,
`barcodeprinter`, `anaf-docsmart`, `esignature-server`, `signing-pad-utility`.
`update-server` is distribution infrastructure and is deliberately excluded.
Existing deployed binaries must be rebuilt/updated; changing this source does not
update installed software automatically.

Startup sequence is important:

1. Initialize/reinitialize equipment through the existing **WiseMED HTTP API**
   (`PUT /administrative/analyzer`), not through WSS. Concurrent startup callers
   share serialized initialization.
2. Persist/obtain a valid WiseMED `echipament_id` before attempting WSS. The signed
   `equipment_id` identifies the equipment; `reader_id` remains the app identity.
3. Obtain a JWT and open outbound WSS; green connected state requires `hello_ack`.
4. Reconnect after 30 seconds on failures. The UI shows a countdown; clicking
   disconnected status requests an immediate retry. Explicit local Disconnect
   pauses retries until Reconnect. A remote reconnect writes its reply first.

NAT/VPN/subnets need only permit outbound access to central WSS and WiseMED HTTP.
The browser never connects directly to a reader IP. `remote_ip` is the peer address
observed by the server, possibly the NAT/VPN/proxy address, not a discovered LAN IP.

## Authentication, keys and TLS

Native TLS uses operator-supplied PEM certificate/fullchain + private-key files,
TLS 1.2 minimum. Certificate verification remains enabled in readers; an optional
`ca_file` adds a private CA. Plaintext requires an explicit opt-in:
`allow_insecure_loopback` restricts the bind address to numeric loopback;
`allow_insecure_http` (added 2026-09-23) also permits private container-network
listeners such as 0.0.0.0 behind Nginx. TLS remains required by default. Omit the
TLS block for HTTP; configured certificates are still validated and used even if
HTTP opt-in is true. Never expose the plaintext backend publicly. New templates:
`deployments/config.http.yaml` and `deployments/nginx-wsm.conf`; build.sh includes
both. Local `output/deployments/local/config.http.yaml` preserves existing keys
and tenant settings while using 127.0.0.1:8090 HTTP. The original TLS config remains.
Public clients still use HTTPS/WSS; Nginx preserves Host including port for ticket
origin validation. No forwarded header bypasses JWT/tenant/origin checks.
Verified this mode with an actual temporary Nginx TLS listener proxying to an
HTTP WSM listener: health, control UI, JWT WebSocket upgrade and hello_ack passed
with TLS certificate verification. Both temporary processes were stopped. Server
race tests and vet passed, including explicit HTTP opt-in/default rejection tests.

JWT is HS256 with required `kid`, `iss`, `aud`, `sub`, `tenant_id`, `role`,
`client_id`, nonempty `scopes`, `iat`, `exp`; role is browser/reader/service.
Readers additionally carry reader/equipment identities. A key is bound to a tenant
and allowed roles/scopes; device keys may also bind subject, reader_id and
equipment_id. Claimed scopes must be a subset of the key's permissions. JWT expiry
closes the socket. Default maximum token lifetime is 900s.

Secrets live in `secret_file` or `secret_env`, minimum 32 bytes; no source secrets
or public token generator. `wsmctl keygen` writes a new protected file;
`wsmctl token` is an offline operator utility. The tenant master key belongs only
on trusted server/backend systems. Per-device `device_key` credentials are allowed
only with server-side identity restrictions. Reader auth modes:

- `device_key`: equipment key from WiseMED initialization or external secret file;
- `token_endpoint`: configured relative authenticated WiseMED HTTP route returning
  a JWT; that backend route must actually be implemented/provisioned externally;
- `token_file`: read JWT file on every attempt; an external issuer refreshes it.

Bearer Authorization works for native clients. Browser JWT uses `wsm.v1` and
`wsm.jwt.<JWT>` subprotocols; query tokens are disabled by default. Explicit allowed
origins apply. Server responses negotiate only `wsm.v1`, never echo the credential.

A successful Unix SIGHUP reload atomically loads config/keys/certificate, invalidates
unused control tickets and closes **all** sockets, including other tenants and
pre-hello connections. Invalid reload keeps the previous configuration. Listener,
TLS mode and server limit changes require restart; Windows uses restart. Logs go
to stderr/journal and omit credentials, query strings and medical message bodies.

## Routing and common API adapter

Envelope: type, request_id, correlation_id, target, payload; the server stamps
sender identity/tenant/scopes and transport metadata. Never trust caller-provided
sender fields. IDs are bound at hello and cannot be changed by repeated hello.
Only non-browser connections enforce uniqueness per tenant+client_id and nonempty
tenant+equipment_id. Authenticated browsers may share both identities across tabs;
each tab retains its own connection_id and does not reserve equipment identities.
reader_id denotes the application type and may repeat within a tenant.

Targets include connection/reader/equipment, their explicit ID lists, client_type,
topic, self and all. No target or legacy broadcast=true is rejected. List/broadcast
routes require route:broadcast in addition to the message scope. A target in
another tenant is indistinguishable from an absent target.

`equipment.status` supports one ID or up to 100 IDs; `equipment.list` and
`list_connections` expose tenant-local presence. HTTP GET `/api/equipment/{id}` and
`/api/connections` require JWT+connections:read. Public `/healthz` is liveness only.
Reader diagnostics support device.ping, ws.reconnect and debug.message, gated by
route:command + devices:debug when a reader initiates peer commands.

The universal command is `api.request`, requiring route:command + api:invoke:

```json
{"type":"command","request_id":"example-1","target":{"mode":"equipment","equipment_id":"42"},"payload":{"command":"api.request","args":{"method":"GET","path":"/api/status"}}}
```

`readersv3/shared/apibridge` invokes the **existing local HTTP mux in-process** with
a verified principal. No loopback HTTP request or second implementation of the API
is used. Local session checks recognize that principal; api:admin enables endpoints
that require an admin session. Ordinary local users cannot use WSS administration,
open/debug/bridge to inherit privileged runtime credentials.

Result is reply.payload `{kind:"api.response",status,content_type,headers,body}`
or `body_base64` for binary. HTTP error status is preserved; routing ACK is not the
result. Request bodies use JSON body or base64+content_type (multipart supported).
Methods: GET/HEAD/POST/PUT/PATCH/DELETE. Decoded request and raw response maximum
4 MiB; production max_message_bytes is 8 MiB to allow base64/envelope overhead.
The bare config default remains 1 MiB; do not omit the larger production setting
when large API transfers are needed. Requests time out; commands with side effects
are not automatically replayed after ambiguity/disconnect.

Exclusions: HTML/static UI, HTTP streaming/WebSocket upgrades, local cookie
login/logout, and `/api/wss/open`, `/api/wss/debug`, `/api/wss/bridge` inside the
adapter (prevent delegation/relaying beyond a scoped equipment). Existing hardware
operations still require their drivers and actual hardware. Printing uses JSON
models rendered by the browser; eSignature demo uses the common HTTP command
handler through WSS instead of opening the local /ws/demo socket.

## Remote control window

The same bundled local UI is packaged centrally under `/control/`; its assets are
ordinary static HTTP(S), but API data is exclusively WSS. `wss-remote.js` is loaded
before app.js, converts fetch requests into api.request, preserves status/binary
responses, correlates concurrent replies, supports AbortSignal and bounded request
timeouts, and keeps navigation under /control with a logical route query.

An admin clicks Open in Debug WSS. Local POST `/api/wss/open` asks the central
`control.ticket` command for a cryptographically random single-use ticket. It is
usable within one minute; the resulting browser lease is at most five minutes and
never exceeds the parent JWT expiry. Child role is browser, client_id is control,
and the server permits only ping and api.request to the selected equipment.
Tickets cannot delegate more tickets. No credential appears in URL or storage.

The child sends `wsm-control-ready`/`wsm-control-refresh`; the opener responds with
`{type:"wsm-control-auth",ticket}`. Both sides validate exact origin and window
source. The socket uses `wsm.ticket.<ticket>`. Manual standalone ticket entry is
also supported. First API calls wait for the first successful authentication even
if credentials arrive late or an initial handshake fails. Canceled calls are never
replayed. Subsequent disconnected/renewal retries use a 30s countdown. Remote
logout closes only the control session, not the equipment connection.

Local WSS routes in every equipment app: GET status, PUT settings, POST control,
debug, bridge and open under `/api/wss/`. `/api/wss/bridge` is the reusable local
example endpoint for sending a chosen HTTP API method/path/body to a peer using WSS.
Remote UI hides prohibited relay actions and distinguishes browser reconnection
from reconnection of the selected equipment.

## Source map

| Path | Responsibility |
| --- | --- |
| `wsm-server/cmd/wsm-server/` | Startup, validation flags, signals |
| `wsm-server/cmd/wsmctl/` | Offline key generation/token issuance |
| `wsm-server/internal/config/` | Strict YAML, secrets, tenant policy, TLS |
| `wsm-server/internal/server/auth.go` | JWT claims and permission validation |
| `wsm-server/internal/server/server.go` | HTTP/WS lifecycle, authorization, dispatch |
| `wsm-server/internal/server/control.go` | Single-use tickets and static control assets |
| `wsm-server/internal/server/hub.go` | Tenant registry, routing, queues, snapshots |
| `wsm-server/internal/server/wisemed.go` | Equipment queries, optional per-tenant HTTP proxy |
| `readersv3/modules/ws/module.go` | Shared reader auth, reconnect, dispatcher and traces |
| `readersv3/shared/apibridge/` | Reuse of HTTP handlers and verified principal |
| `readersv3/modules/localhttp/wss.go` | Authenticated local WSS management endpoints |
| `readersv3/modules/localhttp/ui/wss-remote.js` | Browser remote transport |
| `readersv3/modules/wisemedapi/` | HTTP initialization and token endpoint |
| `wsm-server/integration/` | Separate Go module for server+reader TLS integration |

The historical module path is `wisemed-labreaders/serverlast/wsm-server`; it does
not imply a `Server Last/` folder. Server and readersv3 are separate Go modules.

## WiseMED administrator console (2026-09-24)

Embedded UI `/admin/` provides an allowlisted browser CLI: `help`, `add <equipment_id>
[reader_id]`, `list`/`devices`, `key <equipment_id>`, `clear`, `logout`. It cannot
execute OS commands. Enable `admin.enabled` and set `admin.public_origin` to the
exact public HTTPS origin, including nonstandard port; loopback HTTP is allowed
only for explicit development. Login is tenant-scoped PUT /administrative/login
against the configured tenant.wisemed HTTPS API using its backend credential.
Only explicit canonical user_type -1 is accepted, with a login token and no
failure response. User type 0 or another negative type is NOT administrator here.
Passwords/WiseMED tokens are not persisted. Random server sessions have bounded
TTL, HttpOnly/SameSiteStrict cookies (Secure in HTTPS), CSRF+exact-origin mutation
checks, login rate limits, and reload invalidation.

Generated equipment records live in `security.device_keys_file`, a separate
writable0600 YAML registry loaded with main config. Atomic persisted writes precede
publishing new auth state; adding devices doesn't disconnect existing peers.
Main config can stay read-only; Docker needs persistent writable /var/lib/wsm-server
(UID/GID65532). systemd StateDirectory provisions the equivalent. This is still
single-active-instance state, not shared horizontal scaling. Registry is secret
material and excluded from image/Git. No master/backend keys are displayed.

Creation generates a device key bound to tenant/equipment and a generated subject;
New creation requires reader_id (application type), with optional client_id
defaulting to reader_id. Legacy empty bindings remain readable. Reader JWT still must contain its real reader_id. Default generated
permissions cover reply/event/diagnostics, not api:invoke/admin. Returned identity
fields and secret are pasted into Debug WSS. `list` includes admin-managed devices
(including offline), not arbitrary master/static keys, and never contains secrets;
explicit `key` retrieves a managed device key for the same tenant (user requested
retrieval, not one-time-only semantics). UI keeps it in an ephemeral separate
panel, not history/browser storage. Delete API revokes generated credentials.

Reader `modules.wisemed-ws.device_secret` now has a masked editable UI field and
YAML persistence. Blank save preserves the existing key; settings API returns only
`device_secret_configured`. Auth precedence is explicit device_secret, secret_file,
then api_key_echipament. Source updates apply to all26 shared applications; rebuild
installed readers to get the field. Keys aren't returned by reader status API.

Local runtime admin config was prepared for both https://wslocal.wisemed.eu/admin/
and https://wslocalhost.wisemed.eu/admin/ (2026-10-27) and
tenant local, reusing Yumizen's existing HTTPS WiseMED API configuration. API key
was copied privately to ignored output/deployments/keys/local-wisemed-api.key;
registry path is output/state/device-keys.yaml. No live login/request was made.
Real WiseMED authentication must still be verified by the operator. Read
wsm-server/docs/admin-console.md for API/config/provisioning details.

Admin aliases (2026-10-27): `admin.public_origins` accepts an explicit list;
legacy `public_origin` remains additive and compatible. Every configured origin
is validated with the existing HTTPS/loopback policy. Host and Origin must match
the same entry, including port; allowlisted aliases cannot send cross-origin
requests to each other. Cookies stay host-only and use the matched origin's
scheme for Secure. Local source/runtime configs list both aliases. A rebuilt
server and restart are required for the new configuration field.

## Build, tests and remaining deployment work

Docker packaging added 2026-09-23: build from repo root with
`docker build -f wsm-server/Dockerfile -t wisemed-wsm:local .`. Multi-stage image
contains static server/wsmctl binaries, system CAs and the four shared UI assets
at `/opt/wsm-server/control`; no runtime repository dependency. UI is packaged
alongside the binary, not go:embed. Dockerfile-specific ignore excludes deployment
secrets and runtime data. Mount config/certs/keys under `/etc/wsm-server`, readable
by UID/GID 65532; use address 0.0.0.0 and control_ui_dir /opt/wsm-server/control.
The GoLand source-relative control_ui_dir remains a development-only setting.
Docker daemon was unavailable during this change, so the image itself has not
been built/run locally; isolated directory deployment is verified separately.

Local GoLand startup was consolidated on 2026-09-23 at user request:
`Last ServerWS` uses working directory `wsm-server/output`, arguments
`-config deployments/config.yaml --showlog`. Main defaults to deployments/config.yaml
and logs the resolved absolute path. There is no automatic search/fallback to local/.
Source deployments/config.yaml is now a valid HTTP template; runtime config lives
in output/deployments/config.yaml, allows HTTP on 0.0.0.0:8090, omits TLS, references
keys/local-backend.key and ../control. Old source/runtime configs were backed up in
ignored output/deployments/.backups; old local/ TLS files are retained but inactive.
prepare-local.sh creates missing config/key and refreshes output/control assets;
it preserves existing configuration/keys. Credentials/issuer were retained from
the prior local setup; real reader provisioning and public origins remain operator
configuration. The production TLS template remains available.

The combined repeatable suite is `wsm-server/verify.sh`; it runs the module checks,
app builds, Node tests and the real-delay integration test. Equivalent commands:

```sh
cd wsm-server
go test -race ./...
go vet ./...
./build.sh
cd ../readersv3
go test -race ./...
go vet ./...
node --test modules/localhttp/ui/wss-ui.test.cjs modules/localhttp/ui/wss-remote.test.cjs
cd ../wsm-server/integration
go test -race -v ./...
```

`build.sh` packages binaries, production config template, systemd unit, docs,
example reader and copies the shared static UI to dist/control. It includes no
secrets or certificates. `server.control_ui_dir` selects the installed assets;
use an absolute deployment path or a path relative to the config directory.
Legacy accepted_keys configurations are incompatible with the strict schema.
The source config.yaml is now HTTP; config.production.yaml is the direct TLS template.

Tests cover JWT failures, tenant routing, role/scope restrictions, origins, expiry,
reload/revocation, hello/rate/connection limits, duplicate identities, backpressure,
50 actual WSS sockets, external TLS certificates and clean shutdown. Proxy tests
use simulated TLS WiseMED upstreams. Reader tests cover initialization, auth/config,
API bridge and local admin restrictions. Browser tests cover transport state,
countdown, correlation, cancellation, binary/empty bodies and secure ticket handoff.
The integration module uses a real TLS hub and real reader transport, simulated
WiseMED/hardware, and includes an approximately 31s real retry check.

Completed local verification on 2026-09-22: server and readersv3 full
`go test -race ./...` and `go vet ./...` passed; `go build ./apps/...` passed for
readersv3. TLS server/reader integration passed, including the actual 30s retry
(about 32s total). UI tests passed (9 WSS UI + 12 remote transport). Final native
and Linux amd64 WSM binaries were built with Go 1.26.8; binary govulncheck reported
no vulnerabilities. These are local test results, not deployment certification.
Actual headless Chrome smoke also passed using unchanged shared UI assets and
remote bootstrap with simulated API/WebSocket data: normal reader, barcode,
Docsmart and eSignature startup/navigation, popup ticket handoff/reload, print,
help and logout. No JavaScript runtime errors or direct remote HTTP API/help calls
were observed. This browser check is separate from the real TLS socket test.
Reader preview artifacts were built under
`readersv3/dist/wss-preview/20260921T225216Z`: all 26 darwin-arm64 equipment apps
plus a Windows 386 eSignature package with its DLL. Native executable version
checks passed; the Windows package still needs validation on Windows/hardware.
Native server artifacts are under dist/bin; Linux artifacts under
`dist/linux-amd64/bin`. `WSM_OUTPUT_DIR` selects build output independently.

No central-server installation, real DNS/certificate deployment, real WiseMED
backend integration or physical analyzer/PAD/printer validation was performed.
Real tenant/device secrets, external certificate/key paths and optional token
backend route remain operator provisioning work. Test success does not establish
production load capacity or operation of every analyzer protocol on real hardware.
Use dedicated temporary config/keys/CA and loopback for further checks; do not
contact live WiseMED or overwrite deployment/runtime state merely to test routing.

Verification on 2026-09-24 for admin provisioning: server and readersv3 full race
suites and go vet passed; readers go build ./apps/... passed. Combined Node tests
passed (12 remote transport, 10 reader WSS, 4 admin). Headless Chrome admin smoke
passed with a simulated backend. Backend tests include strict role rejection,
CSRF/origin/session/tenant isolation, concurrent persisted creates, actual config.Load
restart, persistence failure, and real TLS device authentication/revocation. Ordinary
key additions preserve unrelated sockets and preissued remote tickets; only explicit
Reload increments the authentication epoch. Real WiseMED login remains untested.
Server/reader TLS integration was rerun after the authentication-epoch fix and
passed (31.4s, including reconnect delay). Native and Linux amd64 packages were
rebuilt, and the active output/deployments/config.yaml passed -check-config.

Admin console now supports `edit <equipment_id> <reader_id>`,
`edit <equipment_id> --remove-reader`, and `delete <equipment_id>`.
PATCH /admin/api/devices/{keyID} requires reader_id (empty string removes binding),
preserves key/subject/secret, persists atomically and closes only this device's
sockets for reauthentication. DELETE revokes WSS access, not the WiseMED record.
reader_id is the runtime application's text identity, not the WiseMED numeric ID.
Server race suite and vet passed for this change; tests cover edit auth/CSRF/tenant
isolation, validation, persisted binding/secret retention, real TLS disconnection,
JWT restriction add/remove and failed edit/delete writes leaving state unchanged.

2026-09-24 live troubleshooting: public wslocal.wisemed.eu TLS validated, but
GET /healthz timed out both through Nginx and directly on localhost:8090. The
WSM process was in TX (stopped/traced), parent debugserver: debugger pause prevented
HTTP handling. Reader saved issuer already matched server https://localhost:8443
(the earlier screenshot had a mismatch). No certificate bypass or proxy change
was needed. Reader connection diagnostics now distinguish DNS, TLS trust/name,
refusal and timeout without exposing raw errors; reconnect immediately clears
stale paused phase. Admin key instructions now refer to the editable Cheie WSS.

Admin device permission editor (2026-09-24): `rights <equipment_id>` lists a server
catalog with explanations/check marks; `toggle <numbers>`, `save`, `cancel` manage
an unsaved browser draft. Device.Scopes optional YAML list preserves legacy defaults
when absent. PATCH accepts scopes and/or reader_id, validates an allowlisted catalog
and api:invoke -> route:command, api:admin -> api:invoke dependencies. Effective
scopes appear in list/key responses. Persist-before-publish and targeted disconnect
apply; update/delete also invalidate pending tickets with matching tenant+subject.
Reader requested scopes are still configured separately; console prints CSV after
save. Do not silently expand device privileges or master credentials.
Live read-only configuration test through wslocal.wisemed.eu passed: reader secret
and issuer matched, device JWT status 200 and equipment 1 online. Temporary operator
WebSocket got a ticket, ticket socket hello_ack, and routed GET /api/status returned
200 through WSS. The device itself lacked api:invoke; no analyzer operation or
permission modification was performed against live state. Server full race tests
and vet plus six Node admin tests passed for permission editing.

Docker versioning: build-docker.sh (repo root invocation) generates UTC timestamp
YYYYMMDD-HHMMSS without Git SHA, defaults linux/amd64 for EC2 x86_64, passes
WSM_VERSION build arg and OCI version label, loads timestamped image and exports
atomically to dist/docker/wisemed-wsm-<timestamp>.tar.gz. Binary --version and startup
logs use injected main.buildVersion; source-only builds show dev. build.sh injects
a timestamp too. Dockerfile direct build has timestamp fallback for binary, but
automatic image tag/export require build-docker.sh. Shell syntax and mocked Docker
export pipeline verified; native version-injected binary compiled and checked.
Actual cross-platform Docker build not performed in this change.

Root make-wsm-docker.sh delegates to build-docker.sh, preserving the user export
destination ~/dockers and amd64 default. No fixed :1 tag/archive remains. Wrapper
works from any working directory; verified with mock Docker and temporary output.

Root update-wsm.sh installs timestamped archives from the fixed private SSH repo
git@github.com:AlwaysSmarter/dockers.git. Run as SSH-equipped ec2-user; sudo Docker
fallback. Default latest tracked archive or explicit version; checks gzip, host
architecture, binary version and config before replacing. Uses immutable image ID,
standard /srv/wsm mounts, localhost8090, hardening/log rotation, health polling,
rollback traps preserving old container settings, cache flock and temporary clone
cleanup. No secrets/production state modifications or Git push performed locally.
Offline orchestration tests passed (success, rollback, preflight rejection, same
image no-op); actual EC2/private repo access has not been tested. Docs docker-update.md.

2026-10-27 updater SSH identity fix: clone explicitly uses ~/.ssh/github_dockers
with -F /dev/null, IdentitiesOnly=yes and BatchMode=yes, overriding inherited
GIT_SSH_COMMAND and ignoring other SSH config/agent identities. Normal host key
verification remains enabled. Missing/unreadable key fails before Docker work.
Offline tests cover identity selection/quoting and missing-key failure; EC2 access
has not been verified locally.

2026-09-29 Docker build fix: user hit Go compiler SIGSEGV while running AMD64
builder under emulation on M2. Dockerfile now uses FROM --platform=$BUILDPLATFORM
and cross-compiles both binaries with CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH.
Actual ./make-wsm-docker.sh completed on Docker Desktop ARM64; output image
wisemed-wsm:20260928-213907 is linux/amd64, docker run --version returned the same
UTC version, and ~/dockers/wisemed-wsm-20260928-213907.tar.gz passed gzip -t (~10MB).
This supersedes the prior untested-Docker limitation for build/export; not an EC2
deployment test. No push or remote deployment performed.

2026-09-29 admin UI diagnosis: failed commands previously displayed errors only
in the notice footer, cleared by the next command; authenticated action errors
now also remain in text-only command history. Empty list after add requires the
actual API error; check registry path and writable state mount, not an extra save.
Creation persists immediately; save applies only the rights editor.

### SIUI utility integration (2026-09-29)
- The new readersv3 `siui-bridge` utility exposes its authenticated HTTP API through the existing WSM `api.request` adapter; no new WSM message protocol. Validation submission returns a job ID promptly, and callers poll `/api/siui/validations/{id}` to stay within the per-message deadline.
- Standard shared control UI now includes `/settings/siui`, certificate selection and validation testing when the target protocol is `siui`. Rebuild shared control assets when distributing this UI. Administrative certificate/settings actions require api:admin; job history is tenant/subject scoped. No .cer export or token PIN transmission over WSM.
- SIUI now also exposes synchronous passive api.request actions: POST /api/siui/ocsp-test, /insured and /personalization. Timeout25s fits bridge30s; personalization requires api:admin and returns bounded base64 file bytes for browser download. These routes never call validateReport. Shared UI adds separate passive buttons and explicitly labelled offline fixture test; rebuild static assets to expose them in central WSM control UI.

## SIUI Bridge client identity (2026-10-16)

SIUI protocol sends hello client_type siui-bridge; JWT authorization role is service with existing equipment/reader binding. Keys must allow service; external token issuers/files must issue service tokens. WSM accepts optional reader_id for service only with valid reader/equipment IDs and preserves key identity constraints. WSM permits this service subtype, enforces duplicate device identity for it and allows client_type routing with route:broadcast. Update WSM before deploying the new bridge. Other client types and authorization roles are unchanged.

## Local tenant rename (2026-10-16)

Operator renamed the runtime tenant from local to wisemed-local. Migrated the two
existing output/state/device-keys.yaml tenant references to wisemed-local, retaining
keys and identities. Protected backup remains beside the registry. Installed
output/bin/WSM_Server -check-config passed against output/deployments/config.yaml.
No server restart or live login performed. Existing readers/token issuers must use
the renamed tenant in JWT claims; changing only the main config is insufficient.

## Startup configuration guidance (2026-10-16)

cmd/wsm-server now prints tenant-rename recovery steps after a configuration-load
failure: main tenant/static-key references, generated registry references with
backup/preservation instructions, and reader/external JWT tenant settings. The
original error remains first; guidance is explicitly conditional on a tenant rename.
Includes the actual config path and validation/restart instructions. Verified Go
command/config package checks and a missing-file startup smoke (nonzero exit and
console guidance). Existing installed binaries require rebuilding to include it.

## SIUI generated-key handshake correction (2026-10-16)

Generated device keys now allow reader and service roles, retaining their existing
tenant/subject/reader/equipment bindings and granted scopes. This fixes SIUI service
JWT rejection with admin-provisioned keys; existing registry records need no migration.
Regression checks cover generated-key TLS WebSocket upgrade and SIUI hello_ack,
ordinary reader authentication, denied browser role, mismatched identities and
ungranted api:invoke. Config/server race tests and vet passed.

Local SIUI equipment 18 requested api:invoke despite having default registry scopes.
Aligned its ignored runtime configuration with granted scopes, with a protected
backup; no server permission was added. Rebuilt output/bin/WSM_Server. Both local
processes were running under GoLand's debugger and were left running; restart WSM
and SIUI in GoLand to load code/config changes. Actual deployed connectivity has
not been verified; the successful TLS handshake check uses an isolated test server.

## Actionable WSS authentication diagnostics (2026-10-16)

WSM returns no-store JSON HTTP 401 with stable wsm_* error codes and Romanian
remediation instructions, and logs the same safe diagnostic. Validly signed JWTs
receive distinct role/scope, tenant/issuer/audience, subject/reader/equipment and
time diagnostics. Scope denial names the ungranted scope; invalid signatures and
unknown keys remain a common credentials error. No raw JWT/parser errors/secrets
are exposed. Ticket failures use safe generic guidance. Shared reader WSS consumes
bounded structured responses, closes the failed response body, logs connection
failures and preserves the detailed message in last_error. Proxy HTML/oversized
bodies fall back to operator guidance. Admin key views/help now show reader/service
roles. Commands and troubleshooting are in docs/admin-console.md.
Config/server and shared WSS race tests, vet and admin console Node tests passed.
Both output/bin/WSM_Server and readersv3/output/siui-bridge/bin/SIUI_Bridge were
rebuilt and replaced with backups. Runtime config validation passed. Existing
GoLand debug processes were left running and require restart to load these binaries.

## Topic subscription rights in admin (2026-10-16)

Added topics:subscribe as permission 10 at the end of DevicePermissionCatalog.
The admin rights UI consumes this catalog dynamically; validation now permits
explicit grants and persisted registries restore them. Default device scopes stay
unchanged. Existing WSM binaries must be rebuilt/restarted, then reload /admin/.
For a device requesting this scope, explicitly grant it via rights/toggle/save or
remove it from the client's requested scopes if subscriptions are unnecessary.
Registry restart regression covers persistence and opt-in defaults.

## Unified WSM permission order (2026-10-16)

Audited all 11 ValidScope values against admin and shared reader/utility UI.
Added wisemed:proxy as admin permission 11; topics:subscribe remains 10.
Shared localhttp UI lists all permissions in admin order with visible 1–11 labels;
checkbox values and existing selections/defaults remain unchanged. Cross-module
Node regression compares UI order to the admin catalog and catalog completeness
to ValidScope. Shared embedded UI applies to all WSM-enabled readers/utilities
when rebuilt; remote control assets must also be refreshed when packaging WSM.
No installed binaries, runtime permissions or secrets changed in this update.

## Consistent permission text (2026-10-16)

Preserved admin permission descriptions as the common titles for all 11 rights.
Shared reader/utility checkbox labels now use these exact titles. Admin catalog
adds info and example fields copied from reader help; rights prints both below
each numbered title. Cross-module UI regression verifies all four fields match.
Requires rebuilding installed applications and refreshing central control assets.

## On-demand admin permission details (2026-10-16)

rights now shows numbered titles only. After rights <equipment-id>, info <number>
[number ...] prints the selected catalog entries' extended info and examples
without modifying the draft or calling a write API. Uses the same positive safe
integer parsing/deduplication as toggle; out-of-range entries reject the command.
Help, visible command list and admin docs updated. Reader info controls unchanged.
Eight admin UI Node tests pass, including parsing, detail output and immutability.

## Persistent admin command history (2026-10-16)

Admin CLI history command and ArrowUp/ArrowDown navigation use a per-origin,
per-tenant/user localStorage history (last 1000 syntax-valid commands only).
Survives refresh/logout/browser and WSM restarts; clear only clears output.
Restores unfinished input after navigating forward; recall never executes.
No responses, displayed keys or login credentials are persisted. Storage failure
falls back to session memory with a notice. Tests cover restored history, drafts,
identity separation, invalid input and unavailable/corrupt storage.

## Browser SDK WSMServer and PHP JWT (2026-10-16)

Embedded public /sdk/wsm.js, independent of admin/control assets. Factory or new
WSMServer(url, browserJWT, options) auto-connects using subprotocol authentication;
all WSM discovery, ping, commands, API bridge, topics, events/replies use WebSocket.
No HTTP fetch in SDK; optional tokenProvider belongs to the authenticated WiseMED
backend. Ready/isConnected start only at hello_ack. Fixed 30-second reconnect,
expiry notification/provider, pending cleanup, bounded requests, no command replay.
API 1:1 responses are pinned to peer connection IDs; ACK is not API success.
Generic send exposes broadcast/group queue ACK with requestID and onReply events.
getClientsByType accepts any exact string, returns matching array or null, no alias.
Current SIUI type is siui-bridge, others in shared readersv3 remain reader; app
identity selection uses readerID/equipmentID. ClientID ambiguity rejects calls.

Sources: internal/server/sdk/wsm.js, docs/browser-sdk.md, examples/browser/ with
PHP HS256 helper, guarded illustrative token endpoint and example WiseMED page.
Endpoint session field names need integration with real WiseMED authentication;
no live endpoint installed. Browser keys must allow role browser; device-generated
reader/service keys are not browser keys. Origin must match the WiseMED page.
Build includes browser examples, SDK itself is embedded. Built separate package at
output/wsm-browser-sdk (repository root); active runtime not replaced/restarted.

Validation: go test -race ./..., go vet ./..., 32 Node UI/SDK tests passed;
real TLS WSS SDK test against Go WSM plus simulated SIUI peer passed with certificate
verification; PHP-generated JWT accepted by Go authentication. PHP lint passed.
No live WiseMED user/session, real device or public Nginx deployment tested.

## SIUIBridge browser wrapper (2026-10-16)

WSM embeds /sdk/siui-bridge.js, a wrapper over an existing WSMServer (no extra
socket/fetch). SIUIBridge.create returns null for no matching online bridge,
rejects ambiguity, and pins equipment/client identity across discovery refreshes.
All 34 WSDL-derived operations have grouped and flat methods; 23 auxiliary
method/route combinations cover settings, certificates, PIN, OCSP, invoices,
legacy validations, token issuance, status/catalog/OpenAPI and call/file reads.
Operations require stable operationId, submit once and poll by default. Explicit
wait:false, waitCall/waitValidation and chunked downloads supported. AbortSignal
abandons only local waiting; never claims to cancel remote CNAS work. Failed and
unknown remain errors; completed does not imply insured/business success.

Docs: wsm-server/docs/siui-browser-wrapper.md. Tests compare SOAP catalog and
explicit handler routes, exercise all methods, polling/abort/deadline/identity and
file chunk behavior. Existing TLS WSS wire test now exercises wrapper discovery
and status through a simulated SIUI peer. No real CNAS or physical token calls.

Shared apibridge now permits 130s for POST /api/siui/general/ocsp, /ocsp-test and
/invoice/package (previous generic30s undercut OCSP120s); other deadlines stay
unchanged and parent cancellation remains effective. SIUI binary rebuild needed
for these long operations. WSM build refreshed at output/wsm-browser-sdk; active
installations not replaced. Validation: 18 SDK Node tests, WSM race suite/vet,
reader apibridge + ws race tests passed.

## PHP inline signing secret (2026-10-17)

wsmBrowserToken accepts exactly one of config.secret (string) or secret_file.
Both sources trim the text and enforce the existing minimum32bytes. No YAML WSM
schema change: server keys still use secret_file/secret_env. Browser gets JWT only.
Startup guide documents direct PHP secret alongside file option; staged package
helper/docs refreshed. Interoperability test covers both sources against WSM auth.

## Consistent WSM naming (2026-10-17)

Canonical browser API is WSMServer, example instance objWSM, asset /sdk/wsm.js.
PHP helper is examples/browser/wsm-token.php and function wsmBrowserToken.
SIUIBridge consumes WSMServer; SDK tests/imports, embedded route and all technical
examples/docs use these names. Shared reader/utility diagnostics use WSM labels,
DOM IDs and /debug/wsm. Integrating pages must use the new names and asset path.
Staged output/wsm-browser-sdk rebuilt; active installations need normal updates.
Go WSM suite and reader localhttp tests passed, 31 SDK/shared UI Node tests passed;
optional DOM suite skipped because jsdom is unavailable. PHP syntax check passed.


## SIUI high-level wrapper update (2026-10-18)
SIUIBridge now reconnects disconnected WSM before requests (3 attempts, 5s each,
configurable); optional wsmFactory initializes a missing client. Never await a
stale ready indefinitely. Shared reconnects, bounded discovery/request/download,
no automatic POST replay. Named catalog operations finish polling, download by
default and optional processResult before returning. file options unzip/entry/
format/schema use SIUI Bridge file endpoint through WSM. XML JSON is a generic
ordered tree, not domain extraction. Server processing is bounded, uses only
bundled XSD and preserves owner checks; XSD retains existing 1MiB limit.
options.callwmapi forwards the persistent WiseMED callback including optional lt
in the WiseMED JWT; normal authenticated users may request callbacks, WiseMED
enforces write rights. Callback delivery is independent of browser processing;
getCall exposes delivery state, retryCallWMAPI retries delivery only.
See docs/siui-browser-wrapper.md and readersv3/apps/siui-bridge/docs/API.md.

callwmapi.file now prepares downloaded XML as file_json on the bridge before
persisting the callback body. Optional unzip/entry/bundled schema; same bounded
processing as file download. Examples/browser/siui-workflows.js demonstrates
insured + patient update, personalization JSON + /cnas/personalisation, and PARA
72h validation + /file/{id}/. Endpoints are illustrative PHP contracts, not
implemented here; completed is not semantic validation or callback confirmation.


XSD selection update: file processing validates by default, validateXSD:false
is the explicit escape hatch for newer CNAS definitions. Client schema names
are rejected. Bridge persists selected response schema in file metadata using
operation/partnerCategory. Personalization schemas copied from supplied docs;
PHM/REC ambiguous variants fail explicitly. Original raw ZIP/PDF unchanged.


objWSMSIUI global singleton is now the recommended browser entrypoint. Lazy
getWSM/wsmFactory, shared existing Bridge reconnection, totalTimeout 300s default.
Every async method resolves {success:true,data} or {success:false,error:string,
code,...}; legacy SIUIBridge retains throwing contract. No auto POST replay.
Syntax errors before invocation cannot be caught by wrapper.

objWSMSIUI requires no configure/create call: auto-detects window.objWSM and
global lexical let/const objWSM at invocation time. Missing WSM resolves a
failure envelope; URL/auth cannot be fabricated. Optional configure remains for
advanced overrides. Default bridge selection requires one online SIUI bridge.

Optional page-local objWSMSIUI tuning: setTimeouts, setReconnectOptions,
setPollingInterval, setWSM, useAutomaticWSM, selectBridge, getOptions, resetOptions.
Validated nonthrowing result envelopes; no persistence/server configuration or
socket disconnect. In-flight invocations snapshot settings; changes affect next
calls. Legacy configure remains available.

objWSMSIUI status telemetry: setStatusHandler(fn|null) global and per-call
onStatus, local requestId correlation, lifecycle stages, phase percent null
when unknown, bytes-based original-download progress. UI handler exceptions and
rejections isolated; no events after terminal completion/error/abort. Legacy
onProgress behavior unchanged. Completed denotes wrapper call, not callback
delivery or medical validation.


Default objWSMSIUI discovery now picks the first siui-bridge in the WSM list,
then pins identity. Explicit selectors and legacy SIUIBridge remain strict about
ambiguity. selectBridge({}) clears the pin for automatic reselection.


Documentation entrypoint: wsm-server/docs/siui-browser-quickstart.md, with
readable self-contained JS request builders and async UI functions for singleton,
insured/personalisation/72h callwmapi, status, retry, abort and tuning. Explicitly
clarifies callwsapi is not implemented; canonical option is callwmapi.
No runtime behavior changes in this documentation update.

## SIUI Bridge History hello compatibility (2026-10-18)

WSM accepts `client_type=siui-bridge-history` with signed role `service`, as for
`siui-bridge`. Exact signed client/reader/equipment identities remain enforced.
History participates in duplicate equipment/reader checks and client-type routing.
Verified locally with a generated device key and a real TLS WebSocket hello/ack.
The deployed WSM binary must be updated; changing/rebuilding History alone does
not change the remote hello allowlist. Shared reader diagnostics now retain the
WebSocket close reason when hello is rejected.

## Generic HTTP command wrapper (2026-10-19)

`GET /api/connections?client_type=<any type>` filters tenant-local discovery;
missing filter lists all. `POST /api/connections/{id}/commands` accepts
`{command,args,timeout_ms}` and waits synchronously for the actual WSS peer reply,
returning `{request_id,connection_id,response}`. Uses existing authorization and
identity stamping via a temporary service/browser hub connection, counted in
connection limits and removed after completion. Reply sender and correlation ID
are checked. Reload, subject revocation, expiry, shutdown, caller cancellation
and peer disconnect bound the wait; no automatic replay. Default 135000ms,
maximum 300000ms, also bounded by JWT expiry. HTTP command responses override
ordinary 10s HTTP write deadline. Nginx template read timeout 310s/body cap16m.
Details: `wsm-server/docs/http-commands.md`; generic PHP ext-curl wrapper:
`wsm-server/examples/php/WSMHttpClient.php`. Config names match relevant JS
transport options: connectTimeout5000/requestTimeout135000/totalTimeout300000,
connectAttempts3 only retries transient GET discovery errors, never POST.
Per-call options supported. SIUI job polling/download remains separate.
Requires WSM rebuild/restart and proxy timeout alignment; not deployed here.
Local verification passed: WSM `go test -race ./...`, `go vet ./...`, PHP syntax
and option validation; real PHP ext-curl -> TLS1.2 HTTP -> WSS simulated reader
round trip with verified private CA, actual delayed reply and remote 422 preserved.
The PHP constructor optionally accepts a trusted CA PEM path as fourth argument.

### SIUI Operations caller metadata (2026-10-21)

Routed commands/replies/events now include server-stamped `sender_ip` from the
connection peer, overwriting caller input. HTTP command temporary connections
also retain their HTTP peer IP. Reader API bridging passes this as Principal.SourceIP
for SIUI Operations auditing. Behind a proxy this is the proxy peer; no untrusted
forwarded header is used. Requires deploying the updated WSM binary; older servers
remain compatible but do not provide the IP. No production deployment performed.

### Prescription bridge coverage (2026-10-22)
The catalogue now exposes 40 SOAP operations, including generatePrescriptionSeries/getPrescriptionSeriesInfo (GENERAL, document/literal) and all 13 EPrescriptionWS operations: added processIssuedPrescription, getReleasedPrescription, cancelReleasedPrescription, updateInvoices. This supersedes the earlier processIssuedPrescription exclusion; validateEnlisted/validatePharmacyDrugs remain excluded. XML boolean parameters accept only true/false/1/0 strings; Debug and OpenAPI reflect that contract. Carnet responses preserve every raw return string, with no inferred structure or physician mapping. processIssuedPrescription/updateInvoices have syntax-only XML validation (no supplied XSD). Offline issuance/number allocation/storage/printing remain WiseMED responsibilities; CNAS operations require connectivity. See the prescription section in WSM wrapper docs and examples/browser/siui-prescriptions.js for aceOverWatch callbacks and stable generation IDs. No live CNAS writes or installed-service restart performed.
Local verification for this change: go test -race ./modules/siui ./modules/localhttp passed in readersv3; go test ./internal/server passed in WSM; both apps built successfully. SDK/example Node suites: 25 pass, 1 existing auxiliary-route coverage failure (missing dashboard in wrapper); SOAP catalogue parity and all new prescription/example cases pass. SIUI UI suite: 15 pass. Refreshed output/wsm-browser-sdk/bin/wsm-server and prescription docs/example; SIUI binary built to /tmp/wisemed-prescriptions-siui-bridge for verification, installed binaries were not replaced.

### Prescription null parameter and download correction (2026-10-22)
Corrected both SDK and backend for JSON null subUnitCode on generatePrescriptionSeries/getPrescriptionSeriesInfo only, using nullable catalogue metadata and SOAP xsi:nil=true. Required/unknown fields still reject null; null and empty-string payloads have distinct deduplication digests. The HTTP boundary uses string pointers to preserve null rather than silently converting it to empty. Debug blank subUnitCode sends null; OpenAPI declares nullable. Both catalogue operations now download the CNAS URL/size result through the existing HTTPS-origin-restricted download pipeline; values are URL+size, not individual carnets. This supersedes the prior raw-carnet-response assumption. SDK returns downloaded bytes in data.download.data by default. Reference: official PIAS specification §5.20 (portal.cnas.ro, v3.7.34 dated 2026-10-14). Backend race tests, including null-through-WSM-to-SOAP/file download and null/empty dedup isolation, passed; selected SDK/example suite 26 passed, excluding the previously known unrelated dashboard-route coverage failure; UI suite 15 passed. No CNAS operations invoked in verification.
Debug → CLINICE also lists getPrescriptionSeriesInfo and generatePrescriptionSeries; their operation group and general/* routes remain unchanged for SDK compatibility.
Refreshed local WSM output/bin/WSM_Server, SDK package binary/control/docs, and both local SIUI Bridge output binary paths after the fix. No running service was restarted and no real CNAS call was made.


## Browser/backend provisioning and tenant settings (2026-10-28)

The admin console now exposes tenant-scoped `tenant` / `tenant edit`, `browsers`,
`browser add/key/edit/rotate/rights/delete/list` and `origin add/delete`. Browser
keys support browser+service; default scopes exclude api:admin (editable using
rights). Static browser keys are listed masked and read-only. Managed credentials
are revealed only by explicit add/key/rotate in the temporary secret panel.
Tenant view masks the WiseMED upstream API credential as first3***last3; tenant
edit uses a form (blank secret preserves it), never command-history arguments.

The existing writable security.device_keys_file now has optional browsers,
tenant_origins and tenant_settings sections. Atomic 0600 writes preserve all
sections, including when editing readers. Full origin overrides can remove YAML
origins; tenant issuer/base URL/API credential overrides survive full Load and
reload. No production configuration or credential files were modified for this
work. Older binaries cannot read the extended registry. Tenant mutations remain
bound to the authenticated tenant, exact same-origin JSON and CSRF. Origin/key
revocation and browser rights updates close tenant sockets and invalidate its
control tickets; tenant settings edits also invalidate its admin sessions.
Source changes require a new server binary; PHP still emits browser JWTs and must
be updated to match any new issuer or rotated signing credential.

Validation for this change: Go tests with race detection and vet; admin JavaScript
command tests; full registry Load/reload persistence (including removed origins
and API-key overrides); real TLS WebSocket authentication, rejected origin and
credential rotation; UI smoke in IAB against disposable local tenant/upstream
fixtures. Linux/amd64 distribution built separately at
wsm-server/dist/browser-admin-linux-amd64-20261028.tar.gz. No deployed WSM process
was restarted; temporary smoke server and browser tab were closed.


## Daily operational logs and on-demand browser initialization (2026-10-28)

Main installs internal/logstore.Store as the standard Go logger writer: stderr
is always preserved, with daily UTC wsm-YYYY-MM-DD.log files. Optional
server.log_dir resolves relative to the config; default is logs/ beside the
writable device registry, falling back to ../logs beside config when no registry
is set. Directory/file creation modes are 0700/0600, startup fails on unavailable
storage, runtime disk errors keep stderr working. No automatic deletion.
Server receives the store through SetLogStore before serving. Admin logs/dates
and cursor-paginated logs endpoints require the existing WiseMED -1 session;
live is bounded polling (1s), reauthenticated each request. Tenant-marked lines
are filtered to the session tenant, generic diagnostics are shared. Strict date
filenames, regular-file checks and bounded reads prevent arbitrary file access.
Admin logs panel defaults to today UTC and supports date selection/live/stop.
JWT, origin and hello identity failures have safe operational diagnostics.

SDK autoConnect:false creates a dormant WSM client. ready/connect/network calls
connect on demand and share one flight; tokenProvider runs per connection, with
a timeout including token retrieval and rejection of late provider completions.
SIUI prefers connect over reconnect so concurrent initialization is not canceled.
WiseMED PHP checkout header keeps async SDK scripts; footer registers the SIUI
getWSM callback after script load and lazily creates WSM with tokenProvider and
both autoConnect/autoReconnect disabled. Token requests share a promise; no
XDEBUG_TRIGGER is sent. PHP issuer now supplies its secret_file config field.
Deploy both server embedded scripts and PHP templates; no live service restart
or real CNAS/WiseMED request was performed by these changes.

Validation: daily UTC rotation/mirroring, tenant filtering, invalid dates/symlinks,
bounded/incomplete reads and concurrent append/read pass under Go race tests.
Admin tests reject anonymous/non--1 users and stop reads after logout. IAB smoke
verified logs live (1s), current day selection, tenant isolation, stop and logout
against disposable fixtures; the tab/server were closed. 50 WSM JavaScript tests
and the WiseMED lazy bootstrap integration test pass. Linux/amd64 package:
wsm-server/dist/logs-lazy-linux-amd64-20261028.tar.gz. Live services were not changed.


### Configured browser key reveal (2026-10-28)

`browser key <key-id>` now explicitly reveals any loaded browser-capable key in
the authenticated tenant, including YAML/static keys. It uses the same -1 admin
session, same-origin POST and CSRF as managed key reveal; other tenants and
reader-only credentials are 404. Lists stay masked; secrets appear only in the
temporary panel, while audit logs contain tenant/key IDs only. Static policy
editing/rotation/revocation still belongs to YAML. UI distinguishes that restriction
from revealing a key and shows tenant origins for static credentials.

## SIPE catalogue / CNAS origins (2026-11-02)

SIUIBridge SDK now exposes 41 SOAP methods, adding clinice.getPrescriptionsSeriesNo(requestXml) from the 14.10.2026 EPrescriptionWS WSDL. It reads history by prescription series/number, not allocation. Source SDK catalogue parity and all named-method submission tests updated; 43 combined UI/SDK tests and go test ./internal/server passed locally. Reader defaults are SIUI https://siui.e-pias.ro and SIPE https://sipe.e-pias.ro, HTTPS/443; DocMED configuration is available through existing settings APIs and remote control UI, with no new DocMED SOAP implementation. See ../docs/cnas-endpoints-2026-10.md. Existing unrelated workspace changes preserved; no running WSM process restarted and no real CNAS calls made.

## DocMED SDK integration (2026-11-02)

Supersedes the configuration-only limitation in the prior CNAS note. Reader implements 22 DocMED methods separately at /api/siui/docmed/<ExactName>. SDK metadata/direct and safe singleton groups now include docmed; total 63 methods. downloadDocMedAttachment(callId) uses existing chunked file route with docmed_attachment=true on every offset, defaulting XSD off for ZIP bytes (the enclosing DocMED XML was already validated). Existing legacy methods and routes preserved. Remote control UI exposes DOCMED and synthetic request examples. No list-all-documents method exists; known-document retrieval needs CID/series/number/issue date. Read/write semantics, XSD caveat for undefined fpidType and local verification are in readersv3/apps/siui-bridge/docs/DocMED.md. Go server tests and 45 combined UI/DOM/SDK tests passed; local bundles rebuilt without restarting running services or contacting CNAS.

## DocMED variable forms / frontend dependencies (2026-11-03)

Reader Debug DocMED uses generated variable forms rather than XML textareas, posting fields through the same API/WSM adapter. Server builds/validates XML; raw parameters.requestXml stays compatible. New /docmed-forms.js frontend module and existing /siui-invoice.js are explicitly allowed in controlAsset at root and /control/, registered in server routes and included by build.sh/prepare-local.sh. Control still serves only named frontend assets; config/other files are not exposed. Added control module route tests. Local WSM/control bundles rebuilt, no running service restarted. WSM Go tests, reader Go race tests and 47 combined UI/DOM/SDK tests pass; the DocMED dropdown choices come from CNAS XSD enums and the available CAS nomenclature, not invented external codes.


## Browser eCard workflows example (2026-11-24)

`examples/browser/ecard-workflows.js` composes the existing `WSMServer.callAPI`
with the readersv3 asynchronous eCard operations/event subscription APIs. It
supports card insertion → read → backend file creation → service signing and
existing-file entry → CNP/CID check → signing. Business persistence is supplied
by three explicit callbacks; no new WiseMED endpoint/FID is claimed or created.
Stable backend operation plans, partial results, PIN challenge UI, report parts
with SHA-256 and GET-only resume are covered. `start({pendingPlan})` suppresses
new work during reload recovery. `examples/browser/ecard-wss-test.html` uses real
WSS/card but in-memory test files; `scripts/serve-ecard-example.sh` serves only
three public example assets on loopback from a disposable directory. Docs:
`docs/ecard-wss-workflows.md`. No server protocol, SDK route or production
configuration was changed; no WSM process restarted and no real card was used
in automated verification. Node tests include the actual browser SDK's wire
envelopes through a simulated socket, not a claim of live TLS/CNAS success.

Local verification of this example: 15 eCard example tests and 11 existing WSM
browser SDK tests passed; an HTTP/JSDOM smoke exercised the test page, both
flows, identity rejection and PIN dialog clearing. The broader SDK glob also
exposed an independent SIUI catalogue failure: `report/package` is present in
reader auxiliary routes but absent from the SIUI browser catalogue. That SIUI
implementation was not changed as part of the eCard example.

## Admin client operations and live traffic (2026-11-24)

Web CLI now has clients [list], kick/reconnect/message <connection-id>, and
messages list/subscriptions/subscribe/unsubscribe/clear. Client actions are
same-tenant admin-session + CSRF protected. Kick closes only the current socket;
reconnect uses reader/utility ws.reconnect, message uses debug.message. Queuing
is not execution confirmation; replies are visible by subscribing before sending.
Hub observers capture routed command/reply/event once plus presence, with stamped
sender identity; internal server commands/tickets/auth are excluded. SSE filters
are all/type/topic, tenant isolated, bounded to 8 streams per tenant, 32 filters,
32 queued entries, 64 KiB payload threshold, 100 UI entries. Slow streams fail
explicitly; no replay or disk persistence. Session checked per event and each
second; logout/reload invalidates feed. Outgoing message commands are omitted
from persistent command history. Details: docs/admin-console.md.
Local validation: module race tests, vet, admin CLI Node tests, and HTTP SSE test
for delivery/isolation/logout. No deployed process restarted or real client used.

## Automatic selected eCard subscription (2026-11-24)

Browser SDK `callAPI` now subscribes hardware events before the first eCard API
request for the selected station. `selectECard(client)` supports selection-only
interfaces; `clearECard()` deselects. One station per SDK instance, never all
stations from discovery. Renew every 20 minutes, recreate expired leases, restore
on browser hello and selected equipment presence using stable equipment identity.
No hardware operation replay. Errors propagate to callers/onError. Workflow uses
SDK lifecycle when available, retaining explicit subscriptions for older SDKs.
Tests cover concurrent initial calls, selection changes, reconnects, expired lease,
failed subscription and deselection during an in-flight subscription. Local tests
only; Windows hardware and deployed Pias GS remain unverified. Embedded SDK needs
WSM rebuild/deployment and browser reload. See docs/browser-sdk.md.


## Direct utility events and continuous authentication (2026-11-24)

Root cause reproduced: eCard uses role reader and sent connection-targeted events,
but server authorization allowed reader events only on own topics. The common
reader policy now permits route:event to one explicit connection, tenant-isolated;
existing own-topic restrictions and no arbitrary fanout remain. TLS socket tests
verify card inserted/removed delivery to browser and CLI observer, plus isolation.

New non-routed auth.refresh / auth_refreshed protocol, advertised in hello_ack:
fresh validated JWT must retain identity and scopes and extend expiry. Renew on
same connection, preserving subscriptions; old expiry still closes failed leases.
Browser SDK tokenProvider and readersv3 shared transport renew before expiry.
Auth payload never reaches traffic observers; reader traces omit tokens. Browser
SDK restores successful generic topic subscriptions after reconnect as well.

Companion checkout /Users/raduichim/www/git/wisemed now starts shared WSM eagerly,
auto-reconnects after 1 second, rebinds selected PIAS on equipment presence, and
retains per-session/tenant/user browser client_id when PHP issues renewed JWTs.
PIAS logs filter shared traffic to selected station and server errors. Deployment
requires updated WSM executable/embedded SDK, reader binaries, and WiseMED sources;
local checks do not establish installed Windows hardware success.

### 2026-11-24 — terminal disconnect diagnostics

Browser trace at 20:59 UTC shows successful eCard health, subscription and status
SDK events, then no_recipient, followed by a new reader connection 30 seconds
later; browser connection remains unchanged. The matching local WSM log records
reader reconnects without disconnect reasons. This confirms reader-session loss,
not its exact cause. Rate-policy exits previously lacked a log and presence.
The server now logs message_rate_exceeded with configured rate/burst, and sends
one disconnected presence from common registered-connection cleanup for all exit
paths. No traffic limits changed. TLS regression tests with -race verify rate
closure presence and removal from discovery. Running deployment must be rebuilt
and restarted to obtain the new diagnostics; not done by this change.

### 2026-11-24 — persistent sessions under traffic pressure

Supersedes the rate-close behavior above: at the user's request, the incoming
rate limiter now waits for a token (cancellable on session shutdown) instead of
closing the WebSocket. Full outbound queues still return delivery failure and
increment TotalDropped, but no longer close the recipient or destroy its
subscriptions. This does not guarantee delivery to a stalled consumer. Network,
authentication expiry/revocation and invalid protocol closures still apply.
Updated protocol docs and tests cover delayed ping delivery on the same socket,
queue overflow preserving the connection, and disconnect presence on invalid hello.
Source changes require WSM rebuild/restart; runtime config was not modified.

### 2026-11-24 — eCard verbosity and remote debug control

PIAS eCard uses its existing logging.verbose_level setting for WSM publication
and local GET events: below 5 only unscoped PCSC hardware, PIN-required and
operation-finished events are emitted; detailed reports remain stored. Level 5
restores diagnostic events and embedded completion reports. New admin-only
PUT /api/ecard/debug/verbosity persists and applies levels 1–5 in runtime without
module/socket restart. WiseMED changeDebugVerbosity(level) updates selected peer
first, then local console only on confirmation. Reader and WSM source changes
are not deployed automatically. Queue overflow retains the connection but still
reports delivery failure; persistence is not an unconditional delivery guarantee.

### 2026-12-02 — WSM JWT lifetime requested as one day

Browser issuer in WiseMED MP_wsm_WSMToken.php and readersv3 device_key issuer
now use 86400 seconds. WSM default maximum and source deployment templates match.
Existing runtime configs explicitly setting 900 must be updated before deploying
the new issuers; otherwise daily tokens are rejected. Live config was not edited.
Existing JWTs retain their original expiry; reconnect to obtain new tokens.
Authentication refresh remains enabled. Token-file/external token-endpoint issuers
remain responsible for their own expiry. Admin sessions and upstream API JWTs
are unchanged.

### 2026-12-03 — supervised enrollment and key states

Added POST /api/enrollment with dedicated HS256 JWT signed by tenant WiseMED API
key, aud=wsm-enrollment, sub=reader_id, iat/exp <=5m, exact-body SHA256 binding.
Unique signing tenant is inferred; duplicate equipment never rotates/reveals keys.
Durably generates pending keys with reader/equipment/client identity and requested
validated scopes. API keys shared across tenants are rejected as ambiguous.
Registry key_states persists active/pending/inactive overrides; pending is only
created by enrollment. Admin CLI key <equipment-or-key-id> activate/inactivate
is tenant/session/CSRF gated, and lists color key state separately from online.
Inactive revokes tenant connections/tickets; YAML disabled remains a hard override.
Shared reader UI/backend handles registration and OS time sync with admin command
fallback; neither operation is allowed over the remote API bridge. No production
config, credentials or running deployment were changed. See admin-console.md.

### 2026-12-04 — equipment log metadata and filtering

Daily admin logs and live polling support combined equipment_id, equipment_type,
name and ip query filters. Filtering precedes response serialization and preserves
tenant access and bounded byte cursors. Filtered UI searches start at the beginning
of the selected day; unfiltered views retain tail behavior. Changing filters cancels
stale requests. Connection diagnostics include equipment, reader/client identity,
label, peer IP, and optional equipment_type/equipment_name hello metadata. Shared
reader transport sends protocol and configured label/analyzer name; these descriptive
fields do not grant authorization. Older clients/files retain only existing fields.
IP remains the socket peer, not an untrusted forwarded header. No runtime configs,
installed binaries or services are updated by this source change.
Local verification: WSM full `go test -race ./...`, targeted reader
`go test -race ./modules/ws`, WSM `go vet ./...`, and 14 admin CLI Node tests
passed. Added regression coverage for combined filters, tenant isolation, paging
through nonmatching entries, live append, IPv6 equivalence and quoted metadata.
No deployed/hardware verification was performed.

### 2026-12-04 — application types and unique client identities

reader_id now denotes an application type. Hub registration enforces tenant-local
client_id and nonempty equipment_id uniqueness for every role. reader/readers
routes fan out to all matching instances; reader requires route:broadcast even
for privileged reader API/debug commands. Target equipment/connection for 1:1.
Admin add requires equipment + reader type, optional final client ID defaults to
reader type. Enrollment and admin creation reject duplicate client bindings,
including pending/inactive/static keys. Config/registry validation rejects explicit
duplicates; legacy empty bindings remain untouched. PATCH/edit supports client_id
without rotating secret. Existing duplicate explicit bindings need operator repair
before reload; no automatic renaming or credential migration.
Control tickets use unique server-generated non-secret client IDs and accept old
UI hello's control label. HTTP request mailboxes use unique IDs without occupying
an equipment identity; routed sender claims remain authenticated originals.
Shared reader WSM UI shows application type and distinct client identity, validates
client ID edits, and retains client_id=reader.id fallback across all applications.
Tests cover source deployment templates, JWTs, enrollment, duplicate sockets/keys,
type group routing and broadcast authorization. Source changes require rebuilding
and deploying server/readers; production runtime files were not changed.

Local verification: WSM full go test -race ./... and go vet ./... passed;
shared readers ws/config/runner/localhttp race tests and vet passed; all reader
apps compiled via go build ./apps/.... Integration passed with distinct reader
type/client ID, real TLS, control ticket and 30-second reconnect. Admin UI/SDK
and shared UI/remote/DOM tests passed (jsdom installed only in temporary test
prefix). Template identity tests cover all 32 WSM application templates.

### 2026-12-04 — canonical identity sources correction

Supersedes the separate editable WSM client setting above. Shared readers now
take reader_id from Identity reader.id and client_id from Identity
reader.analyzer_code (reader.id fallback only if empty). Legacy
modules.wisemed-ws.client_id is ignored in status, JWT, hello and enrollment;
WSS UI displays both values read-only. Old settings forms may only echo the
canonical client ID, not change it. Enrollment validates returned client ID.
Identity changes request full restart; analyzer code remains visible in utility
settings. Local SIUI config's inverted fields were explicitly corrected to
reader.id=siui-bridge, analyzer_code=siui-bridge-local, with a private backup.
Server key bindings must match these values; no remote key was edited.

Correction verified with shared ws/localhttp/config/runner race tests, all-app
compilation, UI/DOM tests and real TLS/reconnect integration using analyzer_code
with a deliberately conflicting obsolete WSM client setting. Rebuilt both local
SIUI executables (root siui-bridge and bin/SIUI_Bridge), preserving backups; no
running process was restarted. Local equipment ID is 23, requiring server binding
edit 23 siui-bridge siui-bridge-local if it still carries the old reader type.

Admin log viewer additionally highlights timestamps, IPs, identity fields,
descriptive metadata and connection/error states, with a visible color legend.
History and live pages share incremental DOM rendering using textContent/text
nodes only, preserving literal log contents and the display size cap.

### 2026-12-04 — visible release and incremental Docker builds

Admin HTML footer shows the running binary's buildVersion, passed from main to
Server before startup and HTML-escaped during no-store asset serving. Default
unversioned development builds show dev. Docker release builder now reserves
YYYYMMDD-HHMMSS-NNNNNN with a persistent, flock-protected .wsm-build-version in
the export directory, recovering the maximum from existing archives and avoiding
clock rollback. Failed builds consume their reservation. Root make-wsm-docker.sh
continues delegating to this builder; its preexisting unreachable post-exec Git
commands were not enabled. Updater accepts both old timestamps and numbered
releases. No Docker build, publishing or production restart was performed.
Local checks passed: server race tests and main compilation, footer escaping,
two offline builder tests (wrapper/export consistency and concurrent archive
recovery), six offline updater tests including numbered releases, shell syntax
and git diff whitespace checks.

### 2026-12-07 — display names and exact discovery filters

Hello/ConnectionInfo now expose display_name, bounded to 256 bytes and normalized
as explicit name → client_id → reader_id. HTTP /api/connections and WSS
list_connections intersect client_type/client_id/reader_id inside tenant snapshots.
SDK listClients(filters) and PHP listClients(type, options, filters) preserve
legacy APIs, normalize returned names and filter locally for older servers.
Admin clients/devices and reader peer lists display names; offline keys fall back
to client/type (names are not persisted into key registry). Existing tenant-local
client uniqueness in live connections, static/managed keys, enrollment and edits
remains enforced, including pending/inactive keys. Deletion frees the binding.
WiseMED PHP get_siui_bridges now accepts identity filters; eCard picker shows
names without changing equipment-based selection. Source changes only; no live
services, configuration, tokens or installed binaries changed.

Validation: full WSM go test -race ./... passed; after admin display changes,
server/config race tests passed again. PHP wrapper HTTPS integration verifies
combined identity filters. All 37 targeted SDK/admin Node tests passed. The wider
SIUI SDK suite has an existing catalog parity failure for report/package (those
catalog/route/test files are unchanged). No live WSM/CNAS/hardware test performed.

## 2026-12-10 — SIUI profiles on one equipment

SIUI Bridge now owns certificate-scoped WSS clients in readersv3/modules/ws/certificates.go.
The server allows distinct client IDs/keys sharing an equipment only when both
reader bindings are exactly `siui-bridge`; all other equipment uniqueness rules remain.
Enrollment/admin creation and registry reload implement the same exception. A singular
`equipment` route refuses multiple device recipients; explicit connection routes remain
available. Remote control tickets optionally receive `connection_id` and bind commands
to that certificate's client ID. Device online status is per client. Ambiguous key reveal,
edit/delete/rights selectors require exact key/client IDs, rather than choosing a row.
Stamp editing preserves the existing secret; operator must keep bridge and server key
client IDs aligned. Requires deploying both rebuilt applications. Local automated tests
are distinct from production deployment and real USB/CNAS verification.

### Follow-up: duplicate SIUI stamps across equipment

Only `siui-bridge` may reuse a client_id/stamp across distinct nonempty equipment IDs,
within the same tenant. Registry validation, admin provisioning, enrollment and hub
admission enforce the same rule. A duplicate equipment/stamp pair is still rejected;
reader, ecard, history and all other application identities remain exclusive.
SDK selection by a SIUI stamp chooses the first discovered matching connection,
never broadcasts. Generic non-SIUI ambiguity still fails. SIUI job polling/downloads
retain the originating equipment/stamp even when discovery order changes or the token
moves. Existing PHP get_siui_bridge already chooses the first filtered result.
Local race-enabled Go suites and 48 SDK tests cover this behavior; production deployment
is separate from these source/build changes.

## eCard test mode (2026-12-16)

The SDK exposes `wsm.simulateCardInsert(cnp, cid, cardNumber)` after
`selectECard(station)`, and ECardWorkflows.Workflow exposes the same method.
The authenticated POST `/api/ecard/simulate-card-insert` is permitted only while
the reader's persisted `test_mode` is enabled by a local WiseMED superadmin
(user_type -1; remote api:admin is insufficient). Test signing returns
`test-<lowercase MD5 of exact UTF-8 text>` without hardware or PIN, for any
requested identity. Insertion emits source=test/card_inserted with pin_entered
and provides A1/B4/C1 on read; physical monitoring is suppressed in test mode.
This describes source changes and local tests, not a deployed WSM service.
