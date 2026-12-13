# mongoscoop

*scoop the data out, hand it over.*

[![packages](https://github.com/Roaphy/mongoscoop/actions/workflows/packages.yml/badge.svg)](https://github.com/Roaphy/mongoscoop/actions/workflows/packages.yml)
[![latest release](https://img.shields.io/github/v/release/Roaphy/mongoscoop?display_name=tag&sort=semver)](https://github.com/Roaphy/mongoscoop/releases/latest)

Export MongoDB query results to an Excel file from a browser page instead of a
shell: pick a saved connection, run a `mongosh` script, download the rows as an
`.xlsx` file. One static Go binary — no Node, no driver, no Python.

https://github.com/user-attachments/assets/2d2ea0a4-4fb0-4f45-8bbf-cbfb8d85cbe8

*A 32-second tour of the page: pick a data source, read the shape of one
collection, build a search by clicking, make the Excel file, then the history,
the users and the settings.*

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
sudo dnf -y upgrade ./mongoscoop-3.1.2-1.el9.x86_64.rpm

# Ubuntu 22.04+ / Debian 12
sudo apt-get install -y ./mongoscoop_3.1.2_amd64.deb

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

## First sign-in

Open `http://127.0.0.1:8787` and sign in as `admin` / `admin`. It asks for a new
password and serves nothing else until you set one. Forgot it?

```bash
sudo -u mongoscoop /usr/bin/mongoscoop passwd --config /var/lib/mongoscoop/config.json
sudo systemctl restart mongoscoop
```

A new password needs 12 characters or more, with a letter and a digit or a
symbol.

## Security

Mongo Scoop runs on a reporting server that holds production data. It is built
so the data stays in and the passwords stay out of sight, without a new database,
a new agent or a new service to guard.

- **Read only by design.** Every script runs behind a write guard that stops
  insert, update, delete, drop, `$out`, `$merge` and the admin commands, even
  when the MongoDB login may write. A read-only login makes it stronger still.
- **No password in the process list.** mongosh starts with `--nodb` and reads
  the connection string from its own file, which only the service account can
  read, so `ps` shows no host and no password.
- **No password in clear text on disk.** `config.json` holds the data source
  passwords sealed, with `secret.key` beside it; both belong to the service
  account and to nobody else. Keep `secret.key` with the config: without it the
  saved passwords must be typed again. Prefer `MONGOSCOOP_TOKEN` or
  `mongoscoop passwd` over `--token`, which the command only warns about.
- **Strict browser rules.** Every answer carries a Content-Security-Policy with
  no inline script, no framing by another site, and no MIME guessing. The
  sign-in page loads one small file of its own, so the rule needs no exception.
- **A sign-in that resists guessing.** A password needs 12 characters. A wrong
  name answers in the same time as a wrong password, so the page does not say
  which accounts exist. Too many tries lock the account and the computer, the
  message says when it opens, and an administrator can open it now. One session
  per account, an idle sign-out, and a `Secure` cookie over TLS.
- **A record of who did what.** The Activity page lists every sign-in, change,
  export and refused try, and an administrator can take it as a CSV file.
- **Safe defaults.** The page refuses to open an address other machines can
  reach while the login is still `admin` / `admin`. Every API call needs a
  session, a write from another site is refused, and no answer is cached.
- **Exports that cannot run code.** A CSV cell that begins with `=`, `@`, a tab
  or a return is written with a leading apostrophe, so Excel shows the text and
  runs nothing. The Excel file holds text cells only.
- **Behind a proxy,** the sign-in lock reads the real client from
  `X-Forwarded-For`, and `X-Forwarded-Proto: https` makes the cookie `Secure`.
  Both are read only when the request comes from this machine.
- **Checked against OWASP.** The code was reviewed against the OWASP Top 10 and
  the OWASP ASVS. Every gap found is fixed and covered by a test, so a later
  change cannot quietly bring it back.

## Shape: the table definition MongoDB does not give you

MongoDB has no schema to read. Every document can hold its own fields, so a
person who knows tables opens a collection and finds nothing to look at. The
**Shape** card on the Export page reads one collection and writes the definition
for you: the objects, the fields, the types, the values, and a search built from
them. One click, no model, no guesswork.

![The Shape card after Read shape: the diagram of orders, customer and lines, the definition in mongosh style, the field list with example values, a search by value, and the query it writes for Use in Export](docs/mongoscoop-shape.png)

### How it reads a collection

1. **It counts.** `estimatedDocumentCount()` says how many documents there are,
   so the page can say "240 documents" before it reads one.
2. **It takes a sample.** A collection of 1,000 documents or fewer is read in
   full. A larger one is read with `$sample`, so the 1,000 documents are spread
   over the whole collection and not taken from the first page. The cap is
   5,000.
3. **It walks every path.** Each document is walked five levels deep, and every
   path is counted: `customer.name`, `lines[].sku`, and so on. An object, or a
   list of objects, becomes a box of its own.
4. **It measures how full each field is.** A field seen in every sampled
   document is `always`; in 80% or more, `usually`; below that, `sometimes`. A
   field that is null or empty is noted with its count.
5. **It picks the type.** The most common type wins. A second type that covers
   at least a tenth of the sample makes the field `text or number`, with a note,
   so a mixed field is shown and not hidden.
6. **It finds the menus.** A text field with 20 different values or fewer
   becomes `choice(n)`, and the search offers those values in a menu instead of
   a text box.
7. **It draws the boxes.** The collection is the top box, and every object and
   list of objects sits under the box that holds it.
8. **It writes the definition.** One block per box, in columns: path, type,
   `always` / `usually` / `sometimes`, and a note — the values a field takes,
   that it is the key, or that it holds two types.

The header of the definition says what it read: "sampled 1,000 of 240,512
documents on 12 Dec 2026 14:20", or "read all 240 documents". When the sample
holds more than one document shape, it says how many.

### What you get

- the **diagram** — the collection and the objects inside it, one box under
  another. A long diagram scrolls in its own box, and the arrow above it hides
  it when you need the room;
- the **definition** — the whole collection in mongosh style. **Copy** puts it
  on the clipboard, ready for a ticket, a wiki page or a review;
- the **fields** table — the same list with example values. One click on a row
  puts that field into the search.

### Search by value

The search is built from the definition, so it offers only what the collection
really holds. Pick a field, and the operators follow its type: `is`,
`contains`, `starts with` and `is not` for text, `greater than` and `less than`
for a number, `on`, `after` and `before` for a date, and `is empty` for any
field. A `choice` field offers its values in a menu, and a date field gets a
date box.

Add a row for each field you want, and join them with **all of them (AND)** or
**any of them (OR)**. **Order by** sorts on a field before the limit is taken,
so the 1,000 rows are the first of that order and not a random 1,000.

### The query it writes

**Use in Export** puts the query into the Script box, where it can be read,
changed, saved and shared like any other script:

```javascript
// sales.orders — from a sample of 240 documents
const database = db.getSiblingDB("sales");
const query = { "status": "paid" };
const rows = database.getCollection("orders")
  .find(query, { _id: 0 })
  .limit(1000)
  .toArray();

emit(rows);
```

The database is named with `db.getSiblingDB(...)`, because `mongosh` otherwise
starts in the database of the connection string, and the query would read
nothing.

### What it never does

- It never writes: no update, no insert, no delete. The card only reads.
- It uses no model and no outside service. Every line comes from the documents
  it read, so the same collection gives the same definition.
- It keeps no value of a field whose name looks like a password, a secret, a
  token or an API key.
- It is a sample. A rare field can be absent from one read; press **Read shape**
  again for another sample.

## The MongoDB user

Use a read-only login. The tool stops writes itself for now (see below), and a
login that cannot write at all is stronger still: a script is code, so it can
only do what its login may do.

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

Every data source is **read only** for now, and writing is not supported.
Mongo Scoop stops the write commands in `mongosh`, before your script runs, so
even a powerful login cannot change the data through this tool. The **Read
only** box in the form is always ticked, and a save stores it that way. Reads
work as before.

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
  many wrong passwords within the lock window, the computer must wait and the
  account is locked. An administrator presses **Unlock** in **Users**, or gives
  the account a new password; a good sign-in opens it too. `0` turns it off.
- **Lock minutes** (default 15, `signin_lock_minutes`): how long a lock lasts,
  and how far back a failed try counts. After the given number of wrong
  passwords inside this window, the account and the computer that tried it
  stay locked until the oldest try that reached the limit leaves the window,
  then it opens by itself. The sign-in message says how many minutes remain
  and the time it opens. An administrator can press **Unlock now** in
  **Users** to release a lock at once.
- **Active** (default on): the tick box in the user form. Unticked, the account
  cannot sign in, even with the right password, and a browser that is signed
  in at that moment stops at once. It does not delete anything. Ticking it
  again lets the person in.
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
beside it, says the path, and the card shows the date and time of the latest
backup under the hint (or “No backup saved yet.”).

**Restore backup** puts one of the saved copies back: pick it in the list and
confirm. Every account, data source and setting returns to that moment, and
everyone is signed out. The config that is live now is kept as a new backup
first, so a restore can be undone by restoring that copy. Only an
administrator can restore, and a file that is not a config changes nothing.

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
a time. Every data source is read only for now, so the tool itself stops a write
before the script runs. A read-only login is a second wall behind it, and the
"Are you sure?" prompt is only a reminder, not a permission check. The password
is passed to `mongosh` in its
command line, so `ps` on the host can see it during a run: another reason for a
read-only login.

It makes no network calls of its own: the only outbound connection is the
`mongosh` process talking to the server you configured. There is no telemetry and
no update check. The page itself is plain HTTP with no TLS, so keep it on
loopback or put it behind a reverse proxy that terminates TLS.

## Licence

MIT © 2026 Roaphy — see [LICENSE](LICENSE).
