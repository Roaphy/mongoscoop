#!/bin/bash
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

# End-to-end test of the Shape card on the VM, against the data source the real
# service already uses. It runs a second copy on 8788 with a config of its own,
# so the running service and its config are not touched.
set -u
M=/tmp/mcs
mkdir -p "$M/home"
export MONGOSCOOP_HOME=$M/home
rm -f "$M/config.json" "$M/cookies" "$M/shape.json" "$M/colls.json"
nohup "$M/mongoscoop-3.1.0" --config "$M/config.json" --token Test1234 --port 8788 --open=false >"$M/app.log" 2>&1 &
sleep 2
echo "--- version: $("$M/mongoscoop-3.1.0" --version)"

curl -s -c "$M/cookies" -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"Test1234"}' http://127.0.0.1:8788/api/login >/dev/null

python3 - >"$M/body.json" <<'PY'
import json
cfg = json.load(open('/var/lib/mongoscoop/config.json'))
conn = [c for c in cfg.get('connections', []) if c.get('password') or c.get('uri')][0]
body = {k: conn.get(k, '') for k in ('host', 'port', 'database', 'auth_database', 'username', 'password', 'options')}
body['name'] = 'shape test'
body['uri'] = conn.get('uri', '') or conn.get('uri_string', '')
body['mode'] = 'uri' if body['uri'] else 'fields'
body['groups'] = ['public']
print(json.dumps(body))
PY

curl -s -b "$M/cookies" -H 'Content-Type: application/json' -d @"$M/body.json" \
  http://127.0.0.1:8788/api/connection >"$M/conn.json"
ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("id",""))' "$M/conn.json")
echo "--- connection: $ID"

echo "--- databases"
curl -s -b "$M/cookies" -H 'Content-Type: application/json' \
  -d "{\"connection_id\":\"$ID\",\"database\":\"\"}" http://127.0.0.1:8788/api/shape/browse; echo

curl -s -b "$M/cookies" -H 'Content-Type: application/json' \
  -d "{\"connection_id\":\"$ID\",\"database\":\"sales\"}" http://127.0.0.1:8788/api/shape/browse >"$M/colls.json"
echo "--- collections"
cat "$M/colls.json"; echo

COLL=$(python3 - "$M/colls.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
cols = d.get('collections', [])
print('orders' if 'orders' in cols else (cols[0] if cols else ''))
PY
)
echo "--- shape of $COLL"

curl -s -b "$M/cookies" -H 'Content-Type: application/json' \
  -d "{\"connection_id\":\"$ID\",\"database\":\"sales\",\"collection\":\"$COLL\",\"size\":1000}" \
  http://127.0.0.1:8788/api/shape >"$M/shape.json"

python3 - <<'PY'
import json
d = json.load(open('/tmp/mcs/shape.json'))
if not d.get('ok'):
    print('ERROR:', d.get('error'))
else:
    s = d['shape']
    print('sampled', s['sampled'], 'of', s['total'], '| shapes', s['shapes'], '| fields', len(s['fields']))
    print()
    print(s['ddl'])
    print('blocks:', [b['name'] for b in s['blocks']])
PY
