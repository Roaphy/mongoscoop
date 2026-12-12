# mongoscoop

*scoop the data out, hand it over.*

[![packages](https://github.com/Roaphy/mongoscoop/actions/workflows/packages.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/packages.yml)
[![latest release](https://img.shields.io/github/v/release/Roaphy/mongoscoop?display_name=tag&sort=semver)](https://github.com/Roaphy/mongoscoop/releases/latest)

Export MongoDB query results to an Excel file from a browser page instead of a
shell: pick a saved connection, run a `mongosh` script, download the rows as an
`.xlsx` file. One static Go binary — no Node, no driver, no Python.

![A tour of the page: pick a data source, read the shape of one collection, build a search by clicking, make the Excel file, then the history, the users and the settings](docs/mongoscoop-tour.gif)

▶ **[Watch the tour as a video (32 seconds, MP4)](docs/mongoscoop-tour.mp4)** — a live
recording of the same page: the click on **Read shape**, the typed value, the run,
and the file.

Installed once on the database host with one command; after that everything —
connections, scripts, exported files — happens in the browser, and the command
line is optional.

Works with any database `mongosh` can reach: MongoDB 4.4 and newer, standalone
or replica set, including Atlas (`mongodb+srv://`). Every release is built and
smoke-installed on RHEL 8, RHEL 9 and Ubuntu 22.04 in CI.

## Why not `mongoexport`?

`mongoexport` needs a `--fields` list for every export and the filter retyped
for every run, and it is a shell command whoever holds the connection string has
to remember. Here the query is a saved `mongosh` script that someone else can
re-run from a page, and the file is one click — the same read-only login does the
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
| `/var/lib/mongoscoop` | config, run history, Excel files (owned by `mongoscoop`) |

## Upgrade

Install the newer package over the old one. The config, the accounts, the data
sources and the history stay where they are, in `/var/lib/mongoscoop`.

```bash
# RHEL, Rocky, Alma 9 (use .el8 on RHEL 8)
sudo dnf -y upgrade ./mongoscoop-3.1.0-1.el9.x86_64.rpm

# Ubuntu 22.04+ / Debian 12
sudo apt-get install -y ./mongoscoop_3.1.0_amd64.deb

sudo systemctl restart mongoscoop
mongoscoop --version
```

The restart signs everyone out, because a session lives in memory. Nothing else
is needed: the page and the API come from the binary, so the next reload shows
the new version.

Check the package as well:

```bash
rpm -q mongoscoop                 # RHEL, Rocky, Alma
dpkg -s mongoscoop | head -n 3    # Ubuntu, Debian
```

To go back, install the older package file the same way, so keep it before you
upgrade. **Settings → Save a config backup** is worth one click before a big
upgrade.

### Upgrading from 3.0.0

Nothing to change. 3.1.0 adds the Shape card on the Export page and the file
type picker: the run is an Excel file unless **CSV file (.csv)** is picked. The Excel file keeps
the type of every cell, so a code like `007` stays `007` and a long number keeps
every digit.

The Shape card now copies a field or the whole script, names the database in the
query it writes, and offers **Order by**. A run belongs to the server: closing
the page, or an idle sign-out, no longer stops it. A printed line of
comma-separated values becomes one cell per value.

The page stays signed in for the whole idle time, and a click, a key, a wheel, a
mouse move or a touch counts as use, so a short idle time no longer signs a
reader out. The accounts, the groups, the data sources, the scripts and the
history are read as they are.

## First sign-in

Open `http://127.0.0.1:8787` and sign in as `admin` / `admin`. It asks for a new
password and serves nothing else until you set one. Forgot it?

```bash
sudo -u mongoscoop /usr/bin/mongoscoop passwd --config /var/lib/mongoscoop/config.json
sudo systemctl restart mongoscoop
```

## Shape, and a search by value

A collection has no table definition. Every document can hold its own fields,
so a person who knows tables has nothing to read. The **Shape** card on the
Export page builds a definition from a sample of one collection:

![The Shape card after Read shape: the diagram of orders, customer and lines, the definition in mongosh style, the field list with example values, a search by value, and the query it writes for Use in Export](docs/mongoscoop-shape.png)

- the **diagram**: the collection, and each object or list of objects inside
  its documents, shown as a box under the box that holds it. A long diagram
  scrolls in its own box, and the arrow above it hides it when you need the
  room;
- the **definition**: one block per object, with the path, the type, `always`,
  `usually` or `sometimes` filled, and a note such as the values a field takes,
  or that it is the key. **Copy** above it puts the whole definition on the
  clipboard;
- the **fields** table: the same list with example values. One click on a row
  puts that field into the search.

Pick a database and a collection, then press **Read shape**. It reads 1,000
documents — all of them when the collection is smaller, a random sample when it
is larger — and changes nothing. It is a sample, so a rare field can be absent;
press **Read shape** again for another sample.

**Search by value** starts from that list: pick a field, an operator that fits
its type (`is`, `contains`, `greater than`, `after` a date, and so on), and a
value. Add rows for more fields, and choose **all of them (AND)** or **any of
them (OR)**. A field of one of a few values offers them in a menu, and a date
field gets a date box.

**Order by** is optional: pick a field and **A to Z, small to big** or **Z to A,
big to small**, and the query sorts on that field before it takes its 1,000 rows.
Leave it at **no order** when the order does not matter.

**Use in Export** puts the `mongosh` query it wrote into the Script box, where
the person can read it, change it, save it and share it like any other script.
The query names its database with `db.getSiblingDB(...)`, because `mongosh`
otherwise starts in the database of the connection string. The card does not run
anything by itself, and it uses no model: every line comes from the documents it
read.

## Users, and who sees what

The left bar is the whole page: **Export**, **History** and **Profile** for
everyone, and **Data sources**, **Users**, **Activity** and **Settings** for an
administrator.
An administrator adds the accounts that may sign in there: a username, a
password, a type (administrator or standard user) and one or **more
groups** —
tick none and the account joins **public**. The password given here is
temporary: the user chooses a new one at the next sign-in, or in **Profile**. A username is 2 to 32 letters,
digits, dots, dashes or underscores, and one name belongs to one account. A
password needs 8 characters or more, with a letter and a digit or a symbol. A
data source is given to a
**group**, not to one person, so a whole team gets it at once and a new account
in that group gets it too. A data source can also be given to **more than one
group**, and an account in two groups sees the data sources of both. A standard user only sees the data sources of their group and their own
history; adding, editing and deleting them stays with the administrator.

One account is signed in on one browser at a time: a new sign-in ends the older
session, and that browser goes back to the sign-in page at once. The same page
watches its own session, so an idle sign-out also shows at once, not at the next
click. A click, a key or a wheel in the page counts as use, and so does a query
that is still running: a long run does not sign the browser out in the middle.

**Users** also shows the **Created** date and time of every account, and a
**Status**:
**Active**, or **Locked** after too many wrong passwords. **Unlock** in that row opens it again, and so
does a new password from the administrator.

The **Groups** table under the accounts lists every group and who is in it.
**New group** makes one, **Edit** renames it and changes who is in it, and
**Delete** removes it: its accounts join **public**, the data sources given to it
stop using it, and runs or scripts shared with it become private. A rename
follows the group everywhere: accounts, data sources, scripts and runs.
**public** is the default group and stays. Every list of tick boxes has a
**Find** box above it, and **All** / **None** buttons that work on the names in
view, so a long list is still quick to set.

**Profile** is your own account: your username, the date and time it was made,
your groups, the data sources you may export from, and a form to set your password. The name and the group are the
administrator's to set.

Every run is private by default. Its **Shared** menu can open it to the owner's
group, or to anyone signed in. A saved script has the same three choices on the
Export page: **private**, **my group**, or **public** to anyone signed in —
sharing a script lets others run it, never change it. Administrators see every
account's history.

Connections, scripts and runs saved by 1.1 have no owner, so they belong to the
administrators until one is assigned in the owner menu.

### Upgrading from 2.0.0

A data source that 2.0.0 gave to one person now belongs to that person's first
group, so the other people in that group can use it too. After the upgrade, open
each data source and untick the groups that should not have it. A source whose
person was deleted stays with the administrators.

An account that was made before 3.0.0 shows a dash for **Created**: the date was
not kept, and the page does not make one up. The Activity page starts empty on
the first start.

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

An administrator adds it under **Data sources** → **New data source**: fill in
*Name*, *Host*, *Port*, *Database*, *Auth database*, *User*, *Password*, or switch
to **Connection string** and paste the whole thing:

```
mongodb://reporting:a-long-password-here@db.internal:27017/sales?authSource=admin
```

Replica sets, `mongodb+srv://` and TLS options pass through untouched. A source
saved as one string still shows its server, database and login in the table:
they are read out of the string. A string with no `/database` has no database
to show, and that column stays empty. **Test**
runs the values, **Databases** lists what they reach, **Save** keeps them. A saved
password is reused when the box is left empty. The **Groups** tick boxes say who
may use it. A new data source starts with **public** ticked, the same way a new
account joins public; untick every box to keep it to the administrators, who see
every data source anyway.

## Run a query

Paste normal `mongosh` code in **Export** → **Script**. One function is added: `emit(rows)`
is what becomes the Excel file. A query on its own exports nothing, and `print()` goes to
**Script output**.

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
gives the column names of the preview and of the file. A line with no separator
becomes a column called `output`.

The box above **Run and make the file** picks the file type: **Excel file
(.xlsx)**, which is the default, or **CSV file (.csv)**. The run shows the first
200 rows; **Download Excel file**, or **Download CSV file**, has all of them.
Nested documents become dotted columns (`customer.name`), `ObjectId` is hex,
dates are ISO 8601 UTC, and arrays stay JSON in one cell. An Excel file keeps the
type of every cell: a code like `007` stays 007, and a whole number of more than
15 digits, like `13200001620261100021`, keeps every digit instead of `1.32E+19`.
A search in Excel finds the value itself, and a plain amount stays a number that
a sum can use. A CSV file holds plain text only, for another tool; Excel reads a
code or a long number in it as a number when it opens it, so pick Excel to keep
them. The History page marks every run **Excel** or **CSV**.

A run belongs to the server, not to the open page. Closing the page, or an idle
sign-out, does not stop it: the query finishes, the file is saved, and the run is
in **History** at the next sign-in. Only the time limit stops it.

**History** keeps the last 25 runs, each with its own **Delete**; **Delete empty
runs** and **Clear history** both ask first. An administrator sees every account's
runs, and a **Delete** there removes the run, and its file, for its owner too.

## Settings

**Settings** holds the rules for the whole server, saved in `config.json`:

- **Sign out after idle minutes** (default 5, `idle_minutes`): a browser that
  sends nothing for that long goes back to the sign-in page at once. Work in the
  page counts as use even while nothing is sent: a click, a key or a wheel says
  so once a minute, and a running query holds the sign-in open until its answer
  comes. `0` turns it off.
- **Failed sign-ins before a wait** (default 10, `signin_attempts`): after that
  many wrong passwords in fifteen minutes, the computer must wait and the
  account is locked. An administrator presses **Unlock** in **Users**, or gives
  the account a new password; a good sign-in opens it too. `0` turns it off.
- **Company name** (`company_name`): shown beside **Mongo Scoop** in the top
  bar, in the browser tab and on the sign-in page. Empty shows nothing.
- **Help address** (`help_email`): the contact under the **Sign in** button,
  for a first sign-in or an account with no access.
- **Keep history days** (default 30, `keep_days`) and **Keep runs** (default 25,
  `keep_runs`): older runs, and the runs over the count, go with their Excel
  files. `0` keeps everything.
- **Preview rows** (default 200, `preview_rows`): the rows shown under a run;
  the file keeps every row.
- **Most rows in one run** (default 1,000,000, `max_rows`): a bigger result is
  refused, so one query cannot fill the disk. `0` means no limit.
- **Keep activity log days** (default 30, `audit_days`): how long the log on the
  **Activity** page is kept. `0` keeps everything.

**Save a config backup** copies `config.json` to `backups/config-<date>.json`
beside it and says the path.

## Activity

The **Activity** page is the administrator's log of what happened on the
server: who signed in, who failed, and who added, changed or deleted an account,
a data source, a group or the history. It never holds a password. The newest
line is first, and the page is read again each time it is opened. **Clear the
log** empties it. The days kept are the **Keep activity log days** setting.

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

## Before a commit or a release

One command runs every check, from the repository root:

```bash
bash test/check.sh
```

It runs `gofmt`, `go vet ./...`, `go test ./...`, and a syntax check of
`app.js` with `bun` or `node` when one is on the machine. It stops at the first
failing step and prints `ALL CHECKS PASSED` at the end. A red line is a stop, not
a warning: nothing is committed, tagged or released while a check fails.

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
