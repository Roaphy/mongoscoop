# mongoscoop

MongoDB queries for people who do not use a shell: a browser page in, a CSV out.
Part of the [Roaphy](https://github.com/Roaphy) platform for simple database
operations.

One static Go binary serves the page and runs `mongosh` for it. Connections and
scripts are saved once, then a button runs the query and hands back a CSV. The
server needs no Node, no driver and no database libraries.

## Quick start

1. [Install the package](#1-install) on the server that has `mongosh`.
2. [Create a read-only MongoDB user](#2-create-a-read-only-user) for it.
3. Open `http://127.0.0.1:8787`, sign in as `admin` / `admin`, set a new password
   when asked, [add the connection](#4-connect-it), paste a script and press
   **Run and make the CSV**.

---

## 1. Install

The host needs `mongosh` on `PATH`, because mongoscoop runs it instead of
talking to MongoDB itself.

**RHEL, Rocky, Alma, Oracle** — one package per major:

```bash
sudo dnf -y install ./mongoscoop-1.1.0-1.el9.x86_64.rpm   # .el8 on RHEL 8
sudo systemctl enable --now mongoscoop                    # 127.0.0.1:8787
```

**Ubuntu, Debian** — one `.deb`, amd64, built on Ubuntu 22.04:

```bash
sudo apt-get install -y ./mongoscoop_1.1.0_amd64.deb
sudo systemctl enable --now mongoscoop
```

Use `apt-get` rather than `dpkg -i`, so its dependency (`adduser`) comes along.
Every package carries the same static binary and runs on any x86_64 host of that
family. Get the file from the **Releases** page, or build it with
`packaging/build-rpm.sh` and `packaging/build-deb.sh`.

No `mongosh` yet? Install the `mongodb-mongosh` package from MongoDB's repository
([RHEL family](https://www.mongodb.com/docs/mongodb-shell/install/#std-label-mdb-shell-install-on-redhat),
[Ubuntu/Debian](https://www.mongodb.com/docs/mongodb-shell/install/#std-label-mdb-shell-install-on-ubuntu)),
or set `mongosh_bin` in `config.json` to the binary's full path.

| Path | What |
| --- | --- |
| `/usr/bin/mongoscoop` | the program (static, no dependencies) |
| `/usr/lib/systemd/system/mongoscoop.service` | the service (`/lib/systemd/system` in the deb) |
| `/var/lib/mongoscoop` | connections, scripts, runs, CSVs (owned by `mongoscoop`) |

---

## 2. Create a read-only user

The tool reads and exports, so its login should not be able to change anything: a
script is just code, and `db.orders.deleteMany({})` would run with whatever
rights that login has.

On the MongoDB server, as an admin login:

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

For read-only everywhere, use `{ role: "readAnyDatabase", db: "admin" }` instead
of the `read` role. Then check both sides:

```javascript
db.getSiblingDB("sales").orders.countDocuments({})                     // works
db.getSiblingDB("sales").orders.updateOne({}, { $set: { oops: true } }) // not authorized
```

Never give it `readWrite`, `readWriteAnyDatabase`, `dbAdmin` or `root`. The user
lives in `admin`, so the connection needs `authSource=admin`.

---

## 3. Open it

On a workstation, run it as yourself and it opens the browser:

```bash
mongoscoop
```

On a server, keep it on loopback and tunnel in:

```bash
ssh -N -L 8787:127.0.0.1:8787 root@dbserver   # then http://127.0.0.1:8787
```

---

## 4. Connect it

In **1. Connection**, fill it in one of two ways; **Test** checks the values
before you **Save** them. Use the read-only user from [step 2](#2-create-a-read-only-user).

**Fields** — *Name* `Sales reporting`, *Host* `127.0.0.1`, *Port* `27017`,
*Database* `sales`, *Auth database* `admin`, *User* `reporting`, *Password*.
Later, leave the password box empty to keep the saved one.

**Connection string** — if someone handed you the whole thing, pick
**Connection string** and paste it:

```
mongodb://reporting:a-long-password-here@db.internal:27017/sales?authSource=admin
```

It is stored as one value and passed to `mongosh` untouched, so replica sets,
`mongodb+srv://` and TLS options all work. The string holds the password, so the
page never shows it back.

Either way the connection appears in the dropdown, marked with a green ping.

---

## 5. Paste a script

In **2. Script**, give it a name, paste the JavaScript and **Save script**. It is
normal `mongosh` code plus one function, `emit()`.

**`emit(rows)` is what becomes the CSV.** Hand it the documents you want in the
file. A query on its own is not exported, and `print()` goes to **Script
output**, not the file.

```javascript
const rows = db.getCollection("orders")
  .find({ status: "paid" }, { _id: 0, customer: 1, total: 1 })
  .limit(5000)
  .toArray();

emit(rows);
```

- `emit(db.orders.find({}))` is fine too — a cursor works.
- `emitRow({...})` hands over one row at a time, for very large results.
- No `emit()`? A printed JSON array becomes the rows, and plain text becomes a
  column called `output`; the page says which happened.

---

## 6. Run and download

Press **Run and make the CSV**. The table shows the first 200 rows, **Download
CSV** has all of them.

The CSV keeps one column per field, flattens nested documents into dotted columns
(`customer.name`), writes `ObjectId` as hex, `Decimal128`/`Long` as their number
and dates as ISO 8601 UTC; arrays stay in one cell as JSON. **Excel-friendly** is
on by default (UTF-8 BOM); turn it off when the file feeds another script.

**History** keeps the last 25 runs, each with a **Delete** button for that run and
its CSV. Above the table, **Delete empty runs** drops the runs that exported no
rows and **Clear history** removes all of them; both ask first.

---

## Command line

Same engine, no browser:

```bash
mongoscoop passwd --config /var/lib/mongoscoop/config.json   # reset the login password
mongoscoop run --connection Reporting --script extract.js --out data.csv
mongoscoop run --connection Reporting --code 'emit(db.orders.find({}).limit(10).toArray());'
```

`--connection` takes the name or id from the page. Without `--out` the CSV goes to
stdout and the row count to stderr.

---

## Settings

| Setting | Default | Where |
| --- | --- | --- |
| config file | `~/.config/mongoscoop/config.json` | `MONGOSCOOP_HOME`, `--config` |
| `bind`, `port` | `127.0.0.1`, `8787` | `config.json`; `--bind`, `--port` override |
| `mongosh_bin` | `mongosh` | `config.json` |
| `timeout_seconds` | `300` | `config.json` |
| login | `admin` / `admin` on the first sign-in | password changed in the page, stored hashed |
| one-off login | none | `--token` or `MONGOSCOOP_TOKEN` (plaintext) |

`config.json` is mode 0600 and holds the saved connections **with their
passwords** plus the hashed login password; the service's copy is
`/var/lib/mongoscoop/config.json`. The 25 kept runs live in
`/var/lib/mongoscoop/runs/`.

---

## Access from another machine

The first sign-in is **admin / admin**, and the page closes everything else until
that password is changed — so it is public knowledge until you change it. On a
network you do not fully control, set it first:

```bash
sudo -u mongoscoop /usr/bin/mongoscoop passwd \
  --config /var/lib/mongoscoop/config.json
```

Then move the bind, and restart:

```bash
sudo sed -i 's/"bind": "127.0.0.1"/"bind": "0.0.0.0"/' \
  /var/lib/mongoscoop/config.json
sudo systemctl restart mongoscoop
```

The file is written on the first start, and the two settings sit next to the rest:

```json
{
  "bind": "0.0.0.0",
  "port": 8787
}
```

No systemd drop-in is needed: edit the file, restart, and the page is on the new
address. `--bind` and `--port` on the command line still win over the file.

The password is stored as a salted PBKDF2-SHA256 hash, so no unit file ever holds
a secret. Forgot it? The `passwd` command above resets it offline, then restart.

---

## Security

- Loopback by default, and a POST from another origin is refused.
- Until the first sign-in changes `admin` / `admin`, the page serves only itself,
  its assets, `/api/state` and the password form.
- One query runs at a time, killed after `timeout_seconds`.
- A script runs with the rights of its login, so use the read-only user. The
  "Are you sure you want to proceed?" prompt is a reminder, not a permission
  check; the MongoDB login is what stops a write.
- The password reaches `mongosh` in its command line, so `ps` on this host can see
  it during a run — another reason for a read-only login.

---

## Troubleshooting

**mongosh is not installed or not on PATH** — the service account cannot see it:
`sudo -u mongoscoop mongosh --version`, or set an absolute path in `mongosh_bin`.

**Authentication failed** — `authSource` must be the database the user was created
in (`admin` here).

**`not authorized on sales to execute command`** — the login is read-only, which
is the point: the script tried an `update`, `delete` or `drop`. Rewrite it to read
only, or ask the DBA for the role you actually need.

**Still running when the time limit ran out** — add `.limit()` or a date filter,
or raise `timeout_seconds` and restart the service.

**Nothing in the CSV but the header** — the script returned no rows; check
**Script output** and use `emit()`.

**Page does not load** — `systemctl status mongoscoop`,
`journalctl -u mongoscoop -n 30 --no-pager`, and check `port` and `bind` in
`/var/lib/mongoscoop/config.json`.

---

## Licence

MIT © 2026 Roaphy — see [LICENSE](LICENSE).
