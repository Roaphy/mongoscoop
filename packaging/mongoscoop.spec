# Copyright 2026 Ahmed Habeeb
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

Name:           mongoscoop
Version:        3.2.3
Release:        1%{?dist}
Summary:        Run a mongosh script in a browser and download the result as CSV

License:        Apache-2.0
Vendor:         Roaphy
URL:            https://github.com/Roaphy/mongoscoop
Source0:        %{name}-%{version}.tar.gz
# The static binary, built by packaging/build-rpm.sh (or by CI) and handed to
# rpmbuild as a source. That keeps a Go toolchain off the build host.
Source1:        %{name}-bin

%global debug_package %{nil}

# A static Go binary, so rpm finds no libraries to depend on; everything it
# needs is stated here instead.
AutoReq:        no
Requires:       shadow-utils
Requires(post): systemd
Requires(preun): systemd
Requires(postun): systemd
# dnf installs this when the MongoDB repository is enabled. Without it the tool
# starts and says what is missing, instead of the package refusing to install.
Suggests:       mongodb-mongosh

%description
mongoscoop is the export tool of the Roaphy platform for simple database
operations. It gives a non-technical colleague a page in their browser where they pick
a saved connection, paste or pick a JavaScript snippet and press one button. The
snippet runs through the real mongosh on this server, exactly like

  mongosh "mongodb://user:pass@host:port/?authSource=admin" --quiet query.js

and the rows it collects are handed back as a CSV download, plus a preview table
and a history of the last 25 runs.

The server listens on 127.0.0.1:8787 by default. The UI is plain HTML, comes
from the binary itself, and needs no Node, no Python and no database driver.

It is meant for a small team: an administrator adds the people who may sign in
and the connections each of them may use, a standard user only sees what was
given to them, and every export stays private until it is shared with the
owner's group or with everyone.

%prep
%autosetup -n %{name}-%{version}

%build
# nothing to build: the binary is Source1

%install
install -d %{buildroot}%{_bindir}
install -m 0755 %{SOURCE1} %{buildroot}%{_bindir}/mongoscoop

install -d %{buildroot}%{_unitdir}
install -m 0644 packaging/mongoscoop.service %{buildroot}%{_unitdir}/mongoscoop.service

install -d %{buildroot}%{_datadir}/applications
install -m 0644 packaging/mongoscoop.desktop %{buildroot}%{_datadir}/applications/mongoscoop.desktop

install -d %{buildroot}%{_datadir}/icons/hicolor/scalable/apps
install -m 0644 packaging/mongoscoop.svg %{buildroot}%{_datadir}/icons/hicolor/scalable/apps/mongoscoop.svg

install -d -m 0750 %{buildroot}%{_localstatedir}/lib/mongoscoop

%pre
getent group mongoscoop >/dev/null || groupadd -r mongoscoop
getent passwd mongoscoop >/dev/null || useradd -r -g mongoscoop \
    -d %{_localstatedir}/lib/mongoscoop -s /sbin/nologin \
    -c "mongoscoop web UI" mongoscoop
exit 0

%post
systemctl daemon-reload >/dev/null 2>&1 || :
exit 0

%preun
if [ "${1:-0}" -eq 0 ]; then
    systemctl --no-reload disable --now mongoscoop.service >/dev/null 2>&1 || :
fi
exit 0

%postun
systemctl daemon-reload >/dev/null 2>&1 || :
exit 0

%files
%license LICENSE NOTICE
%doc README.md
%{_bindir}/mongoscoop
%{_unitdir}/mongoscoop.service
%{_datadir}/applications/mongoscoop.desktop
%{_datadir}/icons/hicolor/scalable/apps/mongoscoop.svg
%dir %attr(0750,mongoscoop,mongoscoop) %{_localstatedir}/lib/mongoscoop

%changelog
* Sat Jan 02 2027 Ahmed Habeeb <ahmed@localhost> - 3.2.3-1
- Fixed: the web GUI startup check now waits up to 20 seconds for a slow
  mongosh start (#160).
- Performance: cache the mongosh check and serve GUI assets by content hash
  so the page loads faster (#158, #161).
- Changed: new Roaphy branding, refreshed README screenshots and promo video
  (#162, #167, #168, #170).
- CI: apply the Roaphy release notes standard and breaking-change release
  guard, use SHA-pinned reusable workflows, and clear lint and Trivy findings.

* Fri Dec 25 2026 Ahmed Habeeb <ahmed@localhost> - 3.2.2-1
- Security: an administrator password reset revokes active sessions (#115);
  the mongosh tarball checksum is pinned and verified (#116); the read-only
  guard is hardened against Node built-ins, escapes and global constructor
  access (#114); Kubernetes images are pinned by digest and the init
  container runs non-root without capabilities (#118).
- New: optional per-connection SSH jump host tunnels with host-key
  verification, sealed SSH secrets and loopback-only SOCKS5 proxying. Every
  run, connection test, browse and explain goes through the tunnel with no
  direct fallback (#65).
- New: built-in HTTPS with --tls and config, reverse-proxy guidance, and
  Secure cookies that follow the forwarded protocol (#10).
- New: optional bounded streaming exports (exports.streaming, off by default)
  that write rows to a private JSONL store, stop mongosh at the row limit and
  stream CSV and XLSX files; false is the kill switch (#11).
- New: /readyz readiness endpoint for Kubernetes while /healthz stays liveness
  (#117).
- Changed: the page uses one forest-green design system for its controls,
  with 36px fields and buttons, stronger contrast, visible keyboard focus
  rings, no clipped text at the right edge, and a policy flag for the
  enforced read-only setting that is distinct from a disabled control.
- Changed: Data sources and History have search, filter and count toolbars,
  each row has one actions menu, and the Run result and History use one
  direct Download button for the chosen Excel or CSV file.
- Changed: the Check plan buttons, plan card and plan warning setting are
  removed, so Shape and Summarize go directly from preview to export.
- CI: the container workflow publishes container-image.txt with the version
  and image digest beside the release assets, sets GH_REPO for the digest
  job, and the Kubernetes manifest pins the 3.2.2 image digest.
- Docs: the README describes the direct Download button and removes the plan
  check section.

* Wed Dec 23 2026 Ahmed Habeeb <ahmed@localhost> - 3.2.1-1
- Changed: run timeout and retries are set by the administrator in Settings.
  Standard users can no longer set them per run; a global Retry transient
  failures switch applies to runs and schedules, and each data source can
  still disable retries (#101).
- Changed: the Groups table matches the Users table: search, filter, count,
  fixed columns, ellipsis for long text and one actions menu on each row
  (#102).
- Changed: the Download menu has only Excel or CSV; the Markdown download
  and the saved .md copy of each run are removed (#104).
- Fixed: the default operations listener address (ops_addr) is now
  127.0.0.1:9091 instead of 127.0.0.1:9090, so it no longer conflicts
  with Prometheus.
- Fixed: the Schedule run button, the date box and the repeat list are
  locked while a script runs (#103, #105).
- Fixed: an expired job is shown as finished only after its status and
  result are saved, and the dashboard Expired counter counts it (#108).
- CI: Docker base images are pinned by multi-arch digest and the GitHub
  Actions are updated.
- Docs: the README tour video is recorded again from the 3.2.1 page.

* Wed Dec 23 2026 Ahmed Habeeb <ahmed@localhost> - 3.2.0-1
- New: the Shape card has a Summarize tab. Group rows by up to three fields,
  add Count rows, Sum, Average, Minimum and Maximum metrics, use the Search
  conditions as a filter, sort and limit the result, preview it, and send the
  generated read-only script to Export. Date groups use UTC, and week groups
  start on the day set by the administrator (#61).
- New: Settings has a Week starts on setting (Monday or Sunday) for summary
  weeks.
- New: a finished run has a column picker. Pick the columns, reorder them and
  rename the headers; the rebuilt Excel, CSV and Markdown downloads use that
  layout (#59).
- New: the server has an operations listener on loopback only. It answers
  /healthz, /readyz and /metrics, with a bearer token required for metrics. It
  reports run counts, run duration, rows, retry attempts and active jobs (#15).
- New: Export History has a Schedule run option with Once, Hourly, Daily,
  Weekly and Monthly repeats and an IANA time zone. Due runs use the same job
  queue, land in History, and a run skipped because the owner is busy is
  recorded in the Activity log. The administrator Dashboard shows workers,
  queue, jobs and schedules, with cancel for schedules (#87).
- New: every run saves a Markdown copy. One Download menu offers Excel, CSV and
  Markdown, and History shows the column count and duration for each run (#88).
- New: the Users table has row actions in a menu, filters, and a cleaner layout
  (#91).
- New: the Shape and Search menus (database, collection, sort field, field name
  and row limit) have a search box that matches any part of a name, with arrow
  keys, Enter and Escape. The Search row limit is now a choice instead of a
  fixed 1,000 rows (#77, #80, #81).
- New: static binary, Docker image and Kubernetes manifests. The image carries
  mongosh; multi-arch images are built for linux/amd64 and linux/arm64 and
  pushed to GHCR with provenance, SBOM and a keyless cosign signature. Release
  packages and the CLI binary are signed with cosign and attested. The host
  reads /etc/mongoscoop/config.json and 0600 secret files (#14).
- New: optional encrypted config backups with a user passphrase (AES-256-GCM,
  PBKDF2-HMAC-SHA256 with 210,000 iterations). Restore asks for the passphrase
  for an encrypted backup and still offers unencrypted backups (#20).
- New: startup pre-flight checks fail clearly when mongosh is missing or
  unsupported, the data folder is not writable, or the port is busy; a port
  conflict names the process that holds it. /healthz and Settings Diagnostics
  show mongosh version, data-folder status and port (#29).
- New: safe export files. A run checks free disk space before it starts, writes
  to a temporary file and renames on success, deletes partial files on failure,
  marks interrupted runs failed on startup, removes old orphan temporary files,
  and History shows the failure reason (#30).
- New: a corrupt config.json is kept as config.json.broken, the newest readable
  backup is restored automatically, the recovery is written to the activity
  log, and startup stops clearly when no backup can be read (#33).
- New: a run can override the timeout with timeout_seconds in the Export card
  or API, up to the configurable maximum (default and cap 3600 seconds), and
  the page shows the remaining time for long runs (#35).
- New: transient network errors, HTTP 429, 5xx answers and retryable MongoDB
  errors are retried up to 3 times with exponential backoff and jitter.
  Retry-After is respected, the run log shows the retry count,
  app_retry_attempts_total counts retries, and retries can be disabled for one
  run or for a data source (#36).
- New: the Activity log is a tamper-evident HMAC-SHA256 chain with seq,
  prev_hash, hash and a target for each entry. Successful exports, downloads,
  script changes, run shares, account and group changes, connection tests,
  signs-in, settings, backups and clears are recorded without passwords,
  connection strings, tokens or row data. Pruning and Clear leave a signed
  checkpoint, and audit.head.json anchors the newest entry (#64).
- New: mongoscoop audit verify checks the chain, checkpoints and head offline,
  prints a clear result and exits non-zero with the first bad entry when
  tampered (#64).
- New: Settings can forward audit events as JSON lines to syslog (UDP, TCP or
  TLS with CA and client certificate files) or an HTTPS webhook with an
  optional HMAC signature. Forwarding is off by default, uses a bounded queue
  with bounded retries, redacts secrets and row data, and never blocks sign-in,
  exports or admin actions. A Send test event button reports the result (#64).
- New: Settings has Backup passphrase and Restore passphrase boxes, a
  Diagnostics card and an Audit forwarding card. Activity shows chain state,
  checkpoint and forwarding counts.
- Changed: Shape field paths drop [] from array names and name list types
  clearly (#79).
- Changed: the file type is locked while a run is running (#75).
- CI: new tests cover deployment files, secret files, encrypted backups, config
  recovery, pre-flight checks, low-disk and failed runs, timeout caps, retries,
  audit chain integrity, redaction, forwarding and syslog certificate path
  validation.
- Docs: README.md and SECURITY.md cover Docker, Kubernetes, config paths,
  encrypted backups, config recovery, diagnostics, safe exports, retries, audit
  verification and forwarding, and release signing.

* Tue Dec 22 2026 Ahmed Habeeb <ahmed@localhost> - 3.1.4-1
- New: a failed run or connection test shows an error kind, a short title and a
  remedy. Technical details and the Activity log keep the raw error, with
  passwords hidden (#32).
- New: data sources are checked before they are saved. Each problem names the
  box and the failing part, and a save tests the connection first unless mongosh
  is missing (#34).
- New: runs and Shape reads share a bounded job queue with workers, queue limit,
  queue wait and jobs per account settings. A full queue answers with Retry-After
  (#62).
- New: the owner or an administrator can cancel a queued or running job. Cancel
  stops the mongosh process tree, frees the worker, and leaves no export file or
  history record (#62).
- New: async runs return a job id at once. The page shows the queue position and
  progress through running, building and saving, and GET /api/jobs/<id> returns
  the job result when it finishes (#63).
- New: Settings has a Run timeout seconds box (default 300, from 1 to 3600). The
  value is saved with /api/settings and shown in /api/state (#74).
- New: the page finds your active job after a reload or sign-in, shows its progress
  and Cancel run, and attaches to it when a new run is refused as busy (#74).
- Changed: the page and its files are named 3.1.4, so a browser cannot mix old and
  new files.
- Changed: Save settings now sits under Jobs and queue. A reload shows Loading...
  until the first state answer, instead of flashing Export, and the Activity log
  loads after the view switches (#74).
- Changed: a run refused because the account already has an active job answers
  with reason user_busy, so the page attaches to that job (#74).
- Fixed: raising the worker limit starts jobs already waiting in the queue.
- Fixed: GET /api/jobs lists active jobs first and waiting jobs in queue order,
  then finished jobs newest first (#73).
- CI: the end-to-end test pins mongosh to a missing test path and uses an empty
  PATH, so a host mongosh on the Windows runner cannot change the result (#72).
- CI: new tests cover error remedies, connection validation, queue limits, cancel,
  async progress, Shape queueing, queue settings, job order, active-job resume,
  loading state, Save settings placement and run timeout validation.
- Docs: SECURITY.md documents the Protect main ruleset and reviewer runbook.
  README covers error remedies, connection checks, queue settings and Cancel run.

* Tue Dec 15 2026 Ahmed Habeeb <ahmed@localhost> - 3.1.3-1
- Security: a sign-in or API request must be labelled Content-Type: application/json,
  so a form from another site that sends text/plain is refused with 415. A broken
  body gets a short "bad request", and the parser words stay in the server log.
- Security: the panel shell and app.js need a session, a folder path under /assets
  serves nothing, the security policy no longer allows inline style, and the lock
  message no longer names the exact second the lock opens.
- Security: a sign-in name over 64 characters or a password over 1024 characters
  is refused before it can grow the lock tables or the activity log, and an error
  line hides a password that holds a slash.
- Changed: the page and its files are named 3.1.3, so a browser cannot mix old and
  new files.
- Fixed: a new data source is checked when it is saved: a bad host or port is
  refused, an edit keeps the saved database and login when those boxes are empty,
  and an unknown id gives 404 instead of saving a new source under that id.
- Fixed: a script save with an unknown id gives 404, script names and run labels
  are limited to 120 characters, and a run share trims the id.
- Fixed: group names and account roles are checked on every save, a group save
  with an unknown account gives 400, and the settings lengths count characters, not
  bytes. The help address must be one address with an @ and no spaces.
- Fixed: a JSON null or empty body gives 400, read endpoints refuse other methods
  with 405, and a browser that waits for a long query is not signed out by its
  next request.
- Fixed: a failed backup restore keeps the old config in memory, two config saves
  at the same time use their own temporary file, a null database list becomes an
  empty list, and `mongoscoop run` no longer crashes when the temp folder fails.
- CI: new unit, integration and end-to-end tests cover the bad input, boundary
  values, state transitions and error paths.

* Sun Dec 13 2026 Ahmed Habeeb <ahmed@localhost> - 3.1.2-1
- Security: every answer carries a Content-Security-Policy that allows no inline
  script, and the sign-in script is its own file.
- Security: saved data source passwords are sealed on disk with a key file beside
  the config.
- Security: mongosh starts with --nodb and takes the connection string from its own
  private script, so no host and no password show in the process list.
- Security: a password must now be 12 characters or more, with a letter and a digit
  or a symbol.
- Security: a wrong username no longer answers faster than a wrong password, so the
  reply does not say which accounts exist.
- Security: the sign-in lock counts the real client behind a proxy on this machine,
  and the cookie is Secure over TLS or behind a local HTTPS proxy.
- Security: a CSV cell that begins with = or @ no longer runs as a formula in Excel.
- Security: one request may carry only one JSON value.
- Security: --token now warns that it is visible in the process list.
- Security: the page will not open an address other machines can reach while the
  login is still admin / admin.
- Changed: the page and its files are named 3.1.2, so a browser cannot mix old and
  new files.
- Fixed: `sudo mongoscoop passwd` now leaves config.json and secret.key with the
  account that owns them, so the service can read the key. Before, root made both
  and the service could not open a single saved password.
- Fixed: a config backup now copies secret.key beside it, so the backups folder
  opens its own passwords on another server.
- Fixed: the README upgrade steps for Ubuntu and Debian use dpkg -i and
  apt-get -f install, because apt-get install does nothing for the same version.
- CI: test/security.sh names every security test, and CI fails when one of them
  is deleted.
- Docs: README has a Security section that lists these rules and what they stop.

* Sat Dec 12 2026 Ahmed Habeeb <ahmed@localhost> - 3.1.1-1
- New: Settings can now restore a saved config backup. The Backup card lists
  every saved backup, newest first, with its date and time. Restoring replaces
  every account, data source and setting with those in the chosen backup, the
  config that is live now is kept as a new backup first, and everyone is
  signed out. Only an administrator can restore.
- New: the Users page has an Export CSV button beside New user. It downloads
  every account in the same order as the table, with type, groups, created
  date, password state (set or must be changed, never the password), active
  yes or no, and lock state with the time it opens. Only an administrator may
  take it.
- New: the Activity page has an Export CSV button. It downloads the same lines
  the page shows, newest first, with the same day rule, as one CSV file named
  with the date and time. Only an administrator may take it, the same rule as
  reading the log.
- New: Settings has a Lock minutes box (default 15, from 1 to 1440). It sets
  how long an account and the computer that tried it stay locked after too
  many wrong passwords, and how far back a failed try counts. The sign-in
  message now says how many minutes remain and the time it opens, and how to
  reach an administrator to unlock it now.
- New: the user form has an Active tick box, ticked by default. Unticked, the
  account cannot sign in even with the right password, and a browser that is
  signed in at that moment stops at once. Old accounts load as active, so
  nothing changes for them. Ticking the box again lets the person in.
- New: the Backup card in Settings now shows the date and time of the newest
  backup file under the safe-keep hint, or "No backup saved yet." when there is
  none. The date comes from the backup files themselves, so it stays true
  after a restart.
- Changed: the History download button now shows only the standard download
  icon, a downward arrow over a line at the bottom, for both Excel and CSV
  files. The tag beside it still says Excel or CSV, and the hover text and
  screen reader name still say what will be downloaded.
- Changed: the sign-in message for a locked account is now one clear line. It
  says the account is temporarily locked, how many minutes to try again in,
  the time it opens, and to contact an administrator to unlock it now. It no
  longer says the old computer-only words with a fixed fifteen minutes.
- Changed: the new-user form no longer makes a new group. The Add group box in
  that form is gone; a group is made only in the Groups tab, and the hint
  under the group ticks says so.
- Changed: a locked account now shows that the lock is timed, with the time it
  opens by itself. The tag reads Locked (timed) and the clock time. The
  sign-in page says the same. An administrator can press Unlock now to release
  the lock at once; the server allows only an administrator to do that. This
  is the same lock as before, shown clearly. It opens by itself after fifteen
  minutes.
- Changed: the Users table now has a button in each row to turn an account on
  or off. Activate is green, Deactivate is a quiet red ghost, and the status
  shows Active, Not active, and Locked as separate tags, so Locked (too many
  wrong passwords) is no longer mixed with Not active (turned off by an
  administrator). Your own row has no such button.
- Changed: every data source is read only now, and writing is not supported.
  The guard runs in front of every script, the Read only box in the form is
  always ticked and locked, and a save stores it that way, so no data source
  can be made writable. Reads work as before.
- Fixed: the lock message showed the opening time in UTC (ending in Z), so on
  a machine set to local time the clock looked hours wrong. It now shows the
  server machine's local time with its offset, for example
  2026-12-12T20:55:08+02:00.
- Fixed: a timed lock opened by itself on the server, but the Users page kept
  the old Locked (timed) tag and Unlock now button until the page was
  reloaded. The page now waits for the lock time in the tag, reads the state
  again one second past it, and redraws the user rows only, so a form being
  filled in is never lost.
- Fixed: a saved new account left the form titled "Edit “name”" with the
  username box locked, so adding the next person needed another click. The
  form now clears and is ready for the next account; an account that was
  edited stays open in its own name.
- Fixed: saving a new group switched the form to Edit that group, so the next
  group needed another click. The form now clears and is ready for the next
  group; a group that was edited stays open in its own name.
- Fixed: a new data source could be saved with a name only. A new source saved
  by host, port, login must now give its host, database, user and password, in
  the form and on the server. The connection-string form already carried all
  of this in one string. An edit still keeps the saved password when its box
  is empty.
- Fixed: saving a user or a group left its form open. Both forms now close
  after a save and say so on the list, the same as a data source. The saved
  user still signs in with the password you gave and chooses a new one.
- Fixed: a data source name could be very long and break the table. A name is
  now limited to 25 characters. A real password typed in a name is masked as
  *** before it is saved or shown.
- Fixed: the Users table overlapped between cells. The fixed column widths
  were too small for two status tags side by side (Active with Locked (timed),
  or Not active with Computer wait) and for four row buttons (Deactivate or
  Activate, Unlock now, Edit, Delete), so the tags ran into the buttons and
  the buttons ran past the edge and looked cut. Every cell now stays on one
  line, the table takes the width its cells need with a least width of 1120px,
  and the table box scrolls sideways on a narrow screen instead of squeezing
  the cells. A long user name or group list is cut with dots at a set width,
  and its full text stays in the hover text.
- Fixed: Unlock now opened only the account lock, so the person still got too
  many sign-in tries from this computer and had to wait fifteen minutes.
  Sign-in asks the computer first. Unlock now now also clears that account's
  tries from the computer wait. Tries for other accounts on the same computer
  stay in place.
- Fixed: saving a data source left the edit form open. The form now closes and
  the list shows that the source was saved.

* Sat Dec 12 2026 Ahmed Habeeb <ahmed@localhost> - 3.1.0-1
- New: the Shape card on the Export page. A collection has no table definition
  to read, so the card builds one from a sample of the documents: a diagram of
  the objects and the lists of objects inside them, a definition in mongosh
  style with every field, its type and whether it is always or only sometimes
  filled, and a list of the fields with example values. It says how many
  documents it read of how many there are, and it changes nothing.
- New: a database picker and a collection picker in the Shape card. They are
  read through the data source, with the login it already holds.
- New: Search by value. Pick a field, an operator that fits its type (is,
  contains, starts with, greater than, after a date, and so on), and a value. A
  field of one of a few values becomes a menu, and a date field gets a date
  box.
- New: more than one condition in the search. Add a row for each field, then
  choose all of them (AND) or any of them (OR).
- New: Order by in the search. Pick a field and a direction, and the query sorts
  on that field before it takes its 1,000 rows.
- New: Use in Export. The query the card writes goes into the Script box, where
  it can be read, changed, saved and shared like any other script.
- New: Copy puts a field or the whole script on the clipboard, and the Search by
  value card has its own Copy for the query.
- New: a run belongs to the server. Closing the page, or an idle sign-out, no
  longer stops it: the query finishes, the file is saved, and the run is in
  History at the next sign-in.
- New: the page picks the file type. The run is an Excel file unless CSV file
  (.csv) is picked, for a person who wants plain text for another tool.
- New: a printed line of comma-separated values becomes one cell per value, and
  its first line names the columns.
- New: a box on the Run card says whether the first printed line names the
  columns.
- Changed: every run makes an Excel file, so each cell keeps its type. A code
  like 007 stays 007, a whole number of more than 15 digits keeps every digit
  instead of 1.32E+19, and a plain amount stays a number that a sum can use.
- Changed: a code like 007 or 007.5 stays text, while 0.5 stays a number, so a
  code keeps its shape in the file.
- Changed: the two boxes on the Run card and the Excel-friendly setting are
  gone, because the Excel file keeps the type of every cell by itself.
- Changed: the query the Shape card writes names its database, so it reads the
  collection the card showed and not the database of the connection string.
- Changed: two scripts of one person cannot share a name, in the page and on
  the server.
- Changed: the Use in Export button moved under the code it writes, where the
  person reads it.
- Changed: a message about a script shows under its own card, not at the top of
  the page.

- Changed: the package restarts the service on an upgrade, so the browser sees
  the new pages at once.
- Changed: New user and New group stand at the top right of their section.
- Changed: the Groups title, its hint and New group stand outside the card,
  above the table, as they do for Users.
- Fixed: a query that returns no rows no longer breaks the page.
- Fixed: a long run or a long script no longer signs the browser out. A request
  that is still running holds the session open.
- Fixed: the browser stays signed in for the whole idle time, because the
  sign-in cookie is sent again on every request.
- Fixed: a scroll, a mouse move or a touch counts as use, so a short idle time
  does not sign a reader out.
- Fixed: the wait between two touches follows the idle setting: a quarter of it,
  so 1 minute gives a touch every 15 seconds.
- Fixed: the share menu lists public once, and a share to the public group shows
  as Public.
- Fixed: the Save password button sits right under its fields, with no rule
  above it.
- Docs: the README describes the Shape card, explains how to upgrade, and has
  a new screenshot of the card.
* Wed Dec 09 2026 Ahmed Habeeb <ahmed@localhost> - 3.0.0-1
- New: the Groups page. An administrator adds a group with at least one
  account, renames it, changes who is in it, and deletes it. A rename follows
  the accounts, data sources, scripts and runs that use it. A delete moves the
  accounts to public, unshares the data sources and makes their shared exports
  private. public cannot be deleted, and an empty group cannot be saved.
- New: an account locks after the wrong-password limit for that one account in
  fifteen minutes. Users shows Locked beside it and an Unlock button; a new
  password from the administrator unlocks it as well; the sign-in answer is
  423 while the account is shut.
- New: Activity is its own page in the bar for an administrator, with When,
  Who, What and Detail, the days it is kept, and Clear the log. It is read
  again each time the page is opened, and a standard user never reaches it.
- New: Users and Profile show the Created date and time of an account. An
  account from an older config shows a dash instead of a made-up date, and the
  config no longer fills one in.
- New: Settings has a Backup card for Save a config backup, beside the rules.
- New: the three tick lists (a user's groups, a data source's groups, a group's
  accounts) have a Find box and All and None buttons, and the filter is applied
  again after every redraw.
- New: a password field in the user form, and a password card in Profile that
  asks for the current password only when the account chose its own.
- Changed: a data source is shared with groups, not with people. A person can
  be in several groups and a data source can be in several groups, so an
  export is open to everyone in any of them. A source that 2.0.0 gave to one
  person now belongs to that person's first group, so the other people in that
  group can use it too, and a source whose person was deleted stays with the
  administrators. An administrator gives each data source its groups in the
  data source form or on the Groups page.
- Changed: the site name is gone, and an optional company name takes its place.
  It shows in the top bar, in the browser tab and on the sign-in page.
- Changed: the Activity log moved out of Settings into a page of its own; the
  days it is kept stay in Settings.
- Changed: on the History page the file tag comes first, then the CSV and
  Delete buttons on one line, at the same height.
- Changed: a connection string fills the server, database and login columns,
  for mongodb:// and mongodb+srv:// alike.
- Changed: an error from the user form shows inside the form, not as a page
  message.
- Changed: the sign-in page puts the company name between two rules, with one
  help line under the Sign in button that says who to ask on a first sign-in.
- Fixed: a group rename that only changed the case of the name was refused.
- Fixed: the page stopped drawing when the first activity-log read was refused,
  which happens while a password change is still owed.
- Docs: the README covers groups, the company name, the Activity page, the
  account lock, what the 2.0.0 upgrade changes, and the checks to run before a
  commit or a release.


* Mon Dec 07 2026 Ahmed Habeeb <ahmed@localhost> - 2.0.0-1
- New: accounts, in the People card. An administrator adds a person with a
  username, a temporary password, a role and an optional group; a standard user
  sees only the connections and scripts given to them and can only run them,
  while adding and editing connections stays with the administrator.
- New: every export is private to the person who ran it. Its Shared menu offers
  only me, the owner's group, or public to anyone signed in, and the CSV
  download follows the same rule, so somebody else's private export is a 404.
- New: the administrator's history lists every account's runs with a Who column
  and can download or delete them, while a standard user's Clear history only
  clears their own runs.
- New: a sign-in page in the same card as the password dialog, in place of the
  browser's Basic-auth pop-up. A signed-in browser is remembered in an HttpOnly,
  SameSite=Strict session cookie, and the header carries the name, Password and
  Sign out.
- Changed: the password dialog does both jobs. A first sign-in, or a temporary
  password handed out by an administrator, asks only for the new one; a chosen
  password has to be typed once more before it is replaced.
- Changed: selecting a saved connection shows its configuration, with the
  password in the connection string masked, instead of an empty box.
- Changed: sessions live in memory, so restarting the service signs everyone
  out, and connections, scripts and runs saved by 1.1 have no owner, so they
  belong to the administrators until they are assigned.
- Docs: the README gains a short People, and who sees what, section, and the
  upgrade note about unowned 1.1 data.
- CI: the package gate signs in through /api/login and a session cookie instead
  of Basic auth, so the RPMs and the .deb are still installed, started and
  queried against the real sign-in flow.

* Mon Dec 07 2026 Ahmed Habeeb <ahmed@localhost> - 1.1.0-1
- New: the bind and port moved out of the systemd unit into the config, as
  "bind" and "port" in config.json. The file is written on the first start and
  the unit runs a plain `mongoscoop gui --open=false`, so opening the page to the
  LAN is one edit to /var/lib/mongoscoop/config.json and a restart, with no
  drop-in. --bind/--port on the command line still override it.
- New: a connection can be tried before it is saved. Test runs the typed values
  and Databases lists what they reach; neither writes anything to the config.
- New: an Ubuntu and Debian .deb for amd64, built with dpkg-deb on ubuntu:22.04
  and installed, run and queried in CI like the RPMs, with maintainer scripts
  that create the account and its data directory, keep /var/lib/mongoscoop on
  remove and delete it on purge.
- Changed: the history keeps the last 25 runs instead of 50, every row has its
  own Delete for that run and its CSV, and "Delete empty runs" / "Clear history"
  still prune in bulk.
- Changed: the connection Name is visible in both connection modes, instead of
  hiding behind whichever mode is not selected.
- Changed: the first sign-in is admin/admin and the page blocks everything else
  until the password is changed; the new one is stored as a salted
  PBKDF2-SHA256 hash, and `mongoscoop passwd` resets it offline.
- Fixed: a config.json written by 1.0.0 has no "bind" or "port" line, so the
  documented edit to open the page to the LAN matched nothing and the service
  stayed on 127.0.0.1:8787. The start-up now writes those two settings into an
  older config file.
- Fixed: a saved connection no longer loses its stored values when the form is
  switched between host fields and a pasted connection string; the switch
  detaches into a new unsaved connection instead of emptying the saved login.
- Fixed: mongosh errors name the server they came from (host:port) and drop its
  "Connecting to:" preamble, and a probe gets 45 seconds so its own
  server-selection message shows instead of a bare timeout.
- Fixed: saving over an existing connection or script asks first instead of
  replacing it silently.
- Fixed: the CSV link and the Delete button in a history row no longer touch.
- Fixed: the release workflow checks the tag out before the notes are written, so
  a v* tag publishes the release instead of failing at that step.
- Docs: the README documents emit() as what fills the CSV, the first sign-in and
  `mongoscoop passwd`, and the config-based bind; the test instructions are gone
  and the whole file is about half its length. Install, first sign-in, the
  read-only user, a connection, a script and the network steps are short
  sections, the settings and the troubleshooting notes are tables, and the LAN
  steps end with `ss -tunlp | grep 8787` so the result is checked, not assumed.
- CI: artifacts are named per format (pkg-rpm-el8, pkg-rpm-el9, pkg-deb-22.04),
  and a v* tag attaches both formats to the release.


* Sun Dec 06 2026 Ahmed Habeeb <ahmed@localhost> - 1.0.0-1
- One package per RHEL major: el8 and el9 are built in their own containers,
  each installed, started and queried before the release is published.
- A connection can be stored as one pasted mongodb:// or mongodb+srv:// string
  instead of the host, port and login fields. The string goes to mongosh
  untouched, is never returned by /api/state (only uri_set is reported), and is
  dropped when the card is switched back to fields.
- The Run card names the script it will execute and marks the live connection
  with a green ping; Run now asks for confirmation before the query starts.
- Connection saves are validated server-side: a host is required in fields mode,
  the pasted string must start with mongodb:// or mongodb+srv:// and carry a
  host, and the reason comes back in the form under the buttons.
- Runs keep their CSV and metadata under $MONGOSCOOP_HOME/runs, newest 50, with
  the download served by id and named after the script and its start time.
- History can be pruned from the page: "Delete empty runs" drops the runs that
  exported no rows and "Clear history" drops all of them, CSVs included, through
  POST /api/runs/delete.
- README: install for el8 and el9, a read-only MongoDB user recipe, both ways of
  connecting, and LAN access behind a token.
- Tests for the pasted connection string (used as-is, fields ignored, bad schemes
  refused, secret absent from the API) next to the existing CLI, export, handler
  and live-MongoDB suites.

* Sun Dec 06 2026 Ahmed Habeeb <ahmed@localhost> - 0.2.0-1
- Renamed to mongoscoop and moved under the Roaphy platform, which is what the
  config directory, the environment variables, the service and the package name
  follow.
- Test coverage for the command line, the run history limit, the busy guard, the
  Excel BOM, script and connection endpoints, HTTP parsing edge cases, deep
  nesting, number precision, the timeout, and a live test against a real MongoDB.
- Ships test/seed.js, two sample queries and test/demo.sh so the tool can be
  tried against a throwaway database before it is installed anywhere.

* Sun Dec 06 2026 Ahmed Habeeb <ahmed@localhost> - 0.1.0-1
- First package: the browser UI, saved connections and scripts, the run history,
  the CSV download, a hardened systemd unit and a desktop entry.
