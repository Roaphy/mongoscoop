# Security Policy

This page lists the security safeguards and repository controls for mongoscoop. It describes the code and settings in this repository today. It is not a certificate, and it is not a formal audit.

## Reporting a vulnerability

Report vulnerabilities privately through GitHub private vulnerability reporting:
https://github.com/Roaphy/mongoscoop/security/advisories/new

Do not disclose a vulnerability in a public issue. The maintainer aims to answer within 7 days and to agree on a disclosure date within 30 days.

## Design stance

mongoscoop is a read-only query and export tool. It keeps the surface small:

- it is one Go binary that uses the standard library only, with no Node, Python or database driver;
- it serves one page and one JSON API from the same process;
- it runs `mongosh` with a read-only guard and a time limit.

The design follows secure coding and reliability practices aligned with OWASP ASVS guidance and ISO/IEC 25010 quality principles. The test layout follows ideas from ISO/IEC/IEEE 29119-4. This is a design alignment only. mongoscoop has no certification, no formal audit approval and no legal compliance claim for these standards.

## Read-only data path

- **Read-only guard on every script.** Before a script runs, the runner adds a guard to the `mongosh` script. The guard wraps `db`, the collections it returns, the `Mongo` object and `db.runCommand`. Write calls throw an error before they reach MongoDB: insert, update, delete, replace, bulk write, index changes, collection and database drops, user and role changes, transactions, `mapReduce` and admin write commands. It also scans aggregation pipelines and commands for `$out` and `$merge`. It blocks `connect`, `new Mongo(...)` and `require("child_process")`, so a script cannot open another connection or start a shell.
- **Read-only is forced.** The config sets `ReadOnly = true` on every load and every save. The runner sets it again before it writes a script. A caller cannot turn it off.
- **A second wall: a read-only MongoDB login.** The guard stops writes that go through mongoscoop. It does not stop a MongoDB user who has write rights from using another tool. The README gives a read-only user recipe (`read` and `clusterMonitor`, never `readWrite`, `dbAdmin` or `root`).
- **The web and CLI paths share the guard.** `mongoscoop run` and the web run path use the same guarded runner.

## Passwords and secrets

- **Login passwords are hashed.** The hash is PBKDF2-HMAC-SHA256 with 210,000 iterations, a random 16-byte salt and a 32-byte key, stored as `pbkdf2-sha256$<iterations>$<salt>$<key>`. The check uses a constant-time compare. A malformed hash never matches.
- **Password rule.** A password needs 12 to 1,024 characters, with at least one letter and one digit or symbol. The same rule applies to the first administrator password, an administrator reset and a user's own change.
- **Unknown names cost the same time.** A sign-in for a name that does not exist runs a dummy PBKDF2 check, so the answer time does not show which account names exist.
- **Data source passwords and connection strings are sealed on disk.** Each value is encrypted with AES-256-GCM and a fresh nonce, and written as `v1:` plus base64 in `config.json`. The key is 32 random bytes in `secret.key` beside the config. A different key does not open the values. A password from an older release without the `v1:` marker stays as it is until it is saved again.
- **Credentials stay out of the process list and the log.** The runner writes the connection string into a private script file (mode 0600) in a temporary folder that is removed after the run. `mongosh` starts with `--nodb --quiet --file <path>`, so the URI is not in its arguments. Error lines that echo the URI pass through a redaction step.
- **Shape hides secret-looking values.** Fields whose name matches `pass`, `secret`, `token`, `apikey` or `api_key` keep no example value.
- **Private file modes on Linux and Unix.** `config.json`, `secret.key`, backups, run files, `runs.json` and `audit.json` are written as 0600. Their folders are 0700.

## Sign-in and sessions

- **Session cookie.** The cookie is named `mongoscoop_session`. It is HttpOnly and `SameSite=Strict`. It is `Secure` when the request came over TLS, or through a proxy on this machine that ended TLS. The token is 32 random bytes in hex.
- **One session per account.** A new sign-in ends the older sessions of the same account. Sessions live in memory, so a service restart signs everyone out.
- **Idle sign-out.** The idle limit is a setting (default 5 minutes). A request restarts the clock. A query in progress holds the idle clock open until the answer returns. The session watch stream does not count as use.
- **Disabled and deleted accounts stop at once.** The guard checks the account on every request. A restore of a backup ends all sessions.
- **Failed sign-in limits.** The settings give a limit (default 10 failed tries) and a window (default 15 minutes) per address and per account. When the limit is reached, that address and that account wait. The lock opens by itself as the old tries leave the window. An administrator can use **Unlock now** on the account, which also clears the tries for that account on the computers that tried it.
- **Short, useful lock messages.** A lock message names the wait. It does not name the exact second the lock opens.
- **Huge login fields are a client error.** A username over 64 characters or a password over 1,024 characters gets a 400 answer before any try is counted.
- **First sign-in.** A fresh install starts with `admin` / `admin` and must set a new password before the other API calls work. A `--token` or `MONGOSCOOP_TOKEN` login compares the token in constant time. The token is visible in the process list, so use it only for a short local session.

## Request checks

- **JSON only.** Every API call that reads a JSON body needs `Content-Type: application/json`. Any other type gets 415. The body is capped at 8 MiB. An empty body and the JSON value `null` get 400. One request must hold one JSON value. A parse error answers `bad request`; the detail goes only to the server log.
- **Same-origin POST.** A sign-in or signed-in POST is refused with 403 when `Sec-Fetch-Site` says `cross-site` or `same-site`, or when the `Origin` host does not match the request host, or when the `Origin` is `null`.
- **Method checks.** Handlers that take only GET answer other methods with 405. The session watch stream also refuses methods other than GET.
- **Server-side validation.** Host and port values are checked before use: no spaces, control characters or URL separators. A data source save refuses a bad host or port, and an edit with an empty database or login keeps the saved values. A role must be `admin`, `user` or empty. Group names are checked on accounts and connections, and a group save with an unknown account gets 400. An unknown connection, script or run id gets 404. Run labels and script names are limited to 120 characters. The help email must be one address with an `@` and no spaces. Settings lengths count characters. A backup restore name must match the exact backup file name, so it cannot carry a path.

## Browser rules

- **Headers on every answer,** the sign-in page included: a Content Security Policy with `default-src 'self'`, `script-src 'self'`, `style-src 'self'`, `img-src 'self' data:`, `connect-src 'self'`, `object-src 'none'`, `base-uri 'none'`, `form-action 'self'` and `frame-ancestors 'none'`; `X-Frame-Options: DENY`; `X-Content-Type-Options: nosniff`; `Referrer-Policy: no-referrer`; a Permissions Policy that turns off camera, microphone, geolocation, payment and USB; and same-origin COOP and CORP.
- **No inline script or style.** The pages load only files from this server. The policy does not allow `unsafe-inline` for style or script.
- **Panel files stay behind sign-in.** `/assets`, `/assets/` and `/assets/index.html` answer 404. `/assets/app.js` answers 404 without a live session. The sign-in page loads only the stylesheet, the logo and its own script.

## Operations endpoints and metrics

- **A separate loopback listener.** `/healthz`, `/readyz` and `/metrics` are served only by a second HTTP listener, loopback by default on `127.0.0.1:9090`. It is configured with `ops_addr` in `config.json`, `--ops-addr` or `MONGOSCOOP_OPS_ADDR`. Startup refuses any host that is not a numeric loopback address or `localhost`, so these routes cannot be bound to a public interface by mistake.
- **Not on the UI port.** The public UI handler (`Server.Handler`) does not mount `/healthz`, `/readyz` or `/metrics`; all three answer 404 there, signed in or not. The operations listener is a different port and is never a public route.
- **Liveness without secrets.** `GET /healthz` answers 200 `ok` without a sign-in. It exposes no configuration, version, data or credentials and is intended only for a loopback or pod-local probe.
- **Readiness is a write check.** `GET /readyz` answers 200 `ready` when the server is initialized and its data folder exists and accepts a temporary file. It answers 503 with a short `not ready: ...` reason when that check fails; it does not include a filesystem path or secret. The probe removes its temporary file.
- **Bearer token on metrics.** `GET /metrics` returns Prometheus text format only when `Authorization: Bearer <token>` matches the configured token in constant time. The token is set with `MONGOSCOOP_METRICS_TOKEN` (preferred) or `--metrics-token`; the flag is visible in the process list, so use it only for a local test. An empty configured token locks `/metrics`: every request gets 401 with `WWW-Authenticate: Bearer`. The browser session cookie is never accepted as metrics authentication, and a refusal contains no metric data.
- **Metric data is operational, not customer data.** The five metrics are counters and a histogram with no labels: `app_export_runs_total`, `app_export_duration_seconds`, `app_export_rows_total`, `app_retry_attempts_total` and `app_active_jobs`. They contain no account, connection, script, run label or row value. `app_retry_attempts_total` stays 0 until the retry path (#36) records attempts.
- **Keep the surface private.** The UI and `/metrics` must not be public routes. Put the UI behind an administrator proxy that ends TLS and checks administrator identity, or keep it on a private network. Scrape `/metrics` from loopback, a pod-local sidecar or an authenticated administrator proxy, and in Kubernetes use a NetworkPolicy that allows only the monitoring system to reach the operations port. The listener's loopback default and non-loopback refusal are a second wall, not a replacement for that network policy.

## Safe exports and result files

- **CSV formula protection.** A cell that starts with `=`, `@`, a tab or a return, or with `+` or `-` and is not a plain number, gets a leading apostrophe. Excel shows it as text and runs nothing. A number such as `-5` stays a number.
- **Excel cells are never formulas.** Every text cell in the `.xlsx` file is an inline string. A value that looks like a formula stays text. A code like `007` and a whole number over 15 digits are stored as text; plain numbers stay numbers.
- **One query at a time.** A second `/api/run` gets 409 while a query runs.
- **Limits.** A run stops at the time limit (default 300 seconds) and refuses a result over the row limit (default 1,000,000 rows). History keeps the newest runs (default 25) for the set days (default 30). The page preview shows the first 200 rows by default. These are settings.
- **Runs finish on the server.** Closing the page or an idle sign-out does not stop a query that already runs. It finishes, the file is saved, and the run is in History at the next sign-in. The time limit stops it.
- **Who sees a run.** A run is private to its owner at first. Sharing with a group or with everyone is a separate choice. An administrator sees every run. A run file is served only to an account that may see that run.

## Activity log

- **What it records.** `audit.json` keeps newest-first entries with the time, the account, the action and one line of detail. Actions include signed in, sign-in failed, sign-in refused, password changed, account unlocked, account deleted, data source saved, data source deleted, settings saved, backup made, backup restored and activity log cleared. It never holds a password.
- **Size and retention.** The log keeps at most 1,000 entries. Entries older than the retention days (default 30) are dropped when the log is read. An administrator can export it as CSV or clear it; clearing is itself recorded.
- **Honest limit.** The log is a local file with mode 0600. It is not signed, not hash-chained and not sent to another system. Anyone who can write files as the service account can change it.

## Config durability, backup and restore

- **Atomic config save.** `Save` writes the sealed config into a new unique temporary file in the same folder (mode 0600), closes it, then renames it over `config.json`. It keeps the owner of the config. On an error it removes the temporary file. A crash cannot leave a half-written config behind, and two saves at the same time (page and `mongoscoop passwd`) cannot write over each other's bytes.
- **Backup (administrators only).** **Backup** copies `config.json` to `backups/config-YYYYMMDD-HHMMSS.json` with mode 0600. It also copies `secret.key` beside the backup, so a backup folder opens its own passwords on another server. It writes the key first, so a failure leaves no half backup. The action goes into the activity log.
- **Restore (administrators only).** **Restore** checks the name against the exact backup name, reads the file and requires a JSON object that loads as a config with at least one administrator. It saves the current config first as a fresh backup, so a restore can be undone by another restore. It then swaps the config under the server lock and writes it with the same atomic save. If the write fails, the server keeps the previous config in memory and on disk. A restore ends all sessions, because the account list may have changed. The action goes into the activity log.
- **Restore is not a dry run.** It checks the backup before it changes anything, then it applies the backup. There is no separate test mode.
- **The backups folder holds the key.** Treat the backups folder as a secret, the same as `secret.key` itself.

## Automated checks

Every workflow uses GitHub-hosted runners. Every action in the workflows is pinned to a full commit SHA. Top-level workflow permissions are read-only, and each job gets only the extra permissions it needs.

- **Tests (`tests.yml`).** Runs on push, pull request and manual dispatch with Go 1.27.5.
  - `go on ubuntu-latest` and `go on windows-latest` run `go vet ./...`, `go test ./...` and `go build ./...`. On Linux they also run `test/security.sh`.
  - `govulncheck` scans the Go code and modules for known vulnerabilities and puts its report in the job summary.
  - `live query against a real MongoDB` uses a MongoDB 7 service and the real `mongosh`. It runs the live tests, seeds demo data and exports a CSV through the CLI. It checks the SHA-256 of the `mongosh` download when MongoDB's index gives one. It also runs the read-only guard test with a MongoDB login that can write.
  - **Security test list.** `test/security.sh` lists 41 security tests by name. It fails if one of them is deleted or renamed.
- **Local check.** `test/check.sh` runs gofmt, the version check between the spec and the code, `go vet ./...`, `go test ./...`, the security test list and a syntax check of `app.js`.
- **Packages (`packages.yml`).** Runs on push, pull request and manual dispatch. It builds the static Linux `amd64` binary, RPMs in Rocky Linux 8 and Rocky Linux 9 containers, and a deb in an Ubuntu 22.04 container. The RPM and deb jobs install the package, start it, sign in and check the first-password flow. The deb job also checks reinstall, remove and purge. On a `v*` tag, the release job writes the release notes and attaches the binary and packages to the GitHub release.
- **Release attestations.** The release job makes a signed SLSA build provenance attestation for the binary and each package with `actions/attest`. It has `contents: write`, `id-token: write` and `attestations: write`; no other job has these three permissions. Verify a release file with:

  ```bash
  gh attestation verify <file> --repo Roaphy/mongoscoop
  ```

  The attestation records where and how the file was built. It does not prove that the file is free of bugs.
- **CodeQL (`codeql.yml`).** Runs on push and pull request to `main`, weekly and manual dispatch. It analyzes Go (autobuild) and JavaScript/TypeScript (no build), and uploads results to GitHub code scanning. This explicit workflow replaces CodeQL default setup.
- **OSV-Scanner (`osv-scanner.yml`).** Runs on push and pull request to `main` and weekly. It scans `go.mod` and `go.sum` with the OSV database and uploads SARIF results to code scanning. On a pull request, it fails only when the pull request adds a new finding.
- **OpenSSF Scorecard (`scorecard.yml`).** Runs on push to `main`, on branch protection changes and weekly. It publishes the result and uploads SARIF results to code scanning.
- **GitHub code quality.** Code quality checks run for Go and JavaScript/TypeScript on push and pull request.
- **What the tests cover.** Unit tests (PBKDF2 known vectors, sealing and key mismatch, credential redaction, CSV and XLSX escaping, host validation) and handler tests (security headers, cross-site refusal, JSON content type, sign-in limits, lock window and unlock, one session per account, read-only guard, backup and restore, sealed passwords). `TestConcurrentSaveLeavesNoTempFiles` checks concurrent config saves. `TestOpsHealthAndReadiness`, `TestMetricsRequireBearerToken`, `TestMetricsTrackRunsAndJobs` and `TestOpsRoutesAreNotOnUIHandler` cover the operations listener, readiness, bearer-token refusal, the five metrics and the absence of the operations routes from the UI port. `TestEndToEndHTTPFlow` builds the real binary, starts it on loopback and drives the HTTP flow: sign-in page, sign-in, state, ops listener probes, a refused query and sign-out. `FuzzCSVSafe` is a fuzz test for the CSV cell guard.

## Repository and dependency controls

- **Dependabot.** Alerts and security updates are on. Version updates run weekly for Go modules (`gomod`) and GitHub Actions (`.github/dependabot.yml`).
- **Secret scanning and push protection** are on for the repository.
- **Private vulnerability reporting** is on. Use the link in [Reporting a vulnerability](#reporting-a-vulnerability).
- **Code scanning** uses CodeQL and OSV-Scanner. CodeQL default setup is off because `codeql.yml` replaces it.
- **Branch protection.** The active ruleset `Protect main` targets the default branch. It blocks branch deletion and force pushes, and it requires changes to go through a pull request. It requires linear history and has no bypass actors, so the rules apply to administrators. It requires these review rules on every pull request:
  - at least two approvals from reviewers with write access, other than the pull request author, including at least one from a code owner listed in `.github/CODEOWNERS`;
  - approval of the most recent reviewable push;
  - dismissal of stale approvals when a new commit is pushed;
  - every review conversation resolved.
  It also requires the branch to be up to date with `main` and these eight status checks on a commit before a change can land on `main`:
  - `go on ubuntu-latest`
  - `go on windows-latest`
  - `govulncheck`
  - `live query against a real MongoDB`
  - `build the static binary`
  - `rpm on el8`
  - `rpm on el9`
  - `deb on ubuntu-22.04`
- **Reviewer setup.** Only `Habeeb556` has write access today, and `.github/CODEOWNERS` lists only `@Habeeb556`. A pull request opened by that account cannot get approval from the author. To keep the OpenSSF Scorecard `Branch-Protection` score at 10/10, add two other GitHub accounts with write access and list at least one of them in `.github/CODEOWNERS`. Both accounts must approve each pull request, with at least one approval from a code owner. With only one other reviewer, lower the required approval count to 1; the Scorecard score drops to 8/10 and the code scanning alert reopens. With no other reviewer, self-merge requires disabling the review rules, and the alert also reopens.

### Adding a second reviewer and a code owner

Use these steps to move from the one-maintainer setup to the two-reviewer setup that keeps the ruleset and the OpenSSF Scorecard `Branch-Protection` score at 10/10. These are repository settings; they are not a code change except step 3.

1. **Give two other accounts write access.** In GitHub, open the repository **Settings** → **Collaborators and teams** → **Add people** (or add them to an organization team with write access) and give each account the **Write** role. Record their exact GitHub usernames. The repository owner and anyone with write access can review, but only reviewers other than the pull request author count.
2. **Check the ruleset.** Open **Settings** → **Rules** → **Rulesets** → **Protect main**. Keep **Require a pull request before merging** on, **Required approvals** at **2**, **Require review from Code Owners** on, **Dismiss stale pull request approvals when new commits are pushed** on, **Require approval of the most recent reviewable push** on, and **Require conversation resolution before merging** on. Keep **Bypass list** empty. Keep the eight required status checks and **Require branches to be up to date before merging** as listed above.
3. **List a new account in `.github/CODEOWNERS`.** Open a branch and change the owner line from `* @Habeeb556` to list the existing owner and at least one new reviewer, for example:

   ```text
   * @Habeeb556 @reviewer-one @reviewer-two
   ```

   Replace the example names with the real usernames from step 1. Open a pull request for this one-line change. The pull request itself needs the approvals it introduces. After it merges, the new accounts are code owners.
4. **Review and merge each pull request.** On every pull request, both required reviewers approve from their own accounts, and at least one of them is a code owner. Resolve every review conversation. If anyone pushes a new commit, the old approvals are dismissed: ask both reviewers to approve again. Keep the branch up to date with `main`, wait for all eight checks, and merge with **Squash and merge**.
5. **Unblock the open pull requests.** After steps 1 to 3, ask the two new reviewers to approve PR #66 and PR #68. Merge PR #66 first. PR #69 is stacked on PR #66: after #66 merges, change PR #69's base branch to `main`, then get its approvals and merge it. Merge PR #68 like any other change.

If only one new reviewer can be added, set **Required approvals** to **1**; the Scorecard score drops to 8/10 and the code scanning alert reopens. If no second reviewer can be added, merging your own pull request requires turning the review rules off, and the alert also reopens. Do not add a reviewer who cannot approve from their own account.

- **Honest limit of scans.** Automated tests and scans reduce risk. They do not prove that the code or dependencies have no vulnerability. A problem can stay unknown until a scanner or a person finds it.

## Deployment and compliance

- **TLS is yours.** The page has no TLS of its own. Keep it on loopback, or put it behind a reverse proxy that ends TLS. The sign-in cookie turns `Secure` only over TLS or through a proxy on this machine. Do not publish the UI or the operations listener as unauthenticated public routes; put the UI behind an administrator proxy.
- **Network and host.** Set `bind`, use a firewall, keep `ops_addr` on loopback and reach it only through an authenticated administrator proxy or a pod-local scrape, run the service as its own account, and keep the host patched. The service unit uses `NoNewPrivileges`, `PrivateTmp`, `ProtectSystem=strict` and `ProtectHome=true`, and it can write only to `/var/lib/mongoscoop`.
- **Protect the data folder.** `secret.key`, `config.json`, `backups/`, `runs/` and `audit.json` hold secrets or exported data. Limit who can read them.
- **Use a read-only MongoDB login.** It is the stronger wall behind the guard.
- **Tune the settings.** Idle minutes, failed-try limit and window, query timeout, row limit, history limit, history days and activity log days are administrator settings. Choose them for your risk.
- **Compliance depends on you.** mongoscoop provides these controls. Whether your use meets a standard, regulation or internal policy depends on your infrastructure, deployment configuration and governance. Review your own setup and keep your own records.
