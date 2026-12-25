// Copyright 2026 Roaphy
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestDockerfileVerifiesMongoshChecksum(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	hex64 := regexp.MustCompile(`[0-9a-f]{64}`)
	for _, name := range []string{"MONGOSH_SHA256_X64", "MONGOSH_SHA256_ARM64"} {
		match := regexp.MustCompile(`(?m)^ARG ` + name + `=(\S+)$`).FindStringSubmatch(text)
		if match == nil {
			t.Errorf("Dockerfile has no pinned %s", name)
			continue
		}
		if !hex64.MatchString(match[1]) {
			t.Errorf("%s = %q, want a 64-character lowercase SHA-256", name, match[1])
		}
	}
	verify := strings.Index(text, "sha256sum -c -")
	extract := strings.Index(text, "tar -xzf /tmp/mongosh.tgz")
	if verify < 0 {
		t.Fatal("Dockerfile does not verify the mongosh tarball with sha256sum -c")
	}
	if extract < 0 {
		t.Fatal("Dockerfile does not unpack the mongosh tarball")
	}
	if verify > extract {
		t.Error("Dockerfile unpacks mongosh before verifying its checksum")
	}
}
