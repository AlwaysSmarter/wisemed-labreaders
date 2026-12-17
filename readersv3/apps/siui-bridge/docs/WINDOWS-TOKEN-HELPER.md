# Windows token worker

Windows certificate enumeration, SIUI client-certificate HTTP requests and CMS
invoice signing run in a short-lived hidden child process. The application
launches the same installed executable with an internal mode; there is no second
installer, service, scheduled task, tray icon or window to manage.

For `CurrentUser`, a LocalSystem service starts the child with the token of the
single active Windows user session. No active user or multiple active users is an
explicit error; the application does not guess another account. `LocalMachine`
retains the service account's machine-store permissions. Console execution uses
the caller's account.

The parent and child exchange one request through an ephemeral loopback socket,
authenticated with a random per-process secret. PINs, CNAS credentials and document
contents are never placed in process arguments, environment variables, temporary
files or worker logs. The child receives only the selected profile, not the PIN
vault or unrelated profiles. Its private key stays in the Windows provider/token.

The worker has no interactive PIN fallback. Provide the PIN through the existing
bridge UI, temporarily or in the encrypted vault. The service owns the PIN lease
and rejection counter; the worker reports signature success/rejection. There is
no automatic replay of a failed token operation or HTTP request. A lost worker
response can leave the outcome of an already-sent CNAS request uncertain.

Enumeration has a 10-second limit; operations use their caller's deadline capped
at 120 seconds. Cancellation kills and reaps the worker. A worker also exits when
its parent connection disappears and has a hard watchdog. A stalled Windows
session lookup is bounded and cannot accumulate additional lookup threads.

## Windows acceptance checks

The Windows-only tests cover IPC without hardware, parent disconnection, missing
PIN and cancellation. Run them on Windows with `go test ./modules/siui`.

Before deploying broadly, test the actual provider with LocalSystem:

1. Log in to Windows as the certificate owner, then start the SIUI service.
2. Log in to the web UI as administrator and refresh certificates. Compare the
   list with console execution under the same Windows account.
3. Run a read-only SIUI authentication/check using a configured test profile.
4. Exercise CMS signing with test data and verify the resulting signature.
5. Unplug the token during a test operation; confirm the request fails within
   its limit, that no helper remains, and that service Stop/Start works.
6. Repeat with no logged-in user and with multiple active sessions; confirm an
   explicit error rather than use of a different user's certificate.

Cross-compilation does not validate provider/driver behavior. Do not retry a
production invoice solely because the worker timed out.
