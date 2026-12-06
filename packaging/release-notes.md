**mongoscoop {{version}}** — MongoDB queries to CSV in a browser, for people who do not use a shell.

## What it does

One static Go binary that serves a small web page on the server and runs `mongosh` for it. A colleague picks a saved connection, pastes or picks a JavaScript snippet, presses **Run and make the CSV**, and downloads the result. Connections and scripts are stored once, and the last 50 runs stay available as CSVs. There is no database driver, no Node and no Python on the host, and every query runs through the real `mongosh`, exactly as you would run it by hand.

## What's new in {{version}}

{{changes}}

## Install

```bash
# RHEL, Rocky or Alma 9
sudo dnf -y install ./mongoscoop-{{version}}-1.el9.x86_64.rpm

# RHEL, Rocky or Alma 8
sudo dnf -y install ./mongoscoop-{{version}}-1.el8.x86_64.rpm

# Ubuntu 22.04/24.04 or Debian 12
sudo apt-get install -y ./mongoscoop_{{version}}_amd64.deb

sudo systemctl enable --now mongoscoop
```

It listens on `127.0.0.1:8787`. It needs `mongosh` on the same host and a **read-only** MongoDB user for the connection; the README covers both, the connection-string option, and opening the page to the LAN behind a password.
