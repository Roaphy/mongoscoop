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
# Build the mongoscoop .deb (amd64) for Ubuntu and Debian.
#
#   packaging/build-deb.sh                                 # build the binary here, then the deb
#   MONGOSCOOP_BIN=dist/mongoscoop packaging/build-deb.sh   # package an existing binary
#   DEB_OUT=/tmp/debs packaging/build-deb.sh                # somewhere else
#
# Needs: dpkg-deb and gzip — and Go only when MONGOSCOOP_BIN is not given.
# On Debian/Ubuntu: sudo apt-get install -y dpkg-dev gzip
# The .deb is assembled by hand, so debhelper and a source tree are not needed
# and the Go toolchain never has to be installed on the build host.
set -eu

here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
root=$(dirname "$here")
cd "$root"

# The spec stays the one place the version lives: `mongoscoop --version`,
# `rpm -q mongoscoop` and `dpkg -s mongoscoop` must all say the same number.
version=$(sed -n 's/^Version:[[:space:]]*//p' packaging/mongoscoop.spec | head -n 1)
[ -n "$version" ] || { echo "cannot read Version: from packaging/mongoscoop.spec" >&2; exit 1; }

name=mongoscoop
arch=${DEB_ARCH:-amd64}
out=${DEB_OUT:-$PWD/dist}
stage=${DEB_STAGE:-$PWD/debroot/${name}_${version}_${arch}}

command -v dpkg-deb >/dev/null 2>&1 || {
    echo "dpkg-deb is not installed; run this on Debian or Ubuntu (apt-get install -y dpkg-dev)" >&2
    exit 1
}

binary=${MONGOSCOOP_BIN:-}
if [ -z "$binary" ]; then
    command -v go >/dev/null 2>&1 || {
        echo "go is not installed; set MONGOSCOOP_BIN to a linux/amd64 binary" >&2
        exit 1
    }
    echo "building the binary"
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
        -ldflags "-s -w -X main.version=$version" \
        -o "$PWD/debroot/mongoscoop" ./cmd/mongoscoop
    binary=$PWD/debroot/mongoscoop
fi
[ -f "$binary" ] || { echo "no binary at $binary" >&2; exit 1; }

rm -rf "$stage"
mkdir -p "$stage/DEBIAN" \
    "$stage/usr/bin" \
    "$stage/lib/systemd/system" \
    "$stage/usr/share/applications" \
    "$stage/usr/share/icons/hicolor/scalable/apps" \
    "$stage/usr/share/doc/$name"

install -m 0755 "$binary" "$stage/usr/bin/$name"
install -m 0644 packaging/mongoscoop.service "$stage/lib/systemd/system/$name.service"
install -m 0644 packaging/mongoscoop.desktop "$stage/usr/share/applications/$name.desktop"
install -m 0644 packaging/mongoscoop.svg "$stage/usr/share/icons/hicolor/scalable/apps/$name.svg"
install -m 0644 packaging/debian/copyright "$stage/usr/share/doc/$name/copyright"
install -m 0644 README.md "$stage/usr/share/doc/$name/README.md"
install -m 0644 LICENSE "$stage/usr/share/doc/$name/LICENSE"
install -m 0644 NOTICE "$stage/usr/share/doc/$name/NOTICE"

# The versions in these files come from the spec as well, so a bump only has to
# happen in one place.
sed "s/@VERSION@/$version/" packaging/debian/changelog | gzip -9n > "$stage/usr/share/doc/$name/changelog.Debian.gz"
chmod 0644 "$stage/usr/share/doc/$name/changelog.Debian.gz"

size=$(du -sk "$stage" | cut -f1)
sed -e "s/@VERSION@/$version/" -e "s/@ARCH@/$arch/" -e "s/@INSTALLED_SIZE@/$size/" \
    packaging/debian/control > "$stage/DEBIAN/control"

for script in postinst prerm postrm; do
    install -m 0755 "packaging/debian/$script" "$stage/DEBIAN/$script"
done

mkdir -p "$out"
deb=$out/${name}_${version}_${arch}.deb
dpkg-deb --build --root-owner-group "$stage" "$deb"

echo
echo "built:"
echo "$deb"
