<div align="center">
  <img src="docs/brand/icon.png" width="88" alt="mongoscoop icon">
  <h1>mongoscoop</h1>
  <p><em>scoop the data out, hand it over.</em></p>
  <p>
    <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="License: Apache-2.0"></a>
    <a href="https://github.com/Roaphy/mongoscoop/releases/latest"><img src="https://img.shields.io/github/v/release/Roaphy/mongoscoop" alt="release"></a>
    <a href="https://github.com/Roaphy/mongoscoop/releases"><img src="https://img.shields.io/github/downloads/Roaphy/mongoscoop/total" alt="downloads"></a>
    <a href="https://github.com/Roaphy/mongoscoop/blob/main/go.mod"><img src="https://img.shields.io/github/go-mod/go-version/Roaphy/mongoscoop" alt="Go version"></a>
    <a href="https://github.com/Roaphy/mongoscoop/actions/workflows/tests.yml"><img src="https://github.com/Roaphy/mongoscoop/actions/workflows/tests.yml/badge.svg" alt="tests"></a>
    <a href="https://github.com/Roaphy/mongoscoop/actions/workflows/roaphy-gate.yml"><img src="https://github.com/Roaphy/mongoscoop/actions/workflows/roaphy-gate.yml/badge.svg" alt="gate"></a>
    <a href="https://scorecard.dev/viewer/?uri=github.com/Roaphy/mongoscoop"><img src="https://api.scorecard.dev/projects/github.com/Roaphy/mongoscoop/badge" alt="OpenSSF Scorecard"></a>
  </p>
  <p><sub>A <a href="https://github.com/Roaphy">Roaphy</a> tool</sub></p>
</div>

**Contents**

- [Overview](#overview)
- [Install and upgrade](#install-and-upgrade)
- [Use mongoscoop](#use-mongoscoop)
- [Configuration and command line](#configuration-and-command-line)
- [Security and support](#security-and-support)

## Overview

Export MongoDB query results to an Excel or CSV file from a browser page instead of a shell: pick a saved data source, run a `mongosh` script, and download the result. mongoscoop is one static Go binary with a browser UI, role-based accounts and groups, a read-only script guard and an audit trail. Administrators manage data sources, scripts, users and groups from the page.

https://github.com/user-attachments/assets/2e38ed05-54a1-4a2b-a856-2506b24df334

*A 63-second promo of mongoscoop 3.2.2: export, shape, history, dashboard, users, activity and settings.*

Works with any database `mongosh` can reach: MongoDB 4.4 and newer, standalone or replica set, including Atlas (`mongodb+srv://`). Packages are available for RHEL 8, RHEL 9 and Ubuntu 22.04+ / Debian 12, with a standalone Linux `amd64` binary.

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

It keeps its config in `~/.config/mongoscoop` unless `MONGOSCOOP_HOME` is set. Run `mongoscoop --help` for all options.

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

On a host, mongoscoop reads `/etc/mongoscoop/config.json` when it exists, or the path from `MONGOSCOOP_CONFIG` / `--config`. Keep secrets in files owned by the service account instead of command-line values: set `MONGOSCOOP_TOKEN_FILE` or `MONGOSCOOP_METRICS_TOKEN_FILE`.

### Upgrade

Install the newer package over the old one, restart the service and check the version:

```bash
sudo dnf -y upgrade ./mongoscoop-3.2.2-1.el9.x86_64.rpm
# or: sudo dpkg -i ./mongoscoop_3.2.2_amd64.deb && sudo apt-get -f install
sudo systemctl restart mongoscoop
mongoscoop --version
```

Config, accounts, data sources and history stay in the data folder. To roll back, install the older package the same way.

## Use mongoscoop

### First sign-in

Open `http://<host>:<port>/`. Sign in with the initial `admin` account and set a new password before using the page. A new password needs at least 12 characters, with a letter and a digit or symbol. Sessions live in memory, so a restart signs everyone out.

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

TLS options are supported. **Test** checks the connection, **Databases** lists what the login can reach, and **Save** stores the source. Use the **Groups** checkboxes to choose who can use it; an empty selection limits it to administrators.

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

**SSH jump host (optional).** Enter the bastion host, port, user and authentication (password or private key). Host-key verification is always required with a `known_hosts` file or pinned fingerprint; skipping verification is not supported. SSH needs `mongosh` 1.1.8 or newer and does not support `mongodb+srv://`. Keep the private key file private (`chmod 600`). For credential handling, see [Passwords and sessions](SECURITY.md#passwords-and-sessions).

### Run and export

Paste a normal `mongosh` script in **Export** → **Script**. `emit(rows)` writes rows to the file; `print()` goes to **Script output**.

```javascript
const rows = db.getCollection("orders")
  .find({ status: "paid" }, { _id: 0, customer: 1, total: 1 })
  .limit(5000)
  .toArray();

emit(rows);
```

A cursor (`emit(db.orders.find({}))`) and `emitRow({...})` also work. Choose **Excel file (.xlsx)** or **CSV file (.csv)** above **Run and make the file**. The page previews the first rows; **Download** gives all rows in the chosen format. Nested documents become dotted columns, `ObjectId` values are hex, dates are ISO 8601 UTC, and arrays stay JSON in one cell.

Runs continue on the server when the page closes or an idle session ends. Owners or administrators can cancel queued or running jobs. **Schedule run** queues a script for later. Limits for workers, queue size, timeouts, retries, row counts, preview rows and history retention are set under **Settings**.

![The Shape card after Read shape: collection diagram, definition, fields with example values, search builder and generated query](docs/mongoscoop-shape.png)

### Shape

The **Shape** card reads a sample of one collection and shows its fields, types, example values and a diagram. Pick the database and collection, press **Read shape**, then click a field to add a search condition. **Use in Export** writes the generated `mongosh` query into the Script box. Shape access is read-only, sampling is local and deterministic, and no model or outside service is used. A sample can miss rare fields, so press **Read shape** again for another look. Secret-looking fields do not keep example values.

### History, users and groups

**History** lists recent runs with downloads, column counts and durations. Delete one run, delete empty runs or clear history; administrators see every account's runs. Under **Users**, administrators add accounts with a role and groups. A group controls access to data sources, scripts and runs. Administrators can disable an account without deleting it, unlock a locked account and export the user list as CSV. Accounts change their password at the next sign-in after an administrator reset.

## Configuration and command line

Settings changed in the admin page are stored in `config.json`. Common keys include:

| Key | Purpose |
| --- | --- |
| `bind`, `port` | UI listen address and port; `127.0.0.1:8787` by default. |
| `tls_cert`, `tls_key` | PEM certificate chain and private key for built-in HTTPS; set both or neither. |
| `ops_addr` | Loopback address for the separate health and metrics listener. |
| `mongosh_bin` | Path to `mongosh`. |
| `exports.streaming` | Enable the bounded streaming export path for large runs. |
| `disable_external_links` | Hide external links, including the Support link on the sign-in page, for air-gapped builds. |

For TLS, network and monitoring rules, see [Deployment guidance](SECURITY.md#deployment-guidance). Health probes (`/healthz`, `/readyz`) and Prometheus metrics (`/metrics`) are served only by the separate loopback listener.

### Command line

```bash
mongoscoop run --connection <name> --script <script-file> --out <file.csv>
mongoscoop run --connection <name> --code 'emit(db.<collection>.find({}).limit(10).toArray());'
mongoscoop audit verify --config <path-to-config>
```

`run` uses the same read-only guard as the browser. Without `--out`, CSV goes to standard output and the row count to standard error. `audit verify` checks the activity log hash chain and exits non-zero if it detects tampering.

## Security and support

Report vulnerabilities privately through [Reporting a vulnerability](SECURITY.md#reporting-a-vulnerability); do not open a public issue.

### Troubleshooting

| Symptom | What to check |
| --- | --- |
| `mongosh was not found` or startup fails | Check **Settings → Diagnostics** and `/healthz`. |
| Port is in use | Stop the other process or choose another `port` with `--port`. |
| Authentication failed | Check `<user>`, `<password>`, `authSource` and that the user exists in that database. |
| Not authorized | Grant the login read access and `clusterMonitor` for listing databases. |
| Read-only or write refused | The script contains a write operation. Change it to a read query. |
| Timeout, queue full or job limit | Narrow the query or wait for the current run. |
| Export runs out of disk space | Free space in the data folder or reduce the result with a filter or row limit. |

When a run or connection test fails, the page shows a short message and a **Technical details** section with the raw error. Failed runs also keep the error in **Activity**.

### Support

Use [GitHub Issues](https://github.com/Roaphy/mongoscoop/issues) for public bug reports and feature requests. For commercial or consulting support, contact the maintainers through the repository. Never send passwords, tokens, private keys, connection strings, customer data or exploit payloads in a public issue.

Project files: [Contributing](CONTRIBUTING.md), [Maintainers](MAINTAINERS.md), [Authors](AUTHORS), [License](LICENSE) and [Notice](NOTICE).
