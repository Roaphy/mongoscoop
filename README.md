# mongoscoop

Run a MongoDB query in the browser and take the answer away as a CSV. It is the
**export** tool of the [Roaphy](https://github.com/Roaphy) platform: a set of
small, single-purpose programs for every day database operations on servers you
already run — backups, restores, exports — each one installed from its own RPM,
each one usable by someone who does not live in a terminal.

`mongoscoop` is for the colleague who needs the numbers, not the shell. They pick
a saved connection, pick or paste a JavaScript snippet, press **Run**, and
download the file. You stop being the export service.

Under the hood it does exactly what you do on the server today:

```bash
mongosh "mongodb://testuser:testpass@localhost:27018/?authSource=admin" --quiet extract.js > data_236_1980_dec.csv
```

…except the connection is saved once, the script is a library of named snippets,
and the CSV comes out of a button. One static Go binary serves the page, runs
`mongosh` as a child process, and flattens what it collected into a CSV.

---

## Try it before you install anything

You need `mongosh`, Docker (for the throwaway database) and Go 1.21+.

```bash
git clone https://github.com/Roaphy/mongoscoop.git
cd mongoscoop

docker compose -f test/docker-compose.yml up -d        # mongo:7 on 27018, testuser/testpass
go build -o /tmp/mongoscoop ./cmd/mongoscoop

PATH="/tmp:$PATH" test/demo.sh                          # seed, query, write test/out.csv
```

`test/demo.sh` seeds `sales.orders` with 240 orders over twelve months — nested
customers, BSON decimals, dates, arrays — then runs
`test/queries/paid_orders_by_month.js` through the CLI and prints the first rows
of the CSV. Point it at your own server instead with
`test/demo.sh 'mongodb://user:pass@host:27017/?authSource=admin'`.

To click through the UI against the same data:

```bash
MONGOSCOOP_HOME=/tmp/mongoscoop-demo /tmp/mongoscoop gui
```

then add the connection `localhost:27018`, database `sales`, user `testuser`,
password `testpass`, and paste either script from `test/queries/`.

---

## Requirements

- Linux (RHEL, Rocky Linux, AlmaLinux, Oracle Linux 8/9, Fedora), or any OS with
  a Go toolchain for a source build
- `mongosh` on the same host — the tool drives the real thing
- Nothing else: no Node, no Python, no driver, no CPAN

```bash
mongosh --version   # if this fails, install mongosh first
```

---

## Install

```bash
sudo dnf -y install ./mongoscoop-0.2.0-1.el9.x86_64.rpm
```

The package installs:

| Path | What |
| --- | --- |
| `/usr/bin/mongoscoop` | the program (static, no dependencies) |
| `/usr/lib/systemd/system/mongoscoop.service` | the service, listening on `127.0.0.1:8787` |
| `/var/lib/mongoscoop` | connections, scripts, run history, CSVs (owned by `mongoscoop`) |
| `/usr/share/applications/mongoscoop.desktop` | an entry for a desktop install |

It creates the system account `mongoscoop` and does not start the service.

```bash
mongoscoop --version
sudo systemctl enable --now mongoscoop
systemctl status mongoscoop
```

Every push builds the RPM in CI (Rocky Linux 9) and it is attached here:

```bash
gh run download --repo Roaphy/mongoscoop --name mongoscoop-rpm
```

or **Actions → rpm → mongoscoop-rpm**, or build it yourself with
`packaging/build-rpm.sh`.

### Opening it

On a workstation, run it as yourself — it opens the browser:

```bash
mongoscoop
```

On a server, keep it on loopback and tunnel to it:

```bash
ssh -N -L 8787:127.0.0.1:8787 root@dbserver
# then http://127.0.0.1:8787 on your own computer
```

For the whole LAN, give it a password first — it refuses a non-loopback address
without one:

```bash
sudo systemctl edit mongoscoop
```

```ini
[Service]
Environment=MONGOSCOOP_TOKEN=change-me
ExecStart=
ExecStart=/usr/bin/mongoscoop gui --bind 0.0.0.0 --port 8787 --open=false
```

```bash
sudo systemctl restart mongoscoop
```

The browser then asks for a user name (anything) and that password.

---

## First query

1. **Connection** → *Name*, *Host*, *Port*, *Database*, *Auth database*, *User*,
   *Password* → **Save**. *Test* proves the login works. Leave the password
   field empty when editing later — it keeps the saved one.
2. **Script** → name it, paste the JavaScript, **Save script**.
3. **Run and make the CSV**. The table shows the first 200 rows; **Download CSV**
   has all of them.

The script is the same `mongosh` code as always, plus one function:

```javascript
// everything a find() returns, as rows
const rows = db.getCollection("orders")
  .find({ status: "paid" }, { _id: 0, customer: 1, total: 1, created_at: 1 })
  .limit(5000)
  .toArray();

emit(rows);
```

`emit()` also takes a cursor, so `emit(db.orders.find({}))` works.

One row at a time, for a large result:

```javascript
db.getCollection("orders").find({}).forEach(function (doc) {
  emitRow({ customer: doc.customer.name, total: doc.total });
});
```

A value you build by hand:

```javascript
emit([{ month: "2026-01", orders: 412, revenue: 91020.5 }]);
```

Anything the script `print()`s shows up under **Script output**, next to the CSV,
so a diagnostic run does not spoil the file.

If the script never calls `emit()` but prints a JSON array (or one JSON object
per line), that is used as the rows. If it prints plain text, each line becomes a
row of a column called `output` — and the page says so.

### What the CSV looks like

- one column per field, in the order the script produced them;
- nested documents flatten to dotted columns: `customer.name`, `customer.city`;
- arrays and anything else structured stay in one cell as JSON;
- `ObjectId` becomes its hex string, `Decimal128`/`Long` their number, dates
  ISO 8601 in UTC (`2026-01-02T00:00:00.000Z`);
- **Excel-friendly** (on by default) writes a UTF-8 BOM so Excel gets accented
  text right. Turn it off if a script imports the file and chokes on the BOM.

---

## The command line

Same engine, no browser:

```bash
mongoscoop run --connection Reporting --script extract.js --out data_236_1980_dec.csv
mongoscoop run --connection Reporting --code 'emit(db.orders.find({}).limit(10).toArray());'
mongoscoop run --connection Reporting --script extract.js > data.csv
```

`--connection` takes the name or the id from the UI. Without `--out` the CSV goes
to stdout and the row count to stderr.

---

## Configuration

| Setting | Default | Where |
| --- | --- | --- |
| config file | `$XDG_CONFIG_HOME/mongoscoop/config.json` (`~/.config/mongoscoop/`) | `MONGOSCOOP_HOME`, `--config` |
| `mongosh_bin` | `mongosh` | `config.json` |
| `timeout_seconds` | `300` | `config.json` |
| port and bind | `127.0.0.1:8787` | `--bind`, `--port` |
| password | none | `--token` or `MONGOSCOOP_TOKEN` |

`config.json` holds the saved connections **including their passwords**, in a
`0600` file, and the saved scripts. The service's copy is
`/var/lib/mongoscoop/config.json`, owned by `mongoscoop`. The run history and the
CSVs are in `/var/lib/mongoscoop/runs/`; the last 50 runs are kept and the CSV of
older ones is deleted.

Connections are strings the way they are typed in the URI: host, port, database
(`/sales`), `authSource`, user, password and any extra options
(`tls=true&replicaSet=rs0`). The password is percent-encoded for you.

---

## Security

- The UI listens on `127.0.0.1` unless you say otherwise, and the tool refuses a
  non-loopback address without a password.
- With a password set, every request needs it (HTTP Basic). One user name, one
  password, no accounts.
- A POST from another origin is refused, so a page the user happens to have open
  cannot fire a query at this port.
- One query runs at a time. Each run is killed when `timeout_seconds` expires.
- The script runs in `mongosh` with **read and write** rights of the login you
  gave it. Give the tool a read-only MongoDB user: it is a reporting tool, and a
  saved script is code.
- The password is passed to `mongosh` in its command line, as your own command
  already does, so it is visible to `ps` on this host for the length of a run. A
  dedicated, read-only account is the honest mitigation.

---

## Tests

| What | Command |
| --- | --- |
| unit and handler tests, no MongoDB needed | `go test ./...` |
| the same on Windows | `go test ./...` (CI runs both) |
| a real query against a real MongoDB | `MONGOSCOOP_LIVE_URI='mongodb://…' go test ./internal/mongosh -run TestLive -v` |
| seed, export, and print a CSV end to end | `test/demo.sh` |

The unit tests replace the `mongosh` binary with one that speaks the marker
protocol, so the whole path — temp script, process, markers, flattening, CSV,
history, download — is exercised without a database. `internal/mongosh/live_test.go`
is skipped unless `MONGOSCOOP_LIVE_URI` is set; CI sets it against a `mongo:7`
service container and runs `test/demo.sh` on top.

---

## Build it yourself

Needs Go 1.21 or newer and, for the RPM, `rpm-build`.

```bash
git clone https://github.com/Roaphy/mongoscoop.git
cd mongoscoop
go test ./...                     # no MongoDB needed
go build -o mongoscoop ./cmd/mongoscoop
./mongoscoop                      # http://127.0.0.1:8787

sudo dnf install -y rpm-build tar gzip
packaging/build-rpm.sh            # -> rpmbuild/RPMS/x86_64/mongoscoop-0.2.0-1.*.rpm
```

`packaging/build-rpm.sh` builds the static Linux binary first; give it
`MONGOSCOOP_BIN=/path/to/binary` to package one that already exists. The spec is
the source of truth for the version, and CI installs the package, starts the UI
and asks it for its state on every push.

---

## Troubleshooting

**"mongosh is not installed or not on PATH"** — the service account cannot see
the binary. Check `sudo -u mongoscoop mongosh --version`, or set an absolute path
in `mongosh_bin`.

**Authentication failed** — the login has to be valid *from this host*, and
`authSource` must be the database the user was created in (`admin` is the default
here, which is what `?authSource=admin` in your own command means).

**"mongosh was still running when the time limit ran out"** — the query is slower
than `timeout_seconds`. Add `.limit()` or a date filter to the script, or raise
the timeout in `config.json` and restart the service.

**Excel shows Ã© instead of é** — leave *Excel-friendly* ticked.

**Nothing in the CSV but the header** — the script returned no rows. If it only
printed messages, look at **Script output**; use `emit()` to hand rows over.

**The page does not load** — `systemctl status mongoscoop`,
`journalctl -u mongoscoop -n 30 --no-pager`, and check whether something else owns
port 8787.

---

## The Roaphy tools

| Tool | What it does |
| --- | --- |
| [xtrachain](https://github.com/Roaphy/xtrachain) | Percona XtraBackup chains: full + incremental backups, validate, restore |
| **mongoscoop** | MongoDB queries for people who do not use a shell: browser page in, CSV out |

Same shape on purpose: one static program, one RPM, one systemd unit, a web UI on
loopback, a config file only the service account can read.

---

## Licence

MIT © 2026 Roaphy — see [LICENSE](LICENSE).
