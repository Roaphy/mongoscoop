Name:           mongoscoop
Version:        1.1.0
Release:        1%{?dist}
Summary:        Run a mongosh script in a browser and download the result as CSV

License:        MIT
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
%license LICENSE
%doc README.md
%{_bindir}/mongoscoop
%{_unitdir}/mongoscoop.service
%{_datadir}/applications/mongoscoop.desktop
%{_datadir}/icons/hicolor/scalable/apps/mongoscoop.svg
%dir %attr(0750,mongoscoop,mongoscoop) %{_localstatedir}/lib/mongoscoop

%changelog
* Sun Dec 06 2026 Ahmed Habeeb <ahmed@localhost> - 1.1.0-1
- Where the page listens is now in the config instead of the unit file: the GUI
  reads "bind" and "port" from config.json (written on the first start) and the
  packaged unit no longer passes --bind/--port, so opening it to the LAN is one
  edit to /var/lib/mongoscoop/config.json and a restart, with no drop-in.
  --bind/--port on the command line still override the file.
- The first sign-in is admin/admin; the page blocks everything else until the
  password is changed, and the new one is stored as a salted PBKDF2-SHA256 hash
  in the config. A LAN bind no longer needs a plaintext MONGOSCOOP_TOKEN in the
  systemd unit; `mongoscoop passwd` resets the password offline.
- README: the first sign-in, the forced change, resetting with `mongoscoop
  passwd`, and the stored hash are documented next to the LAN bind.
- Ubuntu and Debian package: one mongoscoop_<version>_amd64.deb, assembled with
  dpkg-deb on ubuntu:22.04 and installed, run and asked for its state in CI the
  same way the RPMs are.
- The deb uses the layout of the RPM (binary, systemd unit, desktop entry, icon)
  and its maintainer scripts create the mongoscoop account and its data
  directory, keep /var/lib/mongoscoop on remove and delete it on purge.
- CI artifacts are named per format and per release: pkg-rpm-el8, pkg-rpm-el9 and
  pkg-deb-22.04, and a v* tag attaches both formats to the release.
- README: install steps for RHEL 8/9 and Ubuntu 22.04/24.04 or Debian 12,
  including where mongosh comes from on each.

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
