# Security Policy

This page summarizes the security model and repository controls for mongoscoop. It is not a certification or a formal audit.

## Reporting a vulnerability

Report vulnerabilities privately through GitHub private vulnerability reporting:
https://github.com/Roaphy/mongoscoop/security/advisories/new

Do not disclose a vulnerability in a public issue, discussion or pull request. Do not include live secrets, passwords, tokens, private keys, connection strings, customer data or real exploit payloads. Use a minimal description with the affected version, impact and reproduction steps that use placeholder values. The maintainers aim to acknowledge reports within a reasonable time and agree on a disclosure date before public disclosure.

## Supported versions

Security fixes target the latest release line and `main`. Older releases do not receive security patches. Upgrade to the latest release before reporting a problem when possible, and include the output of `mongoscoop --version` in the report.

This is a small, maintainer-led project. Community response is best effort unless a separate written support agreement says otherwise.

## Security and support boundary

- **Security reports:** use GitHub private vulnerability reporting at the link above. This is the only channel for vulnerability details.
- **Community bugs and feature requests:** use public GitHub Issues. Do not include secrets or exploit details.
- **Commercial or consulting support:** contact the maintainers through the repository. It does not replace private vulnerability reporting or promise a fix date unless a written agreement says so.
- **Never send secrets or exploit payloads** to GitHub Issues or any public channel.

## Security model

mongoscoop is a read-only query and export tool with a small surface:

- it is one static Go binary that runs `mongosh` with a read-only guard and a time limit;
- it serves one web page and JSON API from the same process, with no Node, Python or database driver;
- the Shape builder samples documents locally and deterministically, with no model or external service;
- security relies on clear boundaries, authentication and TLS, the read-only guard, private secret storage, browser rules and the audit chain, not on hidden or obfuscated code.

## Data path and exports

- **Read-only guard on every script.** The runner adds a guard before a script runs. It blocks write operations, aggregation output stages, extra connections, shell and module loading, and other runtime paths that could bypass the guard. Read-only mode is forced on every load and save. The web and command-line paths share the guard. Use a read-only MongoDB login as a second layer; see [Data sources and SSH](README.md#data-sources-and-ssh).
- **Safe export files.** CSV cells that could be interpreted as formulas are neutralized, and Excel text cells are stored as text so they are never evaluated. Files are written to a temporary file and renamed on success, with available disk space checked before saving. Failed, interrupted or cancelled runs leave no partial export.
- **Limits and retention.** Run timeouts, row limits, history retention, preview size and job queue limits are administrator settings. Runs finish on the server after a page closes or a session ends. A run and its file are visible only to accounts allowed to see that run.

## Passwords and sessions

- **Login passwords are hashed.** Passwords are stored with PBKDF2-HMAC-SHA256 and verified with a constant-time comparison. A password needs 12 to 1,024 characters, with at least one letter and one digit or symbol.
- **Data source secrets are protected at rest.** Data source passwords and connection strings are sealed in `config.json` with AES-256-GCM using a separate key file. SSH passwords, key passphrases and tunnel credentials are sealed too and are redacted from errors and logs. SSH host-key verification is mandatory; skipping it is not supported.
- **Sessions and sign-in.** The session cookie is HttpOnly and SameSite=Strict, and becomes Secure over TLS. Sessions live in memory, a new sign-in ends older sessions for the same account, and disabled or deleted accounts lose access at once. Idle sign-out and failed sign-in limits are configurable. A fresh install requires a new administrator password at first sign-in.
- **Request checks.** API requests that carry JSON require the correct content type, state-changing requests are checked for same-origin, bodies and field lengths are bounded, and server-side validation checks host, port, role, group and backup names.
- **Browser rules.** Pages send security headers and a restrictive Content Security Policy, load no inline scripts or styles, and keep application assets behind sign-in.

## Operations and monitoring

- **Separate loopback listener.** `/healthz`, `/readyz` and `/metrics` are served only by a second HTTP listener, on loopback by default. The UI port returns 404 for them. Configure the address with `ops_addr`, `--ops-addr` or `MONGOSCOOP_OPS_ADDR`; non-loopback addresses are refused at startup.
- **Probes.** `/healthz` reports whether `mongosh`, the data folder and the port are usable. `/readyz` checks that the data folder is writable. Neither exposes secrets or connection strings.
- **Metrics require a bearer token.** `/metrics` returns Prometheus text only when the request sends the configured token from `MONGOSCOOP_METRICS_TOKEN` or `--metrics-token`. An empty token locks the endpoint. The page session cookie is never accepted, and metrics contain aggregate counters and timing data with no labels or customer data.
- **Keep the surface private.** Do not publish the UI or operations listener as a public route. Put the UI behind an authenticated TLS proxy or a private network, and scrape metrics from loopback, a pod-local sidecar or an authenticated proxy. Use a network policy in Kubernetes where available.

## Audit logging and backups

- **Tamper-evident activity log.** The activity log uses an HMAC-SHA256 hash chain with a separate key, plus checkpoints and a head record so edits, deletions, reordering and truncation are detectable. Clearing or pruning the log preserves verification through a signed checkpoint. An administrator can inspect chain status in **Activity**. Verify a log offline with `mongoscoop audit verify --config <path-to-config>`; it exits non-zero on tampering.
- **Honest limits.** A compromised service account or stolen audit key can forge entries. Verification detects edits by someone without the key, not a full host compromise.
- **Optional forwarding.** Administrators can forward audit events to syslog or an HTTPS webhook. Forwarding is off by default, uses a bounded non-blocking queue, redacts sensitive values and never changes the local log. Webhook URLs and signing secrets are sealed in the config; plain HTTP webhooks are refused unless explicitly allowed.
- **Config durability and backups.** Config saves are atomic. Administrators can create config backups with optional passphrase encryption, and restore a backup after validation; a restore ends all sessions. If the config is corrupt on load, the server preserves the broken file and tries the newest valid backup. Treat the config, keys, backups, runs and audit log as sensitive data.

## Automated checks and repository controls

- **Continuous checks.** CI calls the shared Roaphy reusable workflows, pinned to a full 40-character commit SHA: `reusable-go.yml` (gofmt, go vet, go test -race, golangci-lint v2 and govulncheck), `reusable-security.yml` (OpenSSF Scorecard, OSV-Scanner, and Trivy container and deployment scans), and `go-security.yml` (Trivy RPM and DEB package scans). It also runs CodeQL, the live MongoDB and `mongosh` tests, read-only guard tests, package install checks, container builds, dependency updates and the Roaphy Gate. Local checks run with `bash test/check.sh`.
- **Release integrity.** Release files and container images include build provenance attestations and keyless Cosign v3.1.7 signatures. A manual workflow, `cosign-v3-test.yml`, checks signing and verification with the `cosign-v3-test` tag before a release. See [Verifying a release](#verifying-a-release).
- **Repository protections.** Pull requests require review, code owner approval, resolved conversations and required checks. Dependabot, secret scanning and push protection, private vulnerability reporting and code scanning are enabled. `.github/CODEOWNERS` is the source of truth for path ownership.
- **Honest limit of scans.** Automated tests and scans reduce risk. They do not prove that the code or dependencies have no vulnerability.

### Verifying a release

Release artifacts include signed build provenance attestations and keyless cosign signatures. Use the file name you downloaded:

```bash
gh attestation verify ./mongoscoop --repo Roaphy/mongoscoop
cosign verify-blob ./mongoscoop --bundle ./mongoscoop.bundle \
  --certificate-identity-regexp 'https://github.com/Roaphy/mongoscoop/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

For a container image, verify the digest:

```bash
cosign verify ghcr.io/roaphy/mongoscoop@<digest> \
  --certificate-identity-regexp 'https://github.com/Roaphy/mongoscoop/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

With Cosign v2.6.6, add `--new-bundle-format` for a blob bundle and `--experimental-oci11` for an image. Releases after 3.2.2 use the Cosign v3 bundle format and OCI 1.1 referrers; older bundles through 3.2.2 use the legacy format and verify with the same command. These checks show where and how a file was built. They do not prove that the software has no bugs.

## Deployment guidance

- **Use TLS.** Set both `tls_cert` and `tls_key` in `config.json` to PEM files readable only by the service account, or keep `bind` on loopback and use an authenticated TLS reverse proxy. Never expose the UI or operations listener as an unauthenticated public route.
- **Limit network access.** Restrict the UI to trusted networks and an authenticated proxy. Keep the operations listener on loopback and reach it only from local monitoring or a pod-local sidecar. Use a firewall or network policy as an additional layer.
- **Run with least privilege.** Run the service as its own account, keep the host patched and protect the data folder, config, keys, backups, runs and audit log from other accounts. Supply runtime tokens through restricted secret files rather than command-line arguments; secret files readable by other accounts are refused.
- **Use a read-only MongoDB login.** It is the stronger wall behind the script guard. Tune sign-in, timeout, row, history and retention settings for your risk.
- **Compliance depends on you.** mongoscoop provides these controls. Whether your deployment meets a standard, regulation or internal policy depends on your infrastructure, configuration and governance.
