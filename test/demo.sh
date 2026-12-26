#!/bin/sh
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

#
# Prove the whole thing against a real MongoDB, without the browser:
#
#   test/demo.sh                                  # uses the compose database below
#   test/demo.sh mongodb://user:pass@host:27017/  # or a server you already have
#
# Needs mongosh and the mongoscoop binary on PATH (or MONGOSCOOP=/path/to/it).
set -eu

here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
root=$(dirname "$here")

uri=${1:-mongodb://testuser:testpass@localhost:27018/?authSource=admin}
bin=${MONGOSCOOP:-mongoscoop}

command -v mongosh >/dev/null 2>&1 || { echo "mongosh is not installed" >&2; exit 1; }
command -v "$bin" >/dev/null 2>&1 || {
    echo "mongoscoop is not on PATH; build it with: go build -o /tmp/mongoscoop ./cmd/mongoscoop" >&2
    exit 1
}

echo "== seeding"
mongosh "$uri" --quiet "$here/seed.js"

# A throwaway config: the CLI reads the same file the browser writes.
home=$(mktemp -d)
trap 'rm -rf "$home"' EXIT
cat > "$home/config.json" <<JSON
{
  "version": 1,
  "mongosh_bin": "mongosh",
  "timeout_seconds": 120,
  "connections": [
    {
      "id": "demo",
      "name": "Demo",
      "host": "localhost",
      "port": "27018",
      "database": "sales",
      "auth_database": "admin",
      "username": "testuser",
      "password": "testpass",
      "options": ""
    }
  ],
  "scripts": []
}
JSON

echo
echo "== running test/queries/paid_orders_by_month.js"
MONGOSCOOP_HOME=$home "$bin" run \
    --connection Demo \
    --script "$here/queries/paid_orders_by_month.js" \
    --out "$here/out.csv"

echo
echo "== the CSV"
head -n 5 "$here/out.csv"
echo "..."
echo "rows (with the header): $(wc -l < "$here/out.csv")"

echo
echo "== the browser UI"
echo "   MONGOSCOOP_HOME=$home $bin gui --open=false"
echo "   then open http://127.0.0.1:8787 with the 'Demo' connection"
