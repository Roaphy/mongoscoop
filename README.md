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

**Quick start**

1. [Install the package](#1-install) on the server that has `mongosh`.
2. [Create a read-only MongoDB user](#2-create-a-read-only-user) for it.
3. Open `http://127.0.0.1:8787`, sign in as `admin` / `admin`, set a new
   password when asked, [add the connection](#4-connect-it), paste a script,
   press **Run and make the CSV**.

---

## 1. Install

A RHEL-family or Debian-family host (RHEL, Rocky, Alma, Oracle, Fedora; Ubuntu,
Debian) that already has `mongosh`, because the tool runs `mongosh` itself
instead of talking to MongoDB.

**RHEL, Rocky, Alma, Oracle** — one package per major, `.el8` and `.el9`:

```bash
mongosh --version                                        # 1. is mongosh there?
sudo dnf -y install ./mongoscoop-1.1.0-1.el9.x86_64.rpm  # 2. install (.el8 for RHEL 8)
sudo systemctl enable --now mongoscoop                   # 3. start: 127.0.0.1:8787
systemctl status mongoscoop --no-pager | head -n 5       # 4. active (running)
```

**Ubuntu, Debian** — one `.deb`, amd64, built and tested on Ubuntu 22.04:

```bash
mongosh --version                                        # 1. is mongosh there?
sudo apt-get install -y ./mongoscoop_1.1.0_amd64.deb     # 2. install
sudo systemctl enable --now mongoscoop                   # 3. start: 127.0.0.1:8787
systemctl status mongoscoop --no-pager | head -n 5       # 4. active (running)
```

Use `apt-get` rather than `dpkg -i`, so its dependency (`adduser`) is pulled in
too. The binary inside every package is static, so it runs on any x86_64 host of
that family. Get the file from the **Releases** page, from the **packages**
workflow's artifacts (`pkg-rpm-el8`, `pkg-rpm-el9`, `pkg-deb-22.04`), or build it
with `packaging/build-rpm.sh` and `packaging/build-deb.sh`.

No `mongosh` yet? RHEL family:

```bash
sudo tee /etc/yum.repos.d/mongodb-org-7.0.repo >/dev/null <<'EOF'
[mongodb-org-7.0]
name=MongoDB Repository
baseurl=https://repo.mongodb.org/yum/redhat/$releasever/mongodb-org/7.0/x86_64/
gpgcheck=1
enabled=1
gpgkey=https://www.mongodb.org/static/pgp/server-7.0.asc
EOF
sudo dnf -y install mongodb-mongosh
```

Ubuntu 22.04 (`jammy`):

```bash
sudo apt-get install -y gnupg curl
curl -fsSL https://www.mongodb.org/static/pgp/server-7.0.asc |
  sudo gpg -o /usr/share/keyrings/mongodb-server-7.0.gpg --dearmor
echo "deb [ arch=amd64,arm64 signed-by=/usr/share/keyrings/mongodb-server-7.0.gpg ] https://repo.mongodb.org/apt/ubuntu jammy/mongodb-org/7.0 multiverse" |
  sudo tee /etc/apt/sources.list.d/mongodb-org-7.0.list
sudo apt-get update
sudo apt-get install -y mongodb-mongosh
```

On Debian 12 use `debian bookworm/mongodb-org/7.0 main` in that `echo` line
instead of the Ubuntu one.

| Path | What |
| --- | --- |
| `/usr/bin/mongoscoop` | the program (static, no dependencies) |
| `/usr/lib/systemd/system/mongoscoop.service` | the service (`/lib/systemd/system` in the deb) |
| `/var/lib/mongoscoop` | connections, scripts, runs, CSVs (owned by `mongoscoop`) |

---

## 2. Create a read-only user

The tool reads and exports; the login it uses should not be able to change
anything, because a script is just code — `db.orders.deleteMany({})` in the box
would run with whatever rights that login has.

On the MongoDB server, as an admin login, read one database:

```javascript
// mongosh "mongodb://admin:PASSWORD@127.0.0.1:27017/admin?authSource=admin"
db.getSiblingDB("admin").createUser({
  user: "reporting",
  pwd: "a-long-password-here",
  roles: [
    { role: "read", db: "sales" },          // the only data it can export
    { role: "clusterMonitor", db: "admin" } // lets the Databases button list names
  ]
})
```

Or read-only across the whole server:

```javascript
db.getSiblingDB("admin").createUser({
  user: "reporting",
  pwd: "a-long-password-here",
  roles: [
    { role: "readAnyDatabase", db: "admin" },
    { role: "clusterMonitor", db: "admin" }
  ]
})
```

Then check both sides — a read works, a write is refused:

```javascript
db.getSiblingDB("sales").orders.countDocuments({})                        // works
db.getSiblingDB("sales").orders.updateOne({}, { $set: { oops: true } })    // not authorized
```

Never give it `readWrite`, `readWriteAnyDatabase`, `dbAdmin` or `root`. The user
is created in `admin`, so the connection needs `authSource=admin`.

---

## 3. Open it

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

## 4. Connect it

In **1. Connection** there are two ways to fill it in; **Test** checks the
values before you **Save** them. Use the read-only user from
[step 2](#2-create-a-read-only-user).

**Fields** — *Name* `Sales reporting`, *Host* `127.0.0.1`, *Port* `27017`,
*Database* `sales`, *Auth database* `admin`, *User* `reporting`, *Password*.
Come back later and leave the password box empty: the saved one is kept.

**Connection string** — if someone handed you the whole thing, pick
**Connection string** and paste it:

```
mongodb://reporting:a-long-password-here@db.internal:27017/sales?authSource=admin
```

It is stored as one value and given to `mongosh` untouched, so replica sets,
`mongodb+srv://` and TLS options all work. The string holds the password, so the
page never shows it back — leave the box empty to keep the saved one.

Either way the dropdown then shows the connection, and the Run card shows it
with a green ping.

---

## 5. Paste a script

In **2. Script**, give it a name, paste the JavaScript, **Save script**. It is
normal `mongosh` code plus one function, `emit()`.

**`emit(rows)` is what becomes the CSV.** Hand the documents you want in the
file to `emit()` (or `emitRow()`). A query on its own is not exported, and
`print()` output goes to **Script output**, not the file. The no-`emit()`
fallback below is only a convenience.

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

## 6. Run and download

Press **Run and make the CSV**. The CSV is built from the rows the script
handed to `emit()`; the table shows the first 200 rows and **Download CSV** has
all of them. Anything the script `print()`s lands under **Script output**, not
in the file.

Under **History**, each row has a small **Delete** button for that one run and
its CSV, so a single unwanted file can go without touching the rest. Two
clean-up buttons sit above the table: **Delete empty runs** removes the runs
that exported no rows (a script with a mistake in it usually leaves one), and
**Clear history** removes the 25 kept runs and their CSVs. All of them ask
before they do anything.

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
mongoscoop passwd --config /var/lib/mongoscoop/config.json   # reset the login password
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
| bind and port | `127.0.0.1:8787` | `bind` and `port` in `config.json`; `--bind`, `--port` override |
| login user | `admin` | fixed; the browser asks for it |
| login password | `admin` on the first sign-in | changed in the page, then hashed in `config.json` |
| one-off password | none | `--token` or `MONGOSCOOP_TOKEN` (plaintext) |

`config.json` holds the saved connections **with their passwords**, plus the
hashed login password, in a `0600` file; the service's copy is
`/var/lib/mongoscoop/config.json`. The last 25 runs
are kept in `/var/lib/mongoscoop/runs/`, older CSVs are deleted; any single run
can be deleted from the history in the page.

---

## Access from another machine

The first sign-in is **admin / admin**. On that first sign-in the page closes
everything else and asks for a new password; the new one is stored as a salted
PBKDF2-SHA256 hash in `config.json`, so the systemd unit never holds a secret.
Until the change is made the page allows only itself, its assets, `/api/state`
and the password form. On a network you do not fully control, set the password
with `mongoscoop passwd` before exposing it: until the first sign-in changes
admin/admin, that login is public knowledge.

To open it to the LAN, change `bind` in the service's config and restart:

```bash
sudo sed -i 's/"bind": "127.0.0.1"/"bind": "0.0.0.0"/' \
  /var/lib/mongoscoop/config.json
sudo systemctl restart mongoscoop
```

The file is created on the first start, so on a brand-new install it is
already there; `"bind"` and `"port"` sit next to the saved connections and the
hashed password:

```json
{
  "version": 1,
  "bind": "0.0.0.0",
  "port": 8787,
  "mongosh_bin": "mongosh",
  "timeout_seconds": 300
}
```

Nothing in the systemd unit has to change, and no drop-in is needed: edit the
file, `sudo systemctl restart mongoscoop`, and the page is on the new address.
`--bind` and `--port` on the command line still win over the file, for a one-off
run.

The browser asks for the user name `admin` and the password. A fresh install
starts on `admin` / `admin`; set a new one when the page asks. The hash lives in
`/var/lib/mongoscoop/config.json` (mode 0600, owned by `mongoscoop`).

Forgot the password? Reset it offline as the service user, then restart:

```bash
sudo -u mongoscoop /usr/bin/mongoscoop passwd \
  --config /var/lib/mongoscoop/config.json
sudo systemctl restart mongoscoop
```

The new password must be at least 8 characters. `passwd` prompts twice when run
from a terminal, or reads one line with `--stdin`.

`--token` / `MONGOSCOOP_TOKEN` still work for a one-off run (`mongoscoop gui
--token ...`), but they are plaintext in the process list and in the unit file,
so the stored hash is the better default.

---

## Security

- Loopback by default, and a POST from another origin is refused.
- The first sign-in is `admin` / `admin`; until the password is changed, the
  page allows only itself, its assets, `/api/state` and the password change.
- The login password is stored as a salted PBKDF2-SHA256 hash in `config.json`
  (mode 0600). `--token`/`MONGOSCOOP_TOKEN` still work for a one-off run.
- One query runs at a time, killed after `timeout_seconds`.
- A script runs with the rights of its login, so use the read-only user from
  [step 2](#2-create-a-read-only-user). The "Are you sure you want to proceed?"
  prompt names the script first, but that is a reminder, not a permission check —
  the MongoDB login is what actually stops a write.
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

**`not authorized on sales to execute command`** — the login is read-only, which
is the point: the script tried an `update`, `delete` or `drop`. Rewrite it to
read only, or ask the DBA for the write role you actually need.

**Still running when the time limit ran out** — add `.limit()` or a date filter,
or raise `timeout_seconds` and restart the service.

**Nothing in the CSV but the header** — the script returned no rows; check
**Script output** and use `emit()`.

**Page does not load** — `systemctl status mongoscoop`,
`journalctl -u mongoscoop -n 30 --no-pager`, and check port 8787.

---

## Licence

MIT © 2026 Roaphy — see [LICENSE](LICENSE).
