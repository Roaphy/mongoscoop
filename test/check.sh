#!/usr/bin/env bash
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

# Every check that has to pass before a commit or a release.
#
#   bash test/check.sh
#
# It stops at the first failing step and says which one it was. A red line is a
# stop, not a warning: nothing is committed, tagged or released with one.
set -euo pipefail
cd "$(dirname "$0")/.."

echo "== gofmt"
unformatted=$(gofmt -l ./cmd ./internal)
if [ -n "$unformatted" ]; then
  echo "these files need gofmt:"
  echo "$unformatted"
  echo "FAILED: gofmt"
  exit 1
fi
echo "ok"

# The version lives in the spec and in the code. They must agree, or an install
# reports one version and `mongoscoop --version` reports another.
echo "== version"
packaged=$(awk '/^Version:[[:space:]]*/ { sub(/^Version:[[:space:]]*/, ""); print; exit }' packaging/mongoscoop.spec)
coded=$(sed -n 's/^const Version = "\(.*\)"$/\1/p' internal/config/config.go)
if [ -z "$packaged" ] || [ -z "$coded" ]; then
  echo "FAILED: cannot read the version (spec '$packaged', code '$coded')"
  exit 1
fi
if [ "$packaged" != "$coded" ]; then
  echo "FAILED: the spec says $packaged but the code says $coded"
  exit 1
fi
echo "ok: $packaged"

echo "== go vet"
go vet ./...
echo "ok"

echo "== go test"
go test ./...
echo "ok"

# The security tests, named one by one, so the security part cannot shrink
# without a line in a file saying so. `go test ./...` above has just run them;
# run `bash test/security.sh` alone to run only those.
echo "== security tests"
bash test/security.sh --list-only
echo "ok"

# The page is plain JavaScript with no build step, so its syntax is checked with
# whatever runtime this machine has. Without one, the step is skipped out loud.
echo "== app.js syntax"
SCRIPT=internal/web/assets/app.js
SYNTAX="new Function(require('fs').readFileSync('$SCRIPT','utf8')); console.log('ok')"
if command -v bun >/dev/null 2>&1; then
  bun -e "$SYNTAX"
elif [ -n "${FREEBUFF_BUN:-}" ] && [ -x "$FREEBUFF_BUN" ]; then
  "$FREEBUFF_BUN" -e "$SYNTAX"
elif command -v node >/dev/null 2>&1; then
  node -e "$SYNTAX"
else
  echo "SKIPPED: no bun or node on this machine"
fi

echo
echo "ALL CHECKS PASSED"
