# mongoscoop

*scoop the data out, hand it over.*

[![packages](https://github.com/Roaphy/mongoscoop/actions/workflows/packages.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/packages.yml)
[![latest release](https://img.shields.io/github/v/release/Roaphy/mongoscoop?display_name=tag&sort=semver)](https://github.com/Roaphy/mongoscoop/releases/latest)
[![tests](https://github.com/Roaphy/mongoscoop/actions/workflows/tests.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/tests.yml)
[![CodeQL](https://github.com/Roaphy/mongoscoop/actions/workflows/codeql.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/codeql.yml)
[![OSV-Scanner](https://github.com/Roaphy/mongoscoop/actions/workflows/osv-scanner.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/osv-scanner.yml)
[![OpenSSF Scorecard](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fapi.scorecard.dev%2Fprojects%2Fgithub.com%2FRoaphy%2Fmongoscoop%2F&query=%24.score&label=OpenSSF%20Scorecard&color=yellowgreen)](https://scorecard.dev/viewer/?uri=github.com/Roaphy/mongoscoop)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

Export MongoDB query results to an Excel file from a browser page instead of a shell: pick a saved data source, run a `mongosh` script, and download the rows as an `.xlsx` file. One static Go binary: no Node, no driver, no Python.

mongoscoop is a self-hosted team/company server for MongoDB exports. Administrators manage data sources, scripts, users and groups; access uses role-based accounts and group sharing; every action is recorded in a tamper-evident audit trail; and a read-only script guard, with a read-only MongoDB login recommended behind it, protects the data path. The Shape builder synthesises query scripts deterministically from sampled documents and uses no model or outside service. The current release has no AI adapter; any future AI adapter must be local-only, opt-in and off by default. No SaaS AI or hosted model is required.

https://github.com/user-attachments/assets/c2ded179-dd36-43c8-a40d-88be82e95c0a

*A 32-second tour of the 3.2.1 page: pick a data source, read the shape of one collection, build a search by clicking, make the Excel file, then view the history, the users and groups, and the settings.*

Install it once on the database host with one command. After that, data sources, scripts and exported files live in the browser. The command line is optional.

Works with any database `mongosh` can reach: MongoDB 4.4 and newer, standalone or replica set, including Atlas (`mongodb+srv://`). Every release is built and smoke-installed on RHEL 8, RHEL 9 and Ubuntu 22.04 in CI.

Why not `mongoexport`? It needs a `--fields` list and the filter retyped for every run. It is also a shell command that whoever holds the connection string has to remember. In mongoscoop, the query is a saved script that someone else can re-run from a page, and the file is one click away.

## Contents

- [Install](#install)
- [Upgrade](#upgrade)
- [Verify a release](#verify-a-release)
- [First sign-in](#first-sign-in)
- [Add a data source](#add-a-data-source)
- [Run a query and take the file](#run-a-query-and-take-the-file)
- [Shape: see what a collection holds](#shape-see-what-a-collection-holds)
- [History](#history)
- [Users and groups](#users-and-groups)
- [Security and reliability](#security-and-reliability)
- [Reach it from another machine](#reach-it-from-another-machine)
- [Without the browser](#without-the-browser)
- [Troubleshooting](#troubleshooting)
- [Support & Consulting](#support--consulting)
- [Roadmap and open issues](#roadmap-and-open-issues)
- [Contributing and code of conduct](#contributing-and-code-of-conduct)
- [License](#license)

## Install

The host needs `mongosh`, because mongoscoop runs it.

The Releases page has packages for RHEL 8, RHEL 9 and Ubuntu 22.04+ / Debian 12. Newer releases also attach a standalone Linux `amd64` binary.

```bash
# RHEL, Rocky, Alma 9 (use .el8 on RHEL 8)
sudo dnf -y install ./mongoscoop-*-1.el9.x86_64.rpm

# Ubuntu 22.04+ / Debian 12
sudo apt-get install -y ./mongoscoop_*_amd64.deb

sudo systemctl enable --now mongoscoop
```

No `mongosh`? Install `mongodb-mongosh` from MongoDB's repository, or set `mongosh_bin` in `config.json` to its path.

| Path | What |
| --- | --- |
| `/usr/bin/mongoscoop` | the binary |
| `/var/lib/mongoscoop` | config, run history, Excel files (owned by `mongoscoop`) |

### Standalone binary

Download `mongoscoop` from a newer release, make it executable and start it:

```bash
chmod +x ./mongoscoop
./mongoscoop
```

It listens on `http://127.0.0.1:8787` by default. It keeps its config in `~/.config/mongoscoop` on Linux unless `MONGOSCOOP_HOME` is set. On a machine with no desktop, run `./mongoscoop --open=false`. Run `mongoscoop --help` to see all options.

### Docker and containers

The image carries the static `mongoscoop` binary and `mongosh`. The build verifies the pinned `mongosh` tarball SHA-256 for each architecture before unpacking it. Multi-architecture images (`linux/amd64` and `linux/arm64`) are built on release tags and pushed to GHCR, with build provenance, an SBOM and a keyless cosign signature:

```bash
docker run -d --name mongoscoop -p 127.0.0.1:8787:8787 \
  -v mongoscoop-data:/var/lib/mongoscoop \
  -e MONGOSCOOP_TOKEN_FILE=/run/secrets/token \
  --mount type=bind,source=$PWD/token,target=/run/secrets/token,readonly \
  ghcr.io/roaphy/mongoscoop:latest
```

The image seeds its writable config from `/etc/mongoscoop/config.json` on first start. The example at `deploy/container-config.json` listens on `0.0.0.0:8787` inside the container, so publish it on loopback only (`-p 127.0.0.1:8787:8787`) or put it behind an authenticating TLS proxy. For a local build: `docker build -t mongoscoop .`. Verify the signature with `cosign verify ghcr.io/roaphy/mongoscoop:<tag> --certificate-identity-regexp 'https://github.com/Roaphy/mongoscoop/' --certificate-oidc-issuer https://token.actions.githubusercontent.com`. Use Cosign v3.1.7 or later. Releases after 3.2.2 use the Cosign v3 bundle format and OCI 1.1 referrers; older releases through 3.2.2 verify with the same command.

### Kubernetes

`deploy/kubernetes` has a Deployment, Service, ConfigMap, Secret, PVC and kustomization. Both images are pinned by full digest (no mutable tag): the busybox init image and the mongoscoop image. The ConfigMap seeds `/etc/mongoscoop/config.json`; a non-root init container copies it to the writable data folder. The Secret is projected into private files with mode 0600 inside the pod, and the container reads the login and metrics tokens through `MONGOSCOOP_TOKEN_FILE` and `MONGOSCOOP_METRICS_TOKEN_FILE`. Replace the placeholder values in `secret.yaml` first:

Each release attaches `container-image.txt` to the GitHub release with `MONGOSCOOP_VERSION` and `MONGOSCOOP_IMAGE` (the exact multi-arch digest). To update the manifest, replace the `image:` line in `deploy/kubernetes/deployment.yaml` with that `MONGOSCOOP_IMAGE` value; the test suite rejects any mutable tag in `deploy/kubernetes`. Verify the signature with `cosign verify ghcr.io/roaphy/mongoscoop@<digest> --certificate-identity-regexp 'https://github.com/Roaphy/mongoscoop/' --certificate-oidc-issuer https://token.actions.githubusercontent.com`. Use Cosign v3.1.7 or later.

```bash
kubectl apply -k deploy/kubernetes
kubectl port-forward svc/mongoscoop 8787:8787
```

The readiness probe calls `/readyz`, which checks that the data folder exists and is writable before Kubernetes sends traffic to the pod. The liveness probe still calls `/healthz`, which checks `mongosh`, the data folder and the port; a failed liveness probe restarts the pod.

### Host config and secret files

On a host, mongoscoop reads `/etc/mongoscoop/config.json` when it exists (or `MONGOSCOOP_CONFIG` / `--config`). Runtime secrets can be kept in files owned by the service account with mode 0600: set `MONGOSCOOP_TOKEN_FILE` or `MONGOSCOOP_METRICS_TOKEN_FILE` instead of putting the value in the environment or command line. A secret file that other users can read is refused with a clear error. The `secret.key`, `audit.key`, `config.json`, backups and run files are all stored with mode 0600.

## Upgrade

Install the newer package over the old one. The config, accounts, data sources and history stay in `/var/lib/mongoscoop`.

```bash
# RHEL, Rocky, Alma 9 (use .el8 on RHEL 8)
sudo dnf -y upgrade ./mongoscoop-3.2.2-1.el9.x86_64.rpm

# Ubuntu 22.04+ / Debian 12
sudo dpkg -i ./mongoscoop_3.2.2_amd64.deb
sudo apt-get -f install

sudo systemctl restart mongoscoop
mongoscoop --version
```

The example uses release 3.2.2. Use the release number in the file name for your upgrade. On Ubuntu and Debian, `apt-get install` keeps the package that is already there when the version is the same, so it does nothing. `dpkg -i` puts the new file in place, and `apt-get -f install` finishes anything `dpkg` left open.

The restart signs everyone out, because a session lives in memory. Nothing else is needed: the page and the API come from the binary, so the next reload shows the new version.

Check the package as well:

```bash
rpm -q mongoscoop                 # RHEL, Rocky, Alma
dpkg -s mongoscoop | head -n 3    # Ubuntu, Debian
```

To go back, install the older package file the same way. Keep the older file before you upgrade.

## Verify a release

The release workflow builds the standalone binary and the packages in GitHub Actions. Each release file from that workflow gets a signed build provenance attestation. With the GitHub CLI (`gh`), check that a file came from this repository's release workflow:

```bash
gh attestation verify ./mongoscoop --repo Roaphy/mongoscoop
gh attestation verify ./mongoscoop-3.2.2-1.el9.x86_64.rpm --repo Roaphy/mongoscoop
gh attestation verify ./mongoscoop_3.2.2_amd64.deb --repo Roaphy/mongoscoop
```

Use the file names that you downloaded. Each release file also has a keyless cosign signature bundle (`<file>.bundle`) from the same workflow. Use Cosign v3.1.7 or later to verify it. Releases after 3.2.2 use the new protobuf bundle format; bundles from older releases through 3.2.2 use the legacy format and verify with the same command. With Cosign v2.6.6, add `--new-bundle-format` to verify a new bundle, and add `--experimental-oci11` too for an image. For example:

```bash
cosign verify-blob ./mongoscoop --bundle ./mongoscoop.bundle \
  --certificate-identity-regexp 'https://github.com/Roaphy/mongoscoop/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

The check shows where and how the file was built. It does not prove that the file has no bugs. See [SECURITY.md](SECURITY.md) for details.

## First sign-in

Open `http://127.0.0.1:8787` and sign in as `admin` / `admin`. It asks for a new password and serves nothing else until you set one. A new password needs 12 characters or more, with a letter and a digit or a symbol.

Forgot it?

```bash
sudo -u mongoscoop /usr/bin/mongoscoop passwd --config /var/lib/mongoscoop/config.json
sudo systemctl restart mongoscoop
```

## Add a data source

An administrator adds it under **Data sources** → **New data source**: fill in *Name*, *Host*, *Port*, *Database*, *Auth database*, *User* and *Password*, or switch to **Connection string** and paste the whole thing:

```text
mongodb://reporting:a-long-password-here@db.internal:27017/sales?authSource=admin
```

Replica sets, `mongodb+srv://` and TLS options pass through untouched. A source saved as one string still shows its server, database and login in the table: they are read out of the string.

**Test** runs the values, **Databases** lists what they reach, and **Save** keeps them. A saved password is reused when the box is left empty. The **Groups** tick boxes say who may use the source. If you untick every box, only administrators can use it. Administrators see every data source anyway.

Use a read-only MongoDB login. The tool stops writes itself, and a login that cannot write at all is stronger still:

```javascript
// mongosh "mongodb://admin:PASSWORD@127.0.0.1:27017/admin?authSource=admin"
db.getSiblingDB("admin").createUser({
  user: "reporting",
  pwd: "a-long-password-here",
  roles: [
    { role: "read", db: "sales" },          // what it may export
    { role: "clusterMonitor", db: "admin" } // lists names for Databases
  ]
})
```

Use `readAnyDatabase` instead of `read` to cover every database. Never give it `readWrite`, `dbAdmin` or `root`. The user lives in `admin`, so the connection needs `authSource=admin`.

### SSH jump host

Under **SSH jump host (optional)** in the data source form, set the bastion host, port (default 22), user and authentication: a password, or a private key path with an optional passphrase. Host-key verification is always required: set a `known_hosts` file, a pinned `SHA256:...` fingerprint, or both. Skipping host-key verification is not an option. An unknown or changed host key fails with the jump host name and the received fingerprint.

SSH needs `mongosh` 1.1.8 or newer. `mongodb+srv://` connection strings are not supported with SSH; use `mongodb://` with the database host and port. The private key file must not be readable by group or other accounts (`chmod 600`).

For an SSH data source, mongoscoop opens a fresh loopback-only SOCKS5 proxy for each operation through an SSH `direct-tcpip` channel and passes `proxyHost`, `proxyPort` and per-tunnel proxy credentials to `mongosh`. The original database host name stays in the connection string, so MongoDB TLS SNI and certificate hostname checks still use it. Every operation (Test, Databases, runs, Shape and previews, scheduled runs and `mongoscoop run`) uses the tunnel; there is no direct fallback. TLS downgrade options such as `tlsAllowInvalidHostnames` are never added. The SSH password, key passphrase and proxy credentials are sealed in `config.json` and never sent back to the browser, written to logs or audit details, or placed in process arguments. The proxy listener and its SSH channels close when the operation ends, fails, is cancelled or times out.

## Run a query and take the file

Paste normal `mongosh` code in **Export** → **Script**. One function is added: `emit(rows)` is what becomes the file. A query on its own exports nothing, and `print()` goes to **Script output**.

```javascript
const rows = db.getCollection("orders")
  .find({ status: "paid" }, { _id: 0, customer: 1, total: 1 })
  .limit(5000)
  .toArray();

emit(rows);
```

A cursor works too (`emit(db.orders.find({}))`), and `emitRow({...})` hands over one row at a time. Without `emit()`, a printed JSON array becomes the rows. Printed lines of comma-separated values get a cell per value, and the first line gives the column names of the preview and of the file.

The box above **Run and make the file** picks the file type: **Excel file (.xlsx)**, which is the default, or **CSV file (.csv)**. The run shows the first 200 rows; the **Download** button gives all of them in the chosen format. Nested documents become dotted columns (`customer.name`), `ObjectId` is hex, dates are ISO 8601 UTC, and arrays stay JSON in one cell.

An Excel file keeps the type of every cell: a code like `007` stays `007`, and a whole number of more than 15 digits, like `13200001620261100021`, keeps every digit instead of `1.32E+19`. A search in Excel finds the value itself, and a plain amount stays a number that a sum can use. A CSV file holds plain text only, for another tool.

A run belongs to the server, not to the open page. Closing the page, or an idle sign-out, does not stop it: the query finishes, the file is saved, and the run is in **History** at the next sign-in. Only the time limit, a server shutdown, or **Cancel run** stops it. The owner or an administrator can cancel a queued or running job; a cancelled run leaves no record and no file, and the Activity log records the cancel.

Jobs wait in a bounded queue when every worker is busy. **Settings** → **Jobs and queue** sets the workers, the queue limit, the queue wait seconds, the run timeout, retries and the most jobs one account may hold. The wait limit starts when a job is queued; the run time limit starts when it begins to run. A full queue answers with `Retry-After` and a clear message instead of blocking forever. **Schedule run** in the Export card queues the script for a later date and time; the schedule is in **History** and on the administrator **Dashboard**, and it can be cancelled before it runs. The administrator **Dashboard** also shows the workers in use, the queue, job counters, and the jobs of every account.

The page starts a run as an async job and shows queue position and progress: queued, running the script, building the file, then saving it. `POST /api/run` with `"async": true` returns `202` and a job id at once; `GET /api/jobs/<id>` gives the job state and, when finished, the same result as a normal run. Without `async`, the request waits for the finished answer as before.

Every run uses **Run timeout seconds** from **Settings** → **Jobs and queue** (default 300). The page shows how many seconds remain while a long run is active. An administrator can override the timeout for one API run with `"timeout_seconds"` on `POST /api/run`, up to **Max run timeout seconds** (default and maximum 3600); a standard user cannot set it. Automatic retries are a server rule: **Retry transient failures** in Settings (on by default) lets a run retry up to 3 times after a transient network error, HTTP 429 rate limit, 5xx answer or retryable MongoDB error, with exponential backoff and jitter; the run log shows each retry and `app_retry_attempts_total` counts them. A rate limit's `Retry-After` value is respected. Tick **Disable automatic retries** on a data source to turn retries off there, or let an administrator pass `"retry": false` on `POST /api/run` for one run.

Exports are written atomically through a temporary file and rename. Before a save, mongoscoop checks free disk space against the estimated file size and refuses with a clear message when space is too low. A failed run leaves no partial file, interrupted runs are marked failed on startup, orphaned temporary files older than an hour are cleaned, and **History** shows the failure reason next to the run.

### Streaming exports

The bounded streaming path is switched by `"exports": {"streaming": true}` in `config.json`. It is **off by default** in the first release while the 1,000,000-row, under-512-MB-RSS benchmark is recorded on the target VM. Setting `exports.streaming` back to `false` is the kill switch that returns to the existing in-memory path.

With streaming on, mongosh is still the only execution engine, but the prelude sends rows to the runner in newline-delimited batches through a bounded channel instead of building the `__mcsv_rows` array and the full stdout buffer. The server writes rows as they arrive to a private `0600` canonical `.rows.jsonl` file (a `{"version":2}` marker line, then one JSON row per line), enforces `max_rows` while rows arrive and stops mongosh as soon as the limit is exceeded, and builds CSV or XLSX from that file with a streaming writer. Old runs saved as `.rows.json` stay readable and can still be rebuilt with a new column layout, and streaming rebuilds also read the new file without loading all rows.

To keep a query small and fast on the server, filter and page with a cursor: use `db.orders.find({status: "paid"}).limit(50000)` or `.batchSize(1000)`, call `emit(db.orders.find({}))` (it iterates the cursor instead of calling `.toArray()`), or loop with `forEach` and `emitRow(doc)`. Avoid `find({}).toArray()` for large collections. The default row limit stays 1,000,000 and the page preview stays at its configured size; a row over the limit returns `400` with guidance to add a filter or ask the administrator to raise the limit.

## Shape: see what a collection holds

MongoDB has no schema to read, so a person who knows tables opens a collection and finds nothing to look at. The **Shape** card on the Export page reads one collection and writes the definition for you: the objects, the fields, the types, the values, and a search built from them.

![The Shape card after Read shape: the diagram of orders, customer and lines, the definition in mongosh style, the field list with example values, a search by value, and the query it writes for Use in Export](docs/mongoscoop-shape.png)

1. Pick the database and the collection, then press **Read shape**.
2. You get the **diagram**, the **definition** in mongosh style with **Copy**, and the **fields** table with example values. One click on a row puts that field into the search.
3. The search offers only what the collection holds. **Use in Export** puts the query into the Script box, where it can be read, changed, saved and shared like any other script.

### How it builds the shape

- **Sample.** It first asks MongoDB for `estimatedDocumentCount()`. If the collection fits in the sample size, it reads every document. If the collection is larger, it takes a random sample with the `$sample` aggregation. The page asks for 1,000 documents; the server caps the size at 5,000. If the count is 0 or cannot be read, it reads nothing and shows an empty definition.
- **Walk.** It walks every document up to five levels deep. Nested fields get dotted paths (`customer.name`); array items use the dotted path too (`lines.sku`), with no `[]`. For a list, it reads only the first 20 items to find the item type and to walk nested objects.
- **Counts.** For each path, it records how often the path was seen, its type counts, nulls, empty strings or lists, distinct values (it stops counting after it passes 20), and a few example values. Values are cut to 40 characters. Dates are kept as ISO 8601 UTC. A field name that matches `pass`, `secret`, `token`, `apikey` or `api_key` (case does not matter) keeps no value and no example.
- **Types.** It maps values to `text`, `number`, `boolean`, `date`, `timestamp`, `id` (`ObjectId`), `binary`, `list`, `object` or `null`. BSON `Decimal128`, `Long`, `Int32` and `Double` count as `number`. A list is shown as `array of <type>`, such as `array of text` or `array of object`, from the most common type of its first 20 items.
- **Main type and mixed fields.** The most common non-null type is the type shown. If a second type appears in at least 10% of the values seen, the type becomes `main or second` and the note says `two types in the sample`.
- **Filled label.** The filled percent is `seen / sampled * 100`, rounded. A path gets `always` at 100% or more, `usually` at 80% or more, and `sometimes` below 80%. A path inside a list can be over 100%, because one document can hold several values. A path with no non-null value gets type `null` and label `never filled`.
- **Choices.** A text field with 1 to 20 different values becomes `choice(N)`. The search shows these values in a menu. The note shows up to the first three values, with `…` when more exist.
- **Other notes.** `_id` gets the note `key`. A field with nulls gets `null in N documents` when it has no other note. The fields table shows the first three sample values (dates cut to their day) when a field has no other note.
- **Shapes.** To count shapes, it groups sampled documents by their top-level field names. When the sample has more than one shape, the definition says how many it found and lists the fields of all of them.

### How it formats the result

- **Fields table.** Fields are ordered `_id` first, then by path in A-to-Z order. The table shows the path, type, filled label, and note or example values. An object row is not clickable, because its fields are the values to search.
- **Diagram.** It makes one box for the collection and one box for each object or list of objects. A box is named `collection.path`, with `[]` removed. Its parent is the closest parent object or list of objects in the path, or the collection if there is none. The collection box comes first, then the other boxes in field order.
- **Definition.** The header names `-- database.collection` and says how many documents were read and when. When the sample has more than one shape, it also says how many shapes were found. An empty collection or an empty field list gets a short comment. Then it writes one block per box, with the collection first. Each row has four columns: path, type, filled label and note. Column widths follow the widest value, so the text lines up. An object is listed in its parent block and gets its own block for the fields it holds. Fields inside a list are listed in the list's box.

### How the search works

- **Field rows.** Click a field row and the card adds a condition. Each condition has a field, an operator and a value. A field with choices shows the sampled values in a menu.
- **Operators by type.**
  - **Text:** `is`, `is not`, `contains`, `starts with`, `is empty`.
  - **Choice:** `is`, `is not`.
  - **Number:** `is`, `greater than`, `less than`, `is not`.
  - **Date:** `on`, `after`, `before`.
  - **Boolean:** `is true`, `is false`.
  - **List:** `contains`.
- **Query values.** Text `contains` and `starts with` escape regex characters and build a case-insensitive `$regex` (`$options: "i"`). `starts with` adds `^`. `is not` uses `$ne`. `is empty` uses `{ $in: [null, ""] }`. A list `contains` sends the typed text as a plain string, so MongoDB matches an array that holds that exact string element. Numbers become number values, with `$gt` or `$lt` where needed. Boolean conditions produce `true` or `false`.
- **Dates.** A date value is treated as a UTC day. `on` matches from 00:00 UTC on that day up to (but not including) 00:00 UTC on the next day, using `$gte` and `$lt`. `after` uses `$gte` at 00:00 UTC on that day, and `before` uses `$lt` at 00:00 UTC on that day.
- **Combine and sort.** One condition makes a flat query object. Two or more conditions go under `$and` or `$or`, chosen in the card. A condition with an empty value is skipped unless it uses `is empty` or `is not`. The optional sort uses a shape field with direction `1` (A to Z, small to big) or `-1` (Z to A, big to small).
- **Generated script.** **Use in Export** writes a normal mongosh script into the Script box. The script names the database with `db.getSiblingDB(...)`, calls `find(query, { _id: 0 })`, adds `.sort(...)` when you chose an order, adds `.limit(N)` only when you chose a row limit (all rows by default), then `.toArray()` and `emit(rows)`. It sets the script name to `<collection> — search`. It is not saved until you save it.

It only reads. The shape script uses count, find and `$sample`, and it never writes. It uses the same job queue as an export, so it waits for a free worker and can be cancelled like a run. It uses no model and no outside service. It is a sample: a rare field can be absent from one read, so press **Read shape** again for another.

## History

**History** keeps the last 25 runs, each with its own **Delete**. **Delete empty runs** and **Clear history** both ask first. Every run has a **Download** button for its Excel or CSV file, and History shows its column count and duration. An administrator sees every account's runs. A **Delete** there removes the run, and its file, for its owner too.

## Users and groups

An administrator adds an account under **Users** → **New user**: a name, a first password, the type (administrator or standard user) and the groups. The person changes that password at the next sign-in.

A group is what a data source, a script and a run are shared with. An account can be in more than one group. **Groups** on the same page renames or deletes them. A standard user sees only the data sources and scripts given to their groups.

The **Active** tick box turns an account off without deleting it. **Unlock now** releases an account that too many wrong passwords locked. **Export CSV** takes the list as a file, with no password in it.

## Security and reliability

mongoscoop is open source. Its security comes from clean boundaries, role-based accounts and groups, session and TLS handling, a bounded read-only script guard with a read-only MongoDB login behind it, sealed secrets and private file modes, browser security headers, and the HMAC audit chain. It does not depend on hidden or obfuscated code. Report problems privately through [SECURITY.md](SECURITY.md#reporting-a-vulnerability).

**Backups and config recovery.** **Backup** can write a plain `.json` copy or, with a passphrase, an encrypted `.json.enc` file (AES-256-GCM, PBKDF2-HMAC-SHA256 with 210,000 iterations); restoring an encrypted backup asks for the same passphrase. If `config.json` is corrupted on startup, mongoscoop keeps the broken file as `config.json.broken`, restores the newest readable backup automatically and records the recovery in the activity log; startup stops with a clear error when no backup is readable.

**Audit chain and forwarding.** Activity log entries carry a sequence number, target and an HMAC-SHA256 chain (`prev_hash`, `hash`) keyed by `audit.key` (mode 0600, not copied into backups). Pruning and clearing write a signed checkpoint, and the newest hash is anchored in `audit.head.json`. Verify offline with `mongoscoop audit verify --file /var/lib/mongoscoop/audit.json` (the matching `audit.key`, checkpoint and head are read beside it), or `mongoscoop audit verify --config /path/to/config.json`. Administrators can optionally forward redacted JSON events to syslog (UDP, TCP or TLS) or an HTTPS webhook with an optional HMAC signature; forwarding is off by default and never blocks the local log.

**Diagnostics.** Startup runs pre-flight checks: `mongosh` must be present and report a supported version, the data folder must be writable, and a port conflict names the process that holds the port. **Settings → Diagnostics** and `/healthz` show the check results.

The full details are in [SECURITY.md](SECURITY.md). GitHub shows it on the Security tab.

- [Reporting a vulnerability](SECURITY.md#reporting-a-vulnerability)
- [Supported versions](SECURITY.md#supported-versions)
- [Security and support boundary](SECURITY.md#security-and-support-boundary)
- [Design stance](SECURITY.md#design-stance)
- [Read-only data path](SECURITY.md#read-only-data-path)
- [Passwords and secrets](SECURITY.md#passwords-and-secrets)
- [Sign-in and sessions](SECURITY.md#sign-in-and-sessions)
- [Request checks](SECURITY.md#request-checks)
- [Browser rules](SECURITY.md#browser-rules)
- [Operations endpoints and metrics](SECURITY.md#operations-endpoints-and-metrics)
- [Safe exports and result files](SECURITY.md#safe-exports-and-result-files)
- [Activity log](SECURITY.md#activity-log)
- [Config durability, backup and restore](SECURITY.md#config-durability-backup-and-restore)
- [Audit chain, verify and forwarding](SECURITY.md#audit-chain-verify-and-forwarding)
- [Automated checks](SECURITY.md#automated-checks)
- [Repository and dependency controls](SECURITY.md#repository-and-dependency-controls)
- [Deployment and compliance](SECURITY.md#deployment-and-compliance)

## Reach it from another machine

It listens on `127.0.0.1:8787` by default. Three steps:

1. Set the password (see above). Until then the login is `admin` / `admin`, and the page refuses to open an address other machines can reach.
2. Point `bind` at the network in `/var/lib/mongoscoop/config.json`:

   ```bash
   sudo sed -i 's/"bind": *"[^"]*"/"bind": "0.0.0.0"/' /var/lib/mongoscoop/config.json
   ```

   Is there no `"bind"` line in the file? Restart once and the service writes it into an older config, or add `"bind": "0.0.0.0",` by hand next to `"port"`.

3. Restart and check it:

   ```bash
   sudo systemctl restart mongoscoop
   ss -tunlp | grep 8787     # want *:8787, not 127.0.0.1:8787
   ```

`--bind` and `--port` on the command line still win over the file. If a firewall is running, open the port:

```bash
sudo firewall-cmd --add-port=8787/tcp --permanent && sudo firewall-cmd --reload
```

### Built-in HTTPS

The page can end TLS itself. Put a PEM certificate chain and its private key on the machine, readable only by the mongoscoop service account, and set both paths in `/var/lib/mongoscoop/config.json`:

```json
{
  "bind": "0.0.0.0",
  "port": 8787,
  "tls_cert": "/etc/mongoscoop/tls/fullchain.pem",
  "tls_key": "/etc/mongoscoop/tls/privkey.pem"
}
```

When both paths are set, the UI serves HTTPS directly and prints an `https://` address; no proxy is needed. `mongoscoop gui --tls` requires both paths and stops with a clear error when either is missing. One path without the other also stops startup. Restart the service and check it:

```bash
sudo systemctl restart mongoscoop
curl -I https://127.0.0.1:8787/
```

Use `--bind 127.0.0.1` when a proxy on the same machine ends TLS instead. Protect the private key with mode `0600`, owned by the account that runs mongoscoop.

### Behind a reverse proxy

Keep `bind` on `127.0.0.1` and let a proxy end TLS with automatic Let's Encrypt certificates. For example, Caddy:

```
example.com {
    reverse_proxy 127.0.0.1:8787 {
        header_up X-Forwarded-Proto {scheme}
    }
}
```

Caddy gets and renews the certificate for `example.com` by itself and forwards `X-Forwarded-Proto: https`. The page trusts that header only when the connection comes from this machine, so the sign-in cookie turns `Secure`; a header sent from another address is ignored. With Traefik, route the host to `http://127.0.0.1:8787` with a Let's Encrypt certificate resolver and keep the same loopback upstream.

The operations listener stays on loopback; do not publish it through the same proxy. Reach the page only behind an administrator proxy or on a private, authenticated network, and never as an unauthenticated public route.

## Without the browser

```bash
mongoscoop run --connection Reporting --script extract.js --out data.csv
mongoscoop run --connection Reporting --code 'emit(db.orders.find({}).limit(10).toArray());'
```

Without `--out` the CSV goes to stdout and the row count to stderr. Add `--excel=false` to leave out the UTF-8 BOM. The command uses the same read-only guard as the browser.

## Health, readiness and metrics

The server opens a second, loopback-only operations listener at `127.0.0.1:9091` beside the page. It is not mounted on the UI port. `/healthz`, `/readyz` and `/metrics` answer only on this listener; the UI port answers 404 for them.

- `GET /healthz` is the unauthenticated liveness check. It answers 200 with `ok`, the detected `mongosh` version, the data-folder status and the listening port. It answers 503 with the failing check when `mongosh` or the data folder is no longer usable. Use it only from loopback or a pod-local probe.
- `GET /readyz` answers 200 `ready` when the data folder is available and writable. Otherwise it answers 503 `not ready: ...` without exposing a path or secret.
- `GET /metrics` returns Prometheus text format only when the request sends `Authorization: Bearer <token>`. Set the token with `MONGOSCOOP_METRICS_TOKEN` (preferred) or `--metrics-token`. If no token is set, every `/metrics` request gets 401. The page sign-in cookie is never accepted for metrics.

Metrics exposed:

- `app_export_runs_total`: export runs that started execution.
- `app_export_duration_seconds`: histogram of export run duration in seconds.
- `app_export_rows_total`: rows saved by finished runs.
- `app_retry_attempts_total`: retry attempts after transient failures.
- `app_active_jobs`: jobs queued or running now.

```bash
curl -H "Authorization: Bearer $MONGOSCOOP_METRICS_TOKEN" http://127.0.0.1:9091/metrics
```

Change the operations address with `"ops_addr"` in `config.json`, `--ops-addr`, or `MONGOSCOOP_OPS_ADDR`. `--ops-addr` and `MONGOSCOOP_OPS_ADDR` win over the config value, and the config value wins over the default. A public or non-loopback address is refused at startup.

Keep both the UI and `/metrics` off public routes. Put the UI behind an administrator proxy (with TLS and authentication) when remote users need it. Scrape `/metrics` from loopback, a pod-local sidecar or an authenticated administrator proxy; in Kubernetes, use a NetworkPolicy so only the monitoring system can reach the operations port. See [SECURITY.md](SECURITY.md#operations-endpoints-and-metrics).

## Troubleshooting

| Symptom | Fix |
| --- | --- |
| `preflight check failed: mongosh was not found` or `mongosh is not installed or not on PATH` | Startup stops before the page opens. Run `sudo -u mongoscoop mongosh --version`. If that fails, install `mongodb-mongosh` or set `mongosh_bin` to its path in the config. **Settings → Diagnostics** and `/healthz` show the version and data-folder status. |
| `port is in use by ...` | Another process holds the UI port; the message names the process and PID. Stop it or pick another port with `--port` or `port` in the config. |
| `not enough free disk space to save this export` | Free space in the data folder, or make the result smaller with a filter or row limit. The failed run is in **History** with this reason. |
| `Authentication failed` | `authSource` must be where the user was created (often `admin`). Check the user name and password. |
| `This data source is read only` | mongoscoop blocks writes. Change the script to a read query. Writing is not supported. |
| `not authorized ... to execute command` | The MongoDB login lacks the right for that database or command. Check its roles. |
| `mongosh did not finish before the time limit` | Check the host, port and network, narrow the query, or raise **Run timeout seconds** in Settings. |
| `you already have a job queued or running` | Wait for your current job to finish, or press **Cancel run**. |
| `the job queue is full` or `the job waited too long in the queue` | Wait a moment and run again, or raise **Queue limit** and **Queue wait seconds** in Settings. |
| `The run was cancelled` | Press **Run and make the file** again, or make the script smaller if it takes too long. |
| `refusing to listen on ... default admin / admin login` | Set the admin password first with `mongoscoop passwd`, or start with `--token` or `MONGOSCOOP_TOKEN`. |
| `the operations listener must use a loopback address` | Set `ops_addr` (or `--ops-addr` / `MONGOSCOOP_OPS_ADDR`) to `127.0.0.1:9091` or `[::1]:9091`. |
| `Connection refused`, `No such host` or `Server selection timed out` | Check the host, port and network path. Make sure the MongoDB server is running and accepts connections from this machine (check its `bindIp` and firewall). |
| `SSL`, `TLS` or `certificate` error | Enable TLS with the right connection option (`tls=true` or `ssl=true`), use the host name in the server certificate, and set `tlsCAFile` for a private CA. Do not turn off certificate checks. |
| `cannot load TLS certificate and key` or `TLS needs both tls_cert and tls_key` | Set both `tls_cert` and `tls_key` in `config.json` to valid PEM files that the mongoscoop service account can read, then restart. |
| The page does not load | Run `journalctl -u mongoscoop -n 30 --no-pager` and check `bind` and `port`. |

When a run or a connection test fails, the page shows a short title and a "what to do" line. Open **Technical details** under the message to see the raw error. Failed runs and failed connection tests keep the raw error in the Activity log. Saving a data source tests the connection first; a save is refused when the host, login, TLS or network check fails.

## Support & Consulting

Need help to run mongoscoop in your company? Email **ahmedhabeeb556@gmail.com** with the subject **[MongoScoop Support]** for installation and upgrades, Kubernetes deployment and TLS hardening, scoped custom integrations around the current export and API surfaces, or an SLA/support agreement.

Paid consulting and SLA work is agreed in writing before work starts. Community bug reports and feature requests belong in [GitHub Issues](https://github.com/Roaphy/mongoscoop/issues); they are public and best effort. Security problems must follow [SECURITY.md](SECURITY.md#reporting-a-vulnerability), not public issues or the support email. Do not send passwords, tokens, private keys, connection strings, customer data or live exploit payloads by email or in an issue.

## Roadmap and open issues

Work is tracked in GitHub Issues and grouped into milestone waves. The open issues as of 2026-12-25 are listed below. They are not part of release 3.2.2. Search existing issues before opening a new one; see [CONTRIBUTING.md](CONTRIBUTING.md) for the deduplication rule.

| Wave | Open issues |
| --- | --- |
| Phase 2: Automation and integrations | [#16 JSON and JSON Lines export format](https://github.com/Roaphy/mongoscoop/issues/16); [#18 email delivery of exports](https://github.com/Roaphy/mongoscoop/issues/18); [#19 REST API with tokens for automation](https://github.com/Roaphy/mongoscoop/issues/19) |
| Phase 3: Enterprise and compliance | [#21 LDAP and Active Directory sign-in](https://github.com/Roaphy/mongoscoop/issues/21); [#23 SSO with OIDC sign-in](https://github.com/Roaphy/mongoscoop/issues/23); [#24 data masking and PII redaction](https://github.com/Roaphy/mongoscoop/issues/24) |
| Phase 4: Differentiators | [#25 export to cloud storage (S3)](https://github.com/Roaphy/mongoscoop/issues/25); [#28 script versioning and history](https://github.com/Roaphy/mongoscoop/issues/28) |

Phase 1: Production readiness has no open issues. Closed issues are already handled or rejected in the tracker; do not describe them as pending work.

## Contributing and code of conduct

Bug reports, documentation fixes and pull requests are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) for the pull request workflow, DCO and attribution expectations, issue deduplication and ownership rules. Participation is covered by [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).

## License

Apache License 2.0 © 2026 Roaphy — see [LICENSE](LICENSE) and [NOTICE](NOTICE).

Releases published before the license change (`v3.2.2` and earlier) remain available under the MIT License. The MIT license text stays in the history of those releases; it is not replaced retroactively.
