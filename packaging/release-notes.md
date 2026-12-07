**mongoscoop {{version}}** — MongoDB queries to CSV in a browser, for people who do not use a shell.

## What it does

One static Go binary that serves a small web page on the server and runs `mongosh` for it. A colleague picks a saved connection, pastes or picks a JavaScript snippet, presses **Run and make the CSV**, and downloads the result. Connections and scripts are stored once, and the last 25 runs stay available as CSVs. There is no database driver, no Node and no Python on the host, and every query runs through the real `mongosh`, exactly as you would run it by hand.

## What's new in {{version}}

{{changes}}

The packages for RHEL 8, RHEL 9 and Ubuntu 22.04 are attached to this release;
the README covers installing them, `mongosh`, and a read-only MongoDB user.
