# mongoscoop

MongoDB queries for people who do not use a shell: a browser page in, a CSV out.
It is the export tool of the [Roaphy](https://github.com/Roaphy) platform for
simple database operations.

Under the hood it does what you do by hand today:

```bash
mongosh "mongodb://testuser:testpass@localhost:27018/?authSource=admin" --quiet extract.js > data.csv
```

…except the connection and the script are saved once, and the CSV comes out of a
button. One static Go binary serves the page and runs `mongosh` as a child
process — no Node, no driver, no database libraries.

*The name?* `mongoscoop` came from **Scoopedo** — scoop the data out, hand it
over. ^_^

---

## 1. Install

Linux (RHEL, Rocky, Alma, Oracle 8/9, Fedora) with `mongosh` on the same host.

```bash
mongosh --version                                        # must work first
sudo dnf -y install ./mongoscoop-0.3.0-1.el9.x86_64.rpm
sudo systemctl enable --now mongoscoop                   # listens on 127.0.0.1:8787
```

Get the RPM from **Actions → rpm → mongoscoop-rpm** in this repo,
`gh run download --repo Roaphy/mongoscoop --name mongoscoop-rpm`, or build it with
`packaging/build-rpm.sh`.

| Path | What |
| --- | --- |
| `/usr/bin/mongoscoop` | the program (static, no dependencies) |
| `/usr/lib/systemd/system/mongoscoop.service` | the service |
| `/var/lib/mongoscoop` | connections, scripts, runs, CSVs (owned by `mongoscoop`) |

---

## 2. Open it

On a workstation, run it as yourself and it opens the browser:

```bash
mongoscoop
```

On a server, keep it on loopback and tunnel from your computer:

```bash
ssh -N -L 8787:127.0.0.1:8787 root@dbserver
# http://127.0.0.1:8787
```

---

## 3. Save a connection

In **1. Connection**, fill *Name*, *Host*, *Port*, *Database*, *Auth database*,
*User*, *Password*, then **Save**. **Test** proves the login works. Leave the
password empty when editing later — the saved one is kept.

If the DBA already handed you the whole string, switch the card to
**Connection string** and paste it instead:

```
mongodb://reporting:secret@db.internal:27017/sales?authSource=admin&tls=true
```

It is stored as one value and given to `mongosh` untouched, so replica sets,
`mongodb+srv://` and TLS options all work. The string holds the password, so
the page never shows it back — leave the box empty to keep the saved one.

---

## 4. Paste a script

In **2. Script**, give it a name, paste the JavaScript, **Save script**. It is
normal `mongosh` code plus one function, `emit()`:

```javascript
const rows = db.getCollection("orders")
  .find({ status: "paid" }, { _id: 0, customer: 1, total: 1 })
  .limit(5000)
  .toArray();

emit(rows);
```

- `emit(db.orders.find({}))` works too — a cursor is fine.
- `emitRow({...})` hands over one row at a time, for very large results.
- `emit([{ month: "2026-01", orders: 412 }])` for numbers you build yourself.
- No `emit()`? A printed JSON array is used as the rows, and plain text becomes a
  column called `output` — the page tells you which happened.

---

## 5. Run and download

Press **Run and make the CSV**. The table shows the first 200 rows; **Download
CSV** has all of them. Anything the script `print()`s lands under **Script
output**, not in the file.

What the CSV looks like:

- one column per field;
- nested documents flatten to dotted columns (`customer.name`);
- `ObjectId` → hex string, `Decimal128`/`Long` → their number, dates → ISO 8601 UTC;
- arrays and other structures stay in one cell as JSON;
- **Excel-friendly** is on by default (UTF-8 BOM). Turn it off if the file feeds
  another script.

---

## Command line

Same engine, no browser:

```bash
mongoscoop run --connection Reporting --script extract.js --out data.csv
mongoscoop run --connection Reporting --code 'emit(db.orders.find({}).limit(10).toArray());'
```

`--connection` takes the name or id from the UI. Without `--out` the CSV goes to
stdout and the row count to stderr.

---

## Settings

| Setting | Default | Where |
| --- | --- | --- |
| config file | `~/.config/mongoscoop/config.json` | `MONGOSCOOP_HOME`, `--config` |
| `mongosh_bin` | `mongosh` | `config.json` |
| `timeout_seconds` | `300` | `config.json` |
| bind and port | `127.0.0.1:8787` | `--bind`, `--port` |
| password | none | `--token` or `MONGOSCOOP_TOKEN` |

`config.json` holds the saved connections **with their passwords** in a `0600`
file; the service's copy is `/var/lib/mongoscoop/config.json`. The last 50 runs
are kept in `/var/lib/mongoscoop/runs/`, older CSVs are deleted.

---

## Access from another machine

The tool refuses a non-loopback address unless you give it a password:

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

## Security

- Loopback by default, and a POST from another origin is refused.
- One query runs at a time, killed after `timeout_seconds`.
- A script runs with the rights of its login. Give it a **read-only** MongoDB
  user: this is a reporting tool, and a saved script is code.
- The password reaches `mongosh` in its command line, so it is visible to `ps` on
  this host during a run — which is why the login should be read-only.

---

## Tests

```bash
go test ./...                                   # no MongoDB needed (fake mongosh)
MONGOSCOOP_LIVE_URI='mongodb://user:pass@host/?authSource=admin' \
  go test ./internal/mongosh -run TestLive -v   # a real query
```

CI runs both on Linux and Windows, plus a `mongo:7` job that seeds 240 orders and
exports a 12-row CSV through the CLI.

To do that yourself:

```bash
docker compose -f test/docker-compose.yml up -d        # mongo:7 on 27018
go build -o /tmp/mongoscoop ./cmd/mongoscoop
PATH="/tmp:$PATH" test/demo.sh                          # writes test/out.csv
```

`test/demo.sh` also takes a URI: `test/demo.sh 'mongodb://user:pass@host:27017/?authSource=admin'`.

---

## Troubleshooting

**mongosh is not installed or not on PATH** — the service account cannot see it:
`sudo -u mongoscoop mongosh --version`, or set an absolute path in `mongosh_bin`.

**Authentication failed** — `authSource` must be the database the user was created
in (`admin` is the default here).

**Still running when the time limit ran out** — add `.limit()` or a date filter,
or raise `timeout_seconds` and restart the service.

**Nothing in the CSV but the header** — the script returned no rows; check
**Script output** and use `emit()`.

**Page does not load** — `systemctl status mongoscoop`,
`journalctl -u mongoscoop -n 30 --no-pager`, and check port 8787.

---

## Licence

MIT © 2026 Roaphy — see [LICENSE](LICENSE).
