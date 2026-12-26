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
# Build the mongoscoop RPM.
#
#   packaging/build-rpm.sh                          # build the binary here, then the RPM
#   MONGOSCOOP_BIN=dist/mongoscoop packaging/build-rpm.sh   # package an existing binary
#   RPMBUILD=/tmp/rpm packaging/build-rpm.sh            # somewhere else
#
# Needs: tar, gzip, rpm-build — and Go only when MONGOSCOOP_BIN is not given.
# On a RHEL/Rocky/Alma host: sudo dnf install -y rpm-build tar gzip
set -eu

here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
root=$(dirname "$here")
cd "$root"

# The spec is the source of truth for the version; the binary reports the same
# number so `mongoscoop --version` and `rpm -q mongoscoop` agree.
version=$(sed -n 's/^Version:[[:space:]]*//p' packaging/mongoscoop.spec | head -n 1)
[ -n "$version" ] || { echo "cannot read Version: from packaging/mongoscoop.spec" >&2; exit 1; }

name=mongoscoop
top=${RPMBUILD:-$PWD/rpmbuild}

mkdir -p "$top/SOURCES" "$top/SPECS" "$top/BUILD" "$top/BUILDROOT" "$top/RPMS" "$top/SRPMS"

binary=${MONGOSCOOP_BIN:-}
if [ -z "$binary" ]; then
    command -v go >/dev/null 2>&1 || {
        echo "go is not installed; set MONGOSCOOP_BIN to a linux/amd64 binary" >&2
        exit 1
    }
    echo "building the binary"
    CGO_ENABLED=0 go build -trimpath \
        -ldflags "-s -w -X main.version=$version" \
        -o "$top/mongoscoop" ./cmd/mongoscoop
    binary=$top/mongoscoop
fi
[ -f "$binary" ] || { echo "no binary at $binary" >&2; exit 1; }

# Only what the spec installs: the sources of the Go program are not needed in
# the package, the binary is Source1.
tar czf "$top/SOURCES/$name-$version.tar.gz" \
    --transform "s,^\.,$name-$version," \
    ./packaging ./LICENSE ./NOTICE ./README.md
cp "$binary" "$top/SOURCES/$name-bin"
chmod 0755 "$top/SOURCES/$name-bin"

cp packaging/mongoscoop.spec "$top/SPECS/$name.spec"
rpmbuild -bb "$top/SPECS/$name.spec" \
    --define "_topdir $top" \
    --define "_sourcedir $top/SOURCES"

echo
echo "built:"
find "$top/RPMS" -name "$name-*.rpm" -print
