# Security & Reliability

This page lists the safeguards that are in the mongoscoop code today. It
describes the code. It is not a certificate, and it is not a formal audit.

## Reporting a vulnerability

Report vulnerabilities privately through GitHub private vulnerability reporting:
https://github.com/Roaphy/mongoscoop/security/advisories/new

Do not disclose a vulnerability in a public issue. The maintainer aims to answer
within 7 days and to agree on a disclosure date within 30 days.

## Design stance

mongoscoop is a read-only query and export tool. It keeps the surface small:

- it is one Go binary that uses the standard library only, with no Node,
  Python or database driver;
- it serves one page and one JSON API from the same process;
- it runs `mongosh` with a read-only guard and a time limit.

The design follows secure coding and reliability practices aligned with the
OWASP ASVS secure coding guidance and ISO/IEC 25010 quality principles. The
test layout follows ideas from ISO/IEC/IEEE 29119-4. This is a design
alignment only. mongoscoop has no certification, no formal audit approval and
no legal compliance claim for these standards.

## Read-only data path

- **Read-only guard on every script.** Before a script runs, the runner adds a
  guard to the `mongosh` script. The guard wraps `db`, the collections it
  returns, the `Mongo` object and `db.runCommand`. Write calls throw an error
  before they reach MongoDB: insert, update, delete, replace, bulk write, index
  changes, collection and database drops, user and role changes, transactions,
  `mapReduce` and admin write commands. It also scans aggregation pipelines
  and commands for `$out` and `$merge`. It blocks `connect`, `new Mongo(...)`
  and `require("child_process")`, so a script cannot open another connection or
  start a shell.
- **Read-only is forced.** The config sets `ReadOnly = true` on every load and
  every save. The runner sets it again before it writes a script. A caller
  cannot turn it off.
- **A second wall: a read-only MongoDB login.** The guard stops writes that go
  through mongoscoop. It does not stop a MongoDB user who has write rights from
  using another tool. The README gives a read-only user recipe (`read` and
  `clusterMonitor`, never `readWrite`, `dbAdmin` or `root`).
- **Running queries are not writable.** `mongoscoop run` and the web run path
  use the same guarded runner.

## Passwords and secrets

- **Login passwords are hashed.** The hash is PBKDF2-HMAC-SHA256 with 210,000
  iterations, a random 16-byte salt and a 32-byte key, stored as
  `pbkdf2-sha256$<iterations>$<salt>$<key>`. The check uses a constant-time
  compare. A malformed hash never matches.
- **Password rule.** A password needs 12 to 1,024 characters, with at least
  one letter and one digit or symbol. The same rule applies to the first
  administrator password, an administrator reset and a user's own change.
- **Unknown names cost the same time.** A sign-in for a name that does not
  exist runs a dummy PBKDF2 check, so the answer time does not show which
  account names exist.
- **Data source passwords and connection strings are sealed on disk.** Each
  value is encrypted with AES-256-GCM and a fresh nonce, and written as `v1:`
  plus base64 in `config.json`. The key is 32 random bytes in `secret.key`
  beside the config. A different key does not open the values. A password from
  an older release without the `v1:` marker stays as it is until it is saved
  again.
- **Credentials stay out of the process list and the log.** The runner writes
  the connection string into a private script file (mode 0600) in a temporary
  folder that is removed after the run. `mongosh` starts with
  `--nodb --quiet --file <path>`, so the URI is not in its arguments. Error
  lines that echo the URI pass through a redaction step.
- **Shape hides secret-looking values.** Fields whose name matches `pass`,
  `secret`, `token`, `apikey` or `api_key` keep no example value.
- **Private file modes on Linux and Unix.** `config.json`, `secret.key`,
  backups, run files, `runs.json` and `audit.json` are written as 0600. Their
  folders are 0700.

## Sign-in and sessions

- **Session cookie.** The cookie is named `mongoscoop_session`. It is HttpOnly
  and `SameSite=Strict`. It is `Secure` when the request came over TLS, or
  through a proxy on this machine that ended TLS. The token is 32 random bytes
  in hex.
- **One session per account.** A new sign-in ends the older sessions of the
  same account. Sessions live in memory, so a service restart signs everyone
  out.
- **Idle sign-out.** The idle limit is a setting (default 5 minutes). A request
  restarts the clock. A query in progress holds the idle clock open until the
  answer returns. The session watch stream does not count as use.
- **Disabled and deleted accounts stop at once.** The guard checks the account
  on every request. A restore of a backup ends all sessions.
- **Failed sign-in limits.** The settings give a limit (default 10 failed
  tries) and a window (default 15 minutes) per address and per account. When
  the limit is reached, that address and that account wait. The lock opens by
  itself as the old tries leave the window. An administrator can use **Unlock
  now** on the account, which also clears the tries for that account on the
  computers that tried it.
- **Short, useful lock messages.** A lock message names the wait. It does not
  name the exact second the lock opens.
- **Huge login fields are a client error.** A username over 64 characters or a
  password over 1,024 characters gets a 400 answer before any try is counted.
- **First sign-in.** A fresh install starts with `admin` / `admin` and must set
  a new password before the other API calls work. A `--token` or
  `MONGOSCOOP_TOKEN` login compares the token in constant time.

## Request checks

- **JSON only.** Every API call that reads a JSON body needs
  `Content-Type: application/json`. Any other type gets 415. The body is capped
  at 8 MiB. An empty body and the JSON value `null` get 400. One request must
  hold one JSON value. A parse error answers `bad request`; the detail goes only
  to the server log.
- **Same-origin POST.** A sign-in or signed-in POST is refused with 403 when
  `Sec-Fetch-Site` says `cross-site` or `same-site`, or when the `Origin` host
  does not match the request host, or when the `Origin` is `null`.
- **Method checks.** Handlers that take only GET answer other methods with 405.
  The session watch stream also refuses methods other than GET.
- **Server-side validation.** Host and port values are checked before use: no
  spaces, control characters or URL separators. A role must be `admin`, `user`
  or empty. Group names are checked on accounts and connections. An unknown
  connection, script or run id gets 404. Run labels and script names are
  limited to 120 characters. The help email is checked. A backup restore name
  must match the exact backup file name, so it cannot carry a path.

## Browser rules

- **Headers on every answer,** the sign-in page included: a Content Security
  Policy with `default-src 'self'`, `script-src 'self'`, `style-src 'self'`,
  `img-src 'self' data:`, `connect-src 'self'`, `object-src 'none'`,
  `base-uri 'none'`, `form-action 'self'` and `frame-ancestors 'none'`;
  `X-Frame-Options: DENY`; `X-Content-Type-Options: nosniff`;
  `Referrer-Policy: no-referrer`; a Permissions Policy that turns off camera,
  microphone, geolocation, payment and USB; and same-origin COOP and CORP.
- **No inline script or style.** The pages load only files from this server.
  The policy does not allow `unsafe-inline` for style or script.
- **Panel files stay behind sign-in.** `/assets`, `/assets/` and
  `/assets/index.html` answer 404. `/assets/app.js` answers 404 without a live
  session. The sign-in page loads only the stylesheet, the logo and its own
  script.

## Safe exports and result files

- **CSV formula protection.** A cell that starts with `=`, `@`, a tab or a
  return, or with `+` or `-` and is not a plain number, gets a leading
  apostrophe. Excel shows it as text and runs nothing. A number such as `-5`
  stays a number.
- **Excel cells are never formulas.** Every text cell in the `.xlsx` file is
  an inline string. A value that looks like a formula stays text. A code like
  `007` and a whole number over 15 digits are stored as text; plain numbers
  stay numbers.
- **One query at a time.** A second `/api/run` gets 409 while a query runs.
- **Limits.** A run stops at the time limit (default 300 seconds) and refuses a
  result over the row limit (default 1,000,000 rows). History keeps the newest
  runs (default 25) for the set days (default 30). The page preview shows the
  first 200 rows by default. These are settings.
- **Runs finish on the server.** Closing the page or an idle sign-out does not
  stop a query that already runs. It finishes, the file is saved, and the run
  is in History at the next sign-in. The time limit stops it.
- **Who sees a run.** A run is private to its owner at first. Sharing with a
  group or with everyone is a separate choice. An administrator sees every
  run. A run file is served only to an account that may see that run.

## Activity log

- **What it records.** `audit.json` keeps newest-first entries with the time,
  the account, the action and one line of detail. Actions include signed in,
  sign-in failed, sign-in refused, password changed, account unlocked, account
  deleted, data source saved, data source deleted, settings saved, backup made,
  backup restored and activity log cleared. It never holds a password.
- **Size and retention.** The log keeps at most 1,000 entries. Entries older
  than the retention days (default 30) are dropped when the log is read. An
  administrator can export it as CSV or clear it; clearing is itself recorded.
- **Honest limit.** The log is a local file with mode 0600. It is not signed,
  not hash-chained and not sent to another system. Anyone who can write files
  as the service account can change it.

## Config durability, backup and restore

- **Atomic config save.** `Save` writes the sealed config into a new unique
  temporary file in the same folder (mode 0600), closes it, then renames it
  over `config.json`. It keeps the owner of the config. On an error it removes
  the temporary file. A crash cannot leave a half-written config behind, and
  two saves at the same time (page and `mongoscoop passwd`) cannot write over
  each other's bytes.
- **Backup (administrators only).** **Backup** copies `config.json` to
  `backups/config-YYYYMMDD-HHMMSS.json` with mode 0600. It also copies
  `secret.key` beside the backup, so a backup folder opens its own passwords on
  another server. It writes the key first, so a failure leaves no half backup.
  The action goes into the activity log.
- **Restore (administrators only).** **Restore** checks the name against the
  exact backup name, reads the file and requires a JSON object that loads as a
  config with at least one administrator. It saves the current config first as
  a fresh backup, so a restore can be undone by another restore. It then swaps
  the config under the server lock and writes it with the same atomic save. If
  the write fails, the server keeps the previous config in memory and on disk.
  A restore ends all sessions, because the account list may have changed. The
  action goes into the activity log.
- **Restore is not a dry run.** It checks the backup before it changes
  anything, then it applies the backup. There is no separate test mode.
- **The backups folder holds the key.** Treat the backups folder as a secret,
  the same as `secret.key` itself.

## Automated checks

- **Every push and pull request** (`tests.yml`):
  - on `ubuntu-latest` and `windows-latest`: `go vet ./...`, `go test ./...`,
    the named security test list on Linux, and `go build ./...`;
  - on Linux against a real MongoDB 7 service and the real `mongosh`: the live
    tests, a demo export through the CLI, and the read-only guard test where
    the MongoDB login is allowed to write. The CI job checks the SHA-256 of
    the `mongosh` download when MongoDB's index gives one.
- **Security test list.** `test/security.sh` lists 38 security tests by name.
  It fails if any of them is deleted or renamed.
- **Local check.** `test/check.sh` runs gofmt, the version check between spec
  and code, `go vet ./...`, `go test ./...`, the security test list and a
  syntax check of `app.js`.
- **What the tests cover.** Unit tests (PBKDF2 known vectors, sealing and key
  mismatch, credential redaction, CSV and XLSX escaping, host validation) and
  handler tests (security headers, cross-site refusal, JSON content type,
  sign-in limits, lock window and unlock, one session per account, read-only
  guard, backup and restore, sealed passwords). `TestConcurrentSaveLeavesNoTempFiles`
  checks concurrent config saves. `TestEndToEndHTTPFlow` builds the real
  binary, starts it on loopback and drives the HTTP flow: sign-in page,
  sign-in, state, a refused query and sign-out.

## Deployment and compliance

- **TLS is yours.** The page has no TLS of its own. Keep it on loopback, or put
  it behind a reverse proxy that ends TLS. The sign-in cookie turns `Secure`
  only over TLS or through a proxy on this machine.
- **Network and host.** Set `bind`, use a firewall, run the service as its own
  account, and keep the host patched. The service unit uses
  `NoNewPrivileges`, `PrivateTmp` and `ProtectSystem=strict`.
- **Protect the data folder.** `secret.key`, `config.json`, `backups/`,
  `runs/` and `audit.json` hold secrets or exported data. Limit who can read
  them.
- **Use a read-only MongoDB login.** It is the stronger wall behind the guard.
- **Tune the settings.** Idle minutes, failed-try limit and window, query
  timeout, row limit, history limit, history days and activity log days are
  administrator settings. Choose them for your risk.
- **Compliance depends on you.** mongoscoop provides these controls. Whether
  your use meets a standard, regulation or internal policy depends on your
  infrastructure, deployment configuration and governance. Review your own
  setup and keep your own records.
