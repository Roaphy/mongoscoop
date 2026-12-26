# mongoscoop

*scoop the data out, hand it over.*

[![packages](https://github.com/Roaphy/mongoscoop/actions/workflows/packages.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/packages.yml)
[![latest release](https://img.shields.io/github/v/release/Roaphy/mongoscoop?display_name=tag&sort=semver)](https://github.com/Roaphy/mongoscoop/releases/latest)
[![tests](https://github.com/Roaphy/mongoscoop/actions/workflows/tests.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/tests.yml)
[![CodeQL](https://github.com/Roaphy/mongoscoop/actions/workflows/codeql.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/codeql.yml)
[![OSV-Scanner](https://github.com/Roaphy/mongoscoop/actions/workflows/osv-scanner.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/osv-scanner.yml)
[![OpenSSF Scorecard](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fapi.scorecard.dev%2Fprojects%2Fgithub.com%2FRoaphy%2Fmongoscoop%2F&query=%24.score&label=OpenSSF%20Scorecard&color=yellowgreen)](https://scorecard.dev/viewer/?uri=github.com/Roaphy/mongoscoop)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

**Contents**

- [Overview](#overview)
- [Install and upgrade](#install-and-upgrade)
- [Verify a release](#verify-a-release)
- [Use mongoscoop](#use-mongoscoop)
- [Configuration and command line](#configuration-and-command-line)
- [Security, troubleshooting and support](#security-troubleshooting-and-support)
- [License](#license)

## Overview

Export MongoDB query results to an Excel or CSV file from a browser page instead of a shell: pick a saved data source, run a `mongosh` script, and download the result. One static Go binary: no Node, no driver, no Python.

mongoscoop is a self-hosted team server for MongoDB exports. Administrators manage data sources, scripts, users and groups. A bounded read-only script guard and a read-only MongoDB login protect the data path, and every action is recorded in a tamper-evident audit trail. The Shape builder creates query scripts from sampled documents, locally and with no model or outside service.

https://github.com/user-attachments/assets/d7d1be57-6568-479f-9f4f-2d379ede5471

*A 52-second tour of the 3.2.2 page: pick a data source, read the shape of one collection, build a search by clicking, make the Excel file, then view the history, the activity log, the users and groups, support, and the redesigned settings with Backup & Restore.*

Works with any database `mongosh` can reach: MongoDB 4.4 and newer, standalone or replica set, including Atlas (`mongodb+srv://`). Packages are available for RHEL 8, RHEL 9 and Ubuntu 22.04+ / Debian 12, with a standalone Linux `amd64` binary.

Why not `mongoexport`? It needs a `--fields` list and the filter retyped for every run. In mongoscoop, the query is a saved script that someone else can rerun from a page, and the file is one click away.

See [SECURITY.md](SECURITY.md), [CONTRIBUTING.md](CONTRIBUTING.md), [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md), [AUTHORS](AUTHORS) and [NOTICE](NOTICE) for project policies and attribution.

## Install and upgrade

The host needs `mongosh`, because mongoscoop runs it. If `mongosh` is not on `PATH`, set `mongosh_bin` in `config.json`.

### Packages

Download a package from the Releases page. Use the `.el8` package on RHEL 8 and the `.el9` package on RHEL 9 and compatible systems:

```bash
# RHEL, Rocky or Alma
sudo dnf -y install ./mongoscoop-<version>-1.el9.x86_64.rpm

# Ubuntu 22.04+ or Debian 12
sudo apt-get install -y ./mongoscoop_<version>_amd64.deb

sudo systemctl enable --now mongoscoop
```

| Path | Purpose |
| --- | --- |
| `/usr/bin/mongoscoop` | The binary |
| `/var/lib/mongoscoop` | Config, run history and export files |

### Standalone binary

Download the Linux `amd64` binary from a release, make it executable and start it:

```bash
chmod +x ./mongoscoop
./mongoscoop --open=false
```

It listens on loopback port `8787` by default and keeps its config in `~/.config/mongoscoop` unless `MONGOSCOOP_HOME` is set. Run `mongoscoop --help` for all options.

### Containers and Kubernetes

Container and Kubernetes examples are in `Dockerfile`, `deploy/container-config.json` and `deploy/kubernetes`. The image carries the `mongoscoop` binary and `mongosh`. Publish the UI on loopback or behind an authenticated TLS proxy:

```bash
docker run -d --name mongoscoop -p 127.0.0.1:<port>:8787 \
  -v mongoscoop-data:/var/lib/mongoscoop \
  -e MONGOSCOOP_TOKEN_FILE=/run/secrets/token \
  --mount type=bind,source=<path-to-token>,target=/run/secrets/token,readonly \
  ghcr.io/roaphy/mongoscoop:latest
```

Use the supplied Kubernetes manifests for the ConfigMap, Secret, persistent volume and pinned image digests. Replace all placeholder secret values before use.

### Host config and secret files

On a host, mongoscoop reads `/etc/mongoscoop/config.json` when it exists, or the path from `MONGOSCOOP_CONFIG` / `--config`. Keep secrets in files owned by the service account instead of command-line values: set `MONGOSCOOP_TOKEN_FILE` or `MONGOSCOOP_METRICS_TOKEN_FILE`. Secret files readable by other accounts are refused.

### Upgrade

Install the newer package over the old one, restart the service and check the version:

```bash
sudo dnf -y upgrade ./mongoscoop-3.2.2-1.el9.x86_64.rpm
# or: sudo dpkg -i ./mongoscoop_3.2.2_amd64.deb && sudo apt-get -f install
sudo systemctl restart mongoscoop
mongoscoop --version
```

Config, accounts, data sources and history stay in the data folder. Restarting signs everyone out. To roll back, install the older package the same way.

## Verify a release

Release artifacts include signed build provenance attestations and keyless cosign signatures. Use the file name you downloaded:

```bash
gh attestation verify ./mongoscoop --repo Roaphy/mongoscoop
cosign verify-blob ./mongoscoop --bundle ./mongoscoop.bundle \
  --certificate-identity-regexp 'https://github.com/Roaphy/mongoscoop/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

For the container image, verify the tag and digest with Cosign v3.1.7 or later:

```bash
cosign verify ghcr.io/roaphy/mongoscoop:<tag> \
  --certificate-identity-regexp 'https://github.com/Roaphy/mongoscoop/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
cosign verify ghcr.io/roaphy/mongoscoop@<digest> \
  --certificate-identity-regexp 'https://github.com/Roaphy/mongoscoop/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

With Cosign v2.6.6, add `--new-bundle-format` for a blob bundle and `--experimental-oci11` for an image. Releases after 3.2.2 use the Cosign v3 bundle format and OCI 1.1 referrers; older bundles through 3.2.2 use the legacy format and verify with the same command.

These checks show where and how a file was built. They do not prove that the software has no bugs. See [SECURITY.md](SECURITY.md#automated-checks-and-repository-controls) for release and repository controls.

## Use mongoscoop

### First sign-in

Open `http://<host>:<port>/` (by default `127.0.0.1:8787`). Sign in with the initial `admin` account and set a new password before using the page. A new password needs at least 12 characters, with a letter and a digit or symbol. Sessions live in memory, so a restart signs everyone out.

Forgot the administrator password? Reset it on the server and restart the service:

```bash
sudo -u mongoscoop mongoscoop passwd --config /var/lib/mongoscoop/config.json
sudo systemctl restart mongoscoop
```

### Data sources and SSH

An administrator adds a source under **Data sources** → **New data source**. Enter the host, port, database, authentication database, user and password, or paste a connection string:

```text
mongodb://<user>:<password>@<host>:<port>/<database>?authSource=admin
```

Replica sets, `mongodb+srv://` strings and TLS options are supported. **Test** checks the connection, **Databases** lists what the login can reach, and **Save** stores the source. Use the **Groups** checkboxes to choose who can use it; an empty selection limits it to administrators.

Use a read-only MongoDB login. The script guard blocks writes, but a login without write rights is a stronger boundary:

```javascript
db.getSiblingDB("<auth-db>").createUser({
  user: "<readonly-user>",
  pwd: "<password>",
  roles: [
    { role: "read", db: "<database>" },
    { role: "clusterMonitor", db: "admin" }
  ]
})
```

Never give the export login `readWrite`, `dbAdmin` or `root`. Use `readAnyDatabase` instead of `read` when one login must export from several databases.

**SSH jump host (optional).** Enter the bastion host, port, user and authentication (password or private key). Host-key verification is always required with a `known_hosts` file or pinned fingerprint; skipping verification is not supported. SSH needs `mongosh` 1.1.8 or newer and does not support `mongodb+srv://`. Keep the private key file private (`chmod 600`). Each operation opens a fresh tunnel through the jump host. See [SECURITY.md](SECURITY.md#passwords-and-sessions) for credential handling.

### Run and export

Paste a normal `mongosh` script in **Export** → **Script**. `emit(rows)` writes rows to the file; `print()` goes to **Script output**.

```javascript
const rows = db.getCollection("orders")
  .find({ status: "paid" }, { _id: 0, customer: 1, total: 1 })
  .limit(5000)
  .toArray();

emit(rows);
```

A cursor (`emit(db.orders.find({}))`) and `emitRow({...})` also work. Choose **Excel file (.xlsx)** or **CSV file (.csv)** above **Run and make the file**. The page previews the first rows; **Download** gives all rows in the chosen format. Nested documents become dotted columns, `ObjectId` values are hex, dates are ISO 8601 UTC, and arrays stay JSON in one cell. Excel output preserves text such as leading zeros and long numbers, while plain numbers remain numeric.

Runs continue on the server when the page closes or an idle session ends. **History** keeps recent runs with their files, and owners or administrators can cancel queued or running jobs. **Schedule run** queues a script for later. Limits for workers, queue size, timeouts, retries, row counts, preview rows and history retention are set under **Settings**. An optional bounded streaming export path is available with `exports.streaming` in `config.json` for large exports.

![The Shape card after Read shape: collection diagram, definition, fields with example values, search builder and generated query](docs/mongoscoop-shape.png)

### Shape

The **Shape** card reads a sample of one collection and shows its fields, types, example values and a diagram. Pick the database and collection, press **Read shape**, then click a field to add a search condition. **Use in Export** writes the generated `mongosh` query into the Script box. Shape access is read-only, sampling is local and deterministic, and no model or outside service is used. Secret-looking fields do not keep example values. A sample can miss rare fields, so press **Read shape** again for another look.

### History, users and groups

**History** lists recent runs with downloads, column counts and durations. Delete one run, delete empty runs or clear history; administrators see every account's runs.

Under **Users**, administrators add accounts with a role and groups. A group controls access to data sources, scripts and runs. Administrators can disable an account without deleting it, unlock a locked account and export the user list as CSV. Accounts change their password at the next sign-in after an administrator reset.

## Configuration and command line

Settings changed in the admin page are stored in `config.json`. Common keys include:

| Key | Purpose |
| --- | --- |
| `bind`, `port` | UI listen address and port; loopback by default. |
| `tls_cert`, `tls_key` | PEM certificate chain and private key for built-in HTTPS; set both or neither. |
| `ops_addr` | Loopback address for the separate health and metrics listener. |
| `mongosh_bin` | Path to `mongosh` when it is not on `PATH`. |
| `support_url` | URL for the sign-in page Support link: `https://`, `http://` or `mailto:`. Defaults to the repository Support section. |
| `exports.streaming` | Enable the bounded streaming export path for large runs. |
| `disable_external_links` | Remove external links from the UI for air-gapped builds. |

Use built-in HTTPS by setting `tls_cert` and `tls_key` to PEM files readable only by the service account, or keep `bind` on loopback and place mongoscoop behind an authenticated TLS reverse proxy. If remote users need direct access, restrict `bind` to a private interface, allow only trusted networks in your firewall, and use TLS. Never expose the UI or operations listener as an unauthenticated public route.

### Command line

```bash
mongoscoop run --connection <name> --script <script-file> --out <file.csv>
mongoscoop run --connection <name> --code 'emit(db.<collection>.find({}).limit(10).toArray());'
mongoscoop passwd --config <path-to-config>
mongoscoop audit verify --config <path-to-config>
```

`run` uses the same read-only guard as the browser. Without `--out`, CSV goes to standard output and the row count to standard error. `passwd` resets an account password. `audit verify` checks the activity log hash chain and exits non-zero if it detects tampering.

### Health, readiness and metrics

The server opens a separate loopback-only operations listener for `/healthz`, `/readyz` and `/metrics`; these routes are not available on the UI port. `/healthz` checks `mongosh`, the data folder and the listening port. `/readyz` checks that the data folder is writable. `/metrics` returns Prometheus text only with `Authorization: Bearer <token>` using `MONGOSCOOP_METRICS_TOKEN` or `--metrics-token`; an empty token locks the endpoint. Metrics contain aggregate counters and timing data, with no labels or customer data.

```bash
curl -H "Authorization: Bearer <token>" http://<ops-host>:<ops-port>/metrics
```

Set the listener address with `ops_addr`, `--ops-addr` or `MONGOSCOOP_OPS_ADDR`; non-loopback addresses are refused. Keep the operations listener on loopback and scrape it locally, from a pod-local sidecar or through an authenticated proxy. See [SECURITY.md](SECURITY.md#operations-and-monitoring).

## Security, troubleshooting and support

Security is documented in [SECURITY.md](SECURITY.md). In short, mongoscoop uses role-based accounts and groups, a bounded read-only script guard, sealed secrets, browser security headers, an HMAC audit chain and optional encrypted config backups. Report vulnerabilities privately through [SECURITY.md](SECURITY.md#reporting-a-vulnerability); do not open a public issue.

Useful sections: [security model](SECURITY.md#security-model), [passwords and sessions](SECURITY.md#passwords-and-sessions), [operations and monitoring](SECURITY.md#operations-and-monitoring), [audit logging and backups](SECURITY.md#audit-logging-and-backups), [automated checks and repository controls](SECURITY.md#automated-checks-and-repository-controls) and [deployment guidance](SECURITY.md#deployment-guidance).

### Troubleshooting

| Symptom | What to check |
| --- | --- |
| `mongosh was not found` or startup fails | Install `mongosh`, set `mongosh_bin`, and check **Settings → Diagnostics** and `/healthz`. |
| Port is in use | Stop the other process or choose another `port` with `--port`. |
| Authentication failed | Check `<user>`, `<password>`, `authSource` and that the user exists in that database. |
| Not authorized | Grant the login read access and `clusterMonitor` for listing databases. |
| Read-only or write refused | The script contains a write operation. Change it to a read query. |
| Timeout, queue full or job limit | Narrow the query, wait for the current run, or adjust job limits in **Settings**. |
| Export runs out of disk space | Free space in the data folder or reduce the result with a filter or row limit. |
| Connection or TLS error | Check `<host>`, `<port>`, DNS, firewall path, certificate hostname and CA. Do not disable certificate checks. |
| Page does not load or TLS fails | Check service logs, `bind`, `port`, and that both `tls_cert` and `tls_key` point to readable PEM files. |
| Operations probe fails | Keep `ops_addr` on loopback and call `/healthz` or `/readyz` from the server or a pod-local probe. |

When a run or connection test fails, the page shows a short message and a **Technical details** section with the raw error. Failed runs also keep the error in **Activity**.

### Support

Use [GitHub Issues](https://github.com/Roaphy/mongoscoop/issues) for public bug reports and feature requests. Report security problems privately through [SECURITY.md](SECURITY.md#reporting-a-vulnerability). For commercial or consulting support, contact the maintainers through the repository. Never send passwords, tokens, private keys, connection strings, customer data or exploit payloads in a public issue.

The sign-in page footer shows a **Support** link. It opens [the Support section](https://github.com/Roaphy/mongoscoop#support) by default. An administrator can change it under **Settings** → **Support URL**, or set `support_url` in `config.json`, to an `https://`, `http://` or `mailto:` destination. Leave the field empty to use the default. In air-gapped builds, set `disable_external_links` to `true` to hide the Support link and block mailto links.

Project files: [Contributing](CONTRIBUTING.md), [Code of Conduct](CODE_OF_CONDUCT.md), [Security policy](SECURITY.md), [Authors](AUTHORS), [License](LICENSE), [Notice](NOTICE) and [Release notes template](packaging/release-notes.md).

## License

mongoscoop is licensed under the [Apache License 2.0](LICENSE). See [NOTICE](NOTICE) and [AUTHORS](AUTHORS) for attribution. Releases through `v3.2.2` remain available under the MIT License.
