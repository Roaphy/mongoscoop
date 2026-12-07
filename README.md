# mongoscoop

*scoop the data out, hand it over.*

[![packages](https://github.com/Roaphy/mongoscoop/actions/workflows/packages.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/packages.yml)
[![latest release](https://img.shields.io/github/v/release/Roaphy/mongoscoop?display_name=tag&sort=semver)](https://github.com/Roaphy/mongoscoop/releases/latest)

Export MongoDB query results to CSV from a browser page instead of a shell: pick
a saved connection, run a `mongosh` script, download the rows as a CSV. One
static Go binary — no Node, no driver, no Python.

![The page after a run: a saved connection, the mongosh script, and 50 exported rows with the Download CSV button](docs/mongoscoop-run.png)

Installed once on the database host with one command; after that everything —
connections, scripts, CSVs — happens in the browser, and the command line is
optional.

Works with any database `mongosh` can reach: MongoDB 4.4 and newer, standalone
or replica set, including Atlas (`mongodb+srv://`). Every release is built and
smoke-installed on RHEL 8, RHEL 9 and Ubuntu 22.04 in CI.

## Why not `mongoexport`?

`mongoexport` needs a `--fields` list for every export and the filter retyped
for every run, and it is a shell command whoever holds the connection string has
to remember. Here the query is a saved `mongosh` script that someone else can
re-run from a page, and the CSV is one click — the same read-only login does the
work either way, which is what keeps this safe to hand out.

## Install

The host needs `mongosh`, because mongoscoop runs it.

```bash
# RHEL, Rocky, Alma 9 (use .el8 on RHEL 8)
sudo dnf -y install ./mongoscoop-*-1.el9.x86_64.rpm

# Ubuntu 22.04+ / Debian 12
sudo apt-get install -y ./mongoscoop_*_amd64.deb

sudo systemctl enable --now mongoscoop
```

The packages are on the Releases page. No `mongosh`? Install `mongodb-mongosh`
from MongoDB's repository, or set `mongosh_bin` in `config.json` to its path.

| Path | What |
| --- | --- |
| `/usr/bin/mongoscoop` | the binary |
| `/var/lib/mongoscoop` | config, run history, CSVs (owned by `mongoscoop`) |

## First sign-in

Open `http://127.0.0.1:8787` and sign in as `admin` / `admin`. It asks for a new
password and serves nothing else until you set one. Forgot it?

```bash
sudo -u mongoscoop /usr/bin/mongoscoop passwd --config /var/lib/mongoscoop/config.json
sudo systemctl restart mongoscoop
```

## People, and who sees what

An administrator adds the people who may sign in in the **People** card: a
username, a temporary password, and optionally a group. A standard user only sees
the connections given to them and their own history; adding and editing
connections stays with the administrator.

Every run is private by default. Its **Shared** menu can open it to the owner's
group, or to anyone signed in. Administrators see every account's history.

Connections, scripts and runs saved by 1.1 have no owner, so they belong to the
administrators until one is assigned in the owner menu.

## The MongoDB user

Use a read-only login: a script is code, so it can only do what its login may do.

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

Use `readAnyDatabase` instead of `read` to cover every database. Never give it
`readWrite`, `dbAdmin` or `root`. The user lives in `admin`, so the connection
needs `authSource=admin`.

## Add a connection

In **1. Connection** either fill in *Name*, *Host*, *Port*, *Database*,
*Auth database*, *User*, *Password*, or switch to **Connection string** and paste
the whole thing:

```
mongodb://reporting:a-long-password-here@db.internal:27017/sales?authSource=admin
```

Replica sets, `mongodb+srv://` and TLS options pass through untouched. **Test**
runs the values, **Databases** lists what they reach, **Save** keeps them. A saved
password is reused when the box is left empty.

## Run a query

Paste normal `mongosh` code in **2. Script**. One function is added: `emit(rows)`
is what becomes the CSV. A query on its own exports nothing, and `print()` goes to
**Script output**.

```javascript
const rows = db.getCollection("orders")
  .find({ status: "paid" }, { _id: 0, customer: 1, total: 1 })
  .limit(5000)
  .toArray();

emit(rows);
```

A cursor works too (`emit(db.orders.find({}))`), and `emitRow({...})` hands over
one row at a time. Without `emit()`, a printed JSON array becomes the rows and
plain text becomes a column called `output`.

**Run and make the CSV** shows the first 200 rows; **Download CSV** has all of
them. Nested documents become dotted columns (`customer.name`), `ObjectId` is hex,
dates are ISO 8601 UTC, arrays stay JSON in one cell, and **Excel-friendly** adds
a UTF-8 BOM (turn it off when the file feeds another tool).

**History** keeps the last 25 runs, each with its own **Delete**; **Delete empty
runs** and **Clear history** both ask first.

## Reach it from another machine

It listens on `127.0.0.1:8787` by default. Three steps:

1. Set the password (see above) — until then the login is `admin` / `admin`.
2. Point `bind` at the network in `/var/lib/mongoscoop/config.json`:

   ```bash
   sudo sed -i 's/"bind": *"[^"]*"/"bind": "0.0.0.0"/' /var/lib/mongoscoop/config.json
   ```

   Is there no `"bind"` line in the file? Restart once and the service writes it
   into an older config, or add `"bind": "0.0.0.0",` by hand next to `"port"`.

3. Restart and check it:

   ```bash
   sudo systemctl restart mongoscoop
   ss -tunlp | grep 8787     # want *:8787, not 127.0.0.1:8787
   ```

`--bind` and `--port` on the command line still win over the file. If a firewall
is running, open the port:

```bash
sudo firewall-cmd --add-port=8787/tcp --permanent && sudo firewall-cmd --reload
```

## Config file

`/var/lib/mongoscoop/config.json`, mode 0600 — it holds the connections **with
their passwords** and the hashed account passwords.

| Key | Default | |
| --- | --- | --- |
| `bind`, `port` | `127.0.0.1`, `8787` | where the page listens |
| `mongosh_bin` | `mongosh` | the binary or its full path |
| `timeout_seconds` | `300` | the query is killed after this |
| `password_hash` | — | set by the page or `mongoscoop passwd` |

The location comes from `MONGOSCOOP_HOME` (the service sets
`/var/lib/mongoscoop`) or `--config`.

## Without the browser

```bash
mongoscoop run --connection Reporting --script extract.js --out data.csv
mongoscoop run --connection Reporting --code 'emit(db.orders.find({}).limit(10).toArray());'
```

Without `--out` the CSV goes to stdout and the row count to stderr.

## Troubleshooting

| Symptom | Fix |
| --- | --- |
| `mongosh is not installed` | `sudo -u mongoscoop mongosh --version`, or set `mongosh_bin` |
| `Authentication failed` | `authSource` must be where the user was created (`admin`) |
| `not authorized ... to execute command` | the login is read-only and the script tried a write |
| Killed at the time limit | narrow the query or raise `timeout_seconds` |
| The CSV has only a header | no rows exported; check **Script output** and use `emit()` |
| The page does not load | `journalctl -u mongoscoop -n 30 --no-pager`, check `bind` and `port` |

## Security

Loopback by default, and a POST from another origin is refused. One query runs at
a time. The MongoDB login is what stops a write — the "Are you sure?" prompt is a
reminder, not a permission check. The password is passed to `mongosh` in its
command line, so `ps` on the host can see it during a run: another reason for a
read-only login.

It makes no network calls of its own: the only outbound connection is the
`mongosh` process talking to the server you configured. There is no telemetry and
no update check. The page itself is plain HTTP with no TLS, so keep it on
loopback or put it behind a reverse proxy that terminates TLS.

## Licence

MIT © 2026 Roaphy — see [LICENSE](LICENSE).
