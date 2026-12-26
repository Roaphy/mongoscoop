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

# Install the 3.1.0 build on the VM and start a second copy for the demo.
# The pkill pattern cannot match this script's own command line: the whole
# command is "bash /tmp/mcs/deploy.sh".
set -u
M=/tmp/mcs
pkill -f "mongoscoop-3.1.0 --config" 2>/dev/null
sleep 1
if [ ! -f /root/mongoscoop-3.0.0.bak ] || /root/mongoscoop-3.0.0.bak --version | grep -q 3.1.0; then
  :
fi
if ! grep -q 3.0.0 <<<"$(/root/mongoscoop-3.0.0.bak --version 2>/dev/null)"; then
  cp -a /usr/bin/mongoscoop /root/mongoscoop-3.0.0.bak
fi
install -m 0755 "$M/mongoscoop-3.1.0" /usr/bin/mongoscoop
systemctl restart mongoscoop
sleep 2
echo "service: $(systemctl is-active mongoscoop)"
echo "installed: $(/usr/bin/mongoscoop --version)"
echo "page: $(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8787/)"
echo "index card: $(curl -s http://127.0.0.1:8787/ | grep -c shape-card)"
echo "app.js hooks: $(curl -s http://127.0.0.1:8787/assets/app.js | grep -c loadShapeDatabases)"
echo "backup: $(/root/mongoscoop-3.0.0.bak --version)"

MONGOSCOOP_HOME=$M/home nohup "$M/mongoscoop-3.1.0" --config "$M/config.json" --token Test1234 --port 8788 --open=false >"$M/app.log" 2>&1 &
sleep 2
echo "demo page: $(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8788/login)"
