# mongoscoop

*scoop the data out, hand it over.*

[![packages](https://github.com/Roaphy/mongoscoop/actions/workflows/packages.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/packages.yml)
[![latest release](https://img.shields.io/github/v/release/Roaphy/mongoscoop?display_name=tag&sort=semver)](https://github.com/Roaphy/mongoscoop/releases/latest)
[![tests](https://github.com/Roaphy/mongoscoop/actions/workflows/tests.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/tests.yml)
[![CodeQL](https://github.com/Roaphy/mongoscoop/actions/workflows/codeql.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/codeql.yml)
[![OSV-Scanner](https://github.com/Roaphy/mongoscoop/actions/workflows/osv-scanner.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/osv-scanner.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/Roaphy/mongoscoop/badge)](https://scorecard.dev/viewer/?uri=github.com/Roaphy/mongoscoop)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

Export MongoDB query results to an Excel file from a browser page instead of a shell: pick a saved data source, run a `mongosh` script, and download the rows as an `.xlsx` file. One static Go binary: no Node, no driver, no Python.

https://github.com/user-attachments/assets/2d2ea0a4-4fb0-4f45-8bbf-cbfb8d85cbe8

*A 32-second tour of the page: pick a data source, read the shape of one collection, build a search by clicking, make the Excel file, then view the history.*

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
- [Licence](#licence)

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

## Upgrade

Install the newer package over the old one. The config, accounts, data sources and history stay in `/var/lib/mongoscoop`.

```bash
# RHEL, Rocky, Alma 9 (use .el8 on RHEL 8)
sudo dnf -y upgrade ./mongoscoop-3.1.3-1.el9.x86_64.rpm

# Ubuntu 22.04+ / Debian 12
sudo dpkg -i ./mongoscoop_3.1.3_amd64.deb
sudo apt-get -f install

sudo systemctl restart mongoscoop
mongoscoop --version
```

The example uses release 3.1.3. Use the release number in the file name for your upgrade. On Ubuntu and Debian, `apt-get install` keeps the package that is already there when the version is the same, so it does nothing. `dpkg -i` puts the new file in place, and `apt-get -f install` finishes anything `dpkg` left open.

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
gh attestation verify ./mongoscoop-3.1.3-1.el9.x86_64.rpm --repo Roaphy/mongoscoop
gh attestation verify ./mongoscoop_3.1.3_amd64.deb --repo Roaphy/mongoscoop
```

Use the file names that you downloaded. The check shows where and how the file was built. It does not prove that the file has no bugs. See [SECURITY.md](SECURITY.md) for details.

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

The box above **Run and make the file** picks the file type: **Excel file (.xlsx)**, which is the default, or **CSV file (.csv)**. The run shows the first 200 rows; **Download the file** has all of them. Nested documents become dotted columns (`customer.name`), `ObjectId` is hex, dates are ISO 8601 UTC, and arrays stay JSON in one cell.

An Excel file keeps the type of every cell: a code like `007` stays `007`, and a whole number of more than 15 digits, like `13200001620261100021`, keeps every digit instead of `1.32E+19`. A search in Excel finds the value itself, and a plain amount stays a number that a sum can use. A CSV file holds plain text only, for another tool.

A run belongs to the server, not to the open page. Closing the page, or an idle sign-out, does not stop it: the query finishes, the file is saved, and the run is in **History** at the next sign-in. Only the time limit stops it.

## Shape: see what a collection holds

MongoDB has no schema to read, so a person who knows tables opens a collection and finds nothing to look at. The **Shape** card on the Export page reads one collection and writes the definition for you: the objects, the fields, the types, the values, and a search built from them.

![The Shape card after Read shape: the diagram of orders, customer and lines, the definition in mongosh style, the field list with example values, a search by value, and the query it writes for Use in Export](docs/mongoscoop-shape.png)

1. Pick the database and the collection, then press **Read shape**.
2. It samples up to 1,000 documents (5,000 at most) and walks every path five levels deep, so `customer.name` and `lines[].sku` are found too.
3. You get the **diagram**, the **definition** in mongosh style with **Copy**, and the **fields** table with example values. One click on a row puts that field into the search.
4. The search offers only what the collection holds: `is`, `contains`, `starts with` and `is not` for text, `greater than` and `less than` for a number, `on`, `after` and `before` for a date, and a menu for a field with few values.
5. **Use in Export** puts the query into the Script box, where it can be read, changed, saved and shared like any other script.

It only reads, it uses no model and no outside service, and it keeps no value of a field whose name looks like a password, a secret, a token or an API key. It is a sample: a rare field can be absent from one read, so press **Read shape** again for another.

## History

**History** keeps the last 25 runs, each with its own **Delete**. **Delete empty runs** and **Clear history** both ask first. Every run is marked **Excel** or **CSV**, and its file downloads with one click. An administrator sees every account's runs. A **Delete** there removes the run, and its file, for its owner too.

## Users and groups

An administrator adds an account under **Users** → **New user**: a name, a first password, the type (administrator or standard user) and the groups. The person changes that password at the next sign-in.

A group is what a data source, a script and a run are shared with. An account can be in more than one group. **Groups** on the same page renames or deletes them. A standard user sees only the data sources and scripts given to their groups.

The **Active** tick box turns an account off without deleting it. **Unlock now** releases an account that too many wrong passwords locked. **Export CSV** takes the list as a file, with no password in it.

## Security and reliability

The full list is in [SECURITY.md](SECURITY.md), which GitHub shows on the Security tab. In short:

- **Read only.** A guard stops every write before it reaches MongoDB. A read-only MongoDB login is a second wall.
- **Secrets stay hidden.** Login passwords are hashed. Data source passwords are sealed in `config.json` with `secret.key`. They never show in the process list or the log.
- **Hard sign-in.** 12 characters minimum, a lock after too many tries, one session per account, and an idle sign-out.
- **Strict browser rules.** The page refuses cross-site requests, framing, inline script and outside files. API calls accept JSON only. Panel files need a sign-in.
- **Safe files.** CSV and Excel cells cannot start a formula. The config is saved in one step. A restore checks the backup first, keeps a copy of the current config, and ends all sessions.
- **Tested.** Unit, handler, live and end-to-end tests run in CI. A fuzz test checks the CSV cell guard. `test/security.sh` names 38 security tests and fails if one is removed.
- **Scanned and protected.** CI runs `govulncheck`, CodeQL, OSV-Scanner and OpenSSF Scorecard. Dependabot, secret scanning and push protection are on. The `Protect main` ruleset blocks deletion and force push, and it requires 8 status checks.
- **Release checks.** Release files are built in CI and get a signed build provenance attestation (see [Verify a release](#verify-a-release)). All actions in the workflows are pinned to full commit SHAs. Top-level workflow permissions are read-only, and each job gets only the extra permissions it needs.
- **Standards are a design goal.** The code follows practices aligned with OWASP ASVS guidance and ISO/IEC 25010 principles. This is not a certification, a formal audit or legal compliance with any standard.
- **Compliance depends on your setup.** Your infrastructure, deployment configuration and governance decide whether you meet a standard or regulation.
- **Report a security problem privately.** Use [GitHub private vulnerability reporting](https://github.com/Roaphy/mongoscoop/security/advisories/new). The maintainer aims to answer within 7 days and to agree on a disclosure date within 30 days.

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

The page has no TLS of its own. Keep it on loopback, or put it behind a reverse proxy that ends TLS. Behind a proxy on the same machine the sign-in cookie turns `Secure` by itself.

## Without the browser

```bash
mongoscoop run --connection Reporting --script extract.js --out data.csv
mongoscoop run --connection Reporting --code 'emit(db.orders.find({}).limit(10).toArray());'
```

Without `--out` the CSV goes to stdout and the row count to stderr. Add `--excel=false` to leave out the UTF-8 BOM. The command uses the same read-only guard as the browser.

## Troubleshooting

| Symptom | Fix |
| --- | --- |
| `mongosh is not installed` | `sudo -u mongoscoop mongosh --version`, or set `mongosh_bin` |
| `Authentication failed` | `authSource` must be where the user was created (`admin`) |
| `not authorized ... to execute command` | the login is read-only and the script tried a write |
| Killed at the time limit | narrow the query or raise `timeout_seconds` |
| The CSV has only a header | no rows exported; check **Script output** and use `emit()` |
| The page does not load | `journalctl -u mongoscoop -n 30 --no-pager`, check `bind` and `port` |

## Licence

MIT © 2026 Roaphy — see [LICENSE](LICENSE).
