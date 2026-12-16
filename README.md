# mongoscoop

*scoop the data out, hand it over.*

[![packages](https://github.com/Roaphy/mongoscoop/actions/workflows/packages.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/packages.yml)
[![latest release](https://img.shields.io/github/v/release/Roaphy/mongoscoop?display_name=tag&sort=semver)](https://github.com/Roaphy/mongoscoop/releases/latest)

Export MongoDB query results to an Excel file from a browser page instead of a
shell: pick a saved data source, run a `mongosh` script, download the rows as an
`.xlsx` file. One static Go binary — no Node, no driver, no Python.

https://github.com/user-attachments/assets/2d2ea0a4-4fb0-4f45-8bbf-cbfb8d85cbe8

*A 32-second tour of the page: pick a data source, read the shape of one
collection, build a search by clicking, make the Excel file, then the history.*

Installed once on the database host with one command. After that everything —
data sources, scripts, exported files — happens in the browser, and the command
line is optional.

Works with any database `mongosh` can reach: MongoDB 4.4 and newer, standalone or
replica set, including Atlas (`mongodb+srv://`). Every release is built and
smoke-installed on RHEL 8, RHEL 9 and Ubuntu 22.04 in CI.

Why not `mongoexport`? It needs a `--fields` list and the filter retyped for
every run, and it is a shell command whoever holds the connection string has to
remember. Here the query is a saved script that someone else can re-run from a
page, and the file is one click.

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
| `/var/lib/mongoscoop` | config, run history, Excel files (owned by `mongoscoop`) |

## Upgrade

Install the newer package over the old one. The config, the accounts, the data
sources and the history stay where they are, in `/var/lib/mongoscoop`.

```bash
# RHEL, Rocky, Alma 9 (use .el8 on RHEL 8)
sudo dnf -y upgrade ./mongoscoop-3.1.3-1.el9.x86_64.rpm

# Ubuntu 22.04+ / Debian 12
sudo dpkg -i ./mongoscoop_3.1.3_amd64.deb
sudo apt-get -f install

sudo systemctl restart mongoscoop
mongoscoop --version
```

On Ubuntu and Debian, `apt-get install` keeps the package that is already
there when the version is the same, so it does nothing. `dpkg -i` puts the new
file in place, and `apt-get -f install` finishes anything `dpkg` left open.

The restart signs everyone out, because a session lives in memory. Nothing else
is needed: the page and the API come from the binary, so the next reload shows
the new version.

Check the package as well:

```bash
rpm -q mongoscoop                 # RHEL, Rocky, Alma
dpkg -s mongoscoop | head -n 3    # Ubuntu, Debian
```

To go back, install the older package file the same way, so keep it before you
upgrade.

## First sign-in

Open `http://127.0.0.1:8787` and sign in as `admin` / `admin`. It asks for a new
password and serves nothing else until you set one. A new password needs 12
characters or more, with a letter and a digit or a symbol.

Forgot it?

```bash
sudo -u mongoscoop /usr/bin/mongoscoop passwd --config /var/lib/mongoscoop/config.json
sudo systemctl restart mongoscoop
```

## Add a data source

An administrator adds it under **Data sources** → **New data source**: fill in
*Name*, *Host*, *Port*, *Database*, *Auth database*, *User*, *Password*, or switch
to **Connection string** and paste the whole thing:

```
mongodb://reporting:a-long-password-here@db.internal:27017/sales?authSource=admin
```

Replica sets, `mongodb+srv://` and TLS options pass through untouched. A source
saved as one string still shows its server, database and login in the table: they
are read out of the string.

**Test** runs the values, **Databases** lists what they reach, **Save** keeps
them. A saved password is reused when the box is left empty. The **Groups** tick
boxes say who may use it; untick every box to keep it to the administrators, who
see every data source anyway.

Use a read-only MongoDB login. The tool stops writes itself, and a login that
cannot write at all is stronger still:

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

## Run a query and take the file

Paste normal `mongosh` code in **Export** → **Script**. One function is added:
`emit(rows)` is what becomes the file. A query on its own exports nothing, and
`print()` goes to **Script output**.

```javascript
const rows = db.getCollection("orders")
  .find({ status: "paid" }, { _id: 0, customer: 1, total: 1 })
  .limit(5000)
  .toArray();

emit(rows);
```

A cursor works too (`emit(db.orders.find({}))`), and `emitRow({...})` hands over
one row at a time. Without `emit()`, a printed JSON array becomes the rows.
Printed lines of comma-separated values get a cell per value, and the first line
gives the column names of the preview and of the file.

The box above **Run and make the file** picks the file type: **Excel file
(.xlsx)**, which is the default, or **CSV file (.csv)**. The run shows the first
200 rows; **Download the file** has all of them. Nested documents become dotted
columns (`customer.name`), `ObjectId` is hex, dates are ISO 8601 UTC, and arrays
stay JSON in one cell.

An Excel file keeps the type of every cell: a code like `007` stays 007, and a
whole number of more than 15 digits, like `13200001620261100021`, keeps every
digit instead of `1.32E+19`. A search in Excel finds the value itself, and a plain
amount stays a number that a sum can use. A CSV file holds plain text only, for
another tool.

A run belongs to the server, not to the open page. Closing the page, or an idle
sign-out, does not stop it: the query finishes, the file is saved, and the run is
in **History** at the next sign-in. Only the time limit stops it.

## Shape: see what a collection holds

MongoDB has no schema to read, so a person who knows tables opens a collection
and finds nothing to look at. The **Shape** card on the Export page reads one
collection and writes the definition for you: the objects, the fields, the types,
the values, and a search built from them.

![The Shape card after Read shape: the diagram of orders, customer and lines, the definition in mongosh style, the field list with example values, a search by value, and the query it writes for Use in Export](docs/mongoscoop-shape.png)

1. Pick the database and the collection, then press **Read shape**.
2. It samples up to 1,000 documents (5,000 at most) and walks every path five
   levels deep, so `customer.name` and `lines[].sku` are found too.
3. You get the **diagram**, the **definition** in mongosh style with **Copy**, and
   the **fields** table with example values. One click on a row puts that field
   into the search.
4. The search offers only what the collection holds: `is`, `contains`, `starts
   with` and `is not` for text, `greater than` and `less than` for a number, `on`,
   `after` and `before` for a date, and a menu for a field with few values.
5. **Use in Export** puts the query into the Script box, where it can be read,
   changed, saved and shared like any other script.

It only reads, it uses no model and no outside service, and it keeps no value of
a field whose name looks like a password, a secret, a token or an API key. It is
a sample: a rare field can be absent from one read, so press **Read shape** again
for another.

## History

**History** keeps the last 25 runs, each with its own **Delete**; **Delete empty
runs** and **Clear history** both ask first. Every run is marked **Excel** or
**CSV**, and its file downloads with one click. An administrator sees every
account's runs, and a **Delete** there removes the run, and its file, for its
owner too.

## Users and groups

An administrator adds an account under **Users** → **New user**: a name, a first
password, the type (administrator or standard user) and the groups. The person
changes that password at the next sign-in.

A group is what a data source, a script and a run are shared with. An account can
be in more than one, and **Groups** on the same page renames or deletes them. A
standard user sees only the data sources and scripts given to their groups.

The **Active** tick box turns an account off without deleting it, and **Unlock
now** releases an account that too many wrong passwords locked. **Export CSV**
takes the list as a file, with no password in it.

## Security & Reliability

The full list is in [SECURITY.md](SECURITY.md). In short:

- **Read only, twice.** Every script runs with a guard that stops write calls
  (insert, update, delete, drop, `$out`, `$merge`, user and admin changes)
  before they reach MongoDB. Read-only is forced on every load and save. A
  read-only MongoDB login adds a second wall behind it.
- **Passwords stay out of sight.** Login passwords are salted
  PBKDF2-HMAC-SHA256 hashes. Data source passwords and connection strings are
  sealed with AES-256-GCM and a key file beside the config. Secrets travel in a
  private script file, not in the process list, and error lines redact them.
  Keep `secret.key` with the config: without it, the saved passwords must be
  typed again.
- **A sign-in that resists guessing.** 12 characters minimum, a failed-try lock
  per account and per address, one session per account, an idle sign-out, and a
  HttpOnly `SameSite=Strict` cookie that is `Secure` over TLS.
- **Strict request and browser rules.** JSON APIs take `application/json`
  only, with an 8 MiB body cap. Cross-site POSTs are refused. The page refuses
  to be framed by another site, to run inline script or style, or to load
  anything from another site. Panel files need a live session.
- **Safe exports.** A cell that begins with `=`, `@`, a tab or a return (or with
  `+` or `-` and is not a number) is written as text in CSV, and Excel cells are
  never formulas. One query runs at a time, within the time and row limits.
- **Careful files and restore.** The config is saved through a temporary file
  and a rename. A backup copies the config and its key. A restore checks the
  backup first, keeps the current config as a fresh backup, rolls back in
  memory if the save fails, and ends all sessions. Changes go to the activity
  log.
- **Tested.** Unit, handler and end-to-end tests run in CI on Linux and Windows.
  One CI job runs live tests against a real MongoDB 7 and the read-only guard
  with a login that may write. `test/security.sh` names 38 security tests and
  fails if one is removed.
- **Standards are a design goal.** Designed with secure coding and reliability
  practices aligned with OWASP ASVS guidance and ISO/IEC 25010 principles. This
  is not a certification, a formal audit or legal compliance with any standard.
- **Compliance depends on your setup.** Organizational compliance with a
  standard or regulation depends on your own infrastructure, deployment
  configuration and governance.

## Reach it from another machine

It listens on `127.0.0.1:8787` by default. Three steps:

1. Set the password (see above) — until then the login is `admin` / `admin`, and
   the page refuses to open an address other machines can reach.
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

The page has no TLS of its own. Keep it on loopback, or put it behind a reverse
proxy that ends TLS; behind a proxy on the same machine the sign-in cookie turns
`Secure` by itself.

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

## Licence

MIT © 2026 Roaphy — see [LICENSE](LICENSE).
