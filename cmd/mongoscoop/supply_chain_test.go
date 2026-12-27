// Copyright 2026 Ahmed Habeeb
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

func repoFile(t *testing.T, parts ...string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func TestCosignWorkflowsPinV3(t *testing.T) {
	for _, name := range []string{"container.yml", "packages.yml"} {
		text := repoFile(t, ".github", "workflows", name)
		if !strings.Contains(text, "cosign-release: 'v3.1.7'") {
			t.Errorf("%s does not pin cosign v3.1.7", name)
		}
		if strings.Contains(text, "v2.6.6") {
			t.Errorf("%s still names cosign v2.6.6", name)
		}
		if !strings.Contains(text, "sigstore/cosign-installer@881c63bd87e38389154debd8331404ce7ca8a3ab # v4.1.4") {
			t.Errorf("%s does not use the pinned cosign-installer action", name)
		}
	}
}

func TestCosignV3TestWorkflow(t *testing.T) {
	text := repoFile(t, ".github", "workflows", "cosign-v3-test.yml")
	if !strings.Contains(text, "on:\n  workflow_dispatch:\n\npermissions: read-all\n") {
		t.Error("cosign-v3-test.yml must run on workflow_dispatch only, with read-all top-level permissions")
	}
	if regexp.MustCompile(`(?m)^  (push|pull_request|schedule|tags):`).MatchString(text) {
		t.Error("cosign-v3-test.yml has an extra trigger")
	}
	for _, want := range []string{
		"cosign-release: 'v3.1.7'",
		"cosign-release: 'v2.6.6'",
		"SCRATCH_TAG: cosign-v3-test",
		"${{ env.SCRATCH_TAG }}",
		"cosign sign-blob --yes --bundle",
		"cosign sign --yes",
		"cosign verify-blob",
		"cosign verify ",
		"--new-bundle-format",
		"--experimental-oci11",
		"--certificate-identity-regexp",
		"--certificate-oidc-issuer",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("cosign-v3-test.yml is missing %q", want)
		}
	}
	if strings.Contains(text, ":latest") || strings.Contains(text, "v*") {
		t.Error("cosign-v3-test.yml must not use a release or latest tag")
	}
	uses := regexp.MustCompile(`(?m)^\s*(?:-\s*)?uses:\s*(\S+)`)
	pinned := regexp.MustCompile(`@[0-9a-f]{40}$`)
	for _, match := range uses.FindAllStringSubmatch(text, -1) {
		if !pinned.MatchString(match[1]) {
			t.Errorf("action %q is not pinned to a full commit SHA", match[1])
		}
	}
}

func TestDocsDescribeCosignV3Verification(t *testing.T) {
	// Release verification is maintainer and operator material, so it lives
	// in SECURITY.md; the README stays focused on end users.
	readme := repoFile(t, "README.md")
	if strings.Contains(readme, "cosign verify") {
		t.Error("README.md still repeats the release verification commands")
	}
	security := repoFile(t, "SECURITY.md")
	for _, want := range []string{
		"cosign verify ghcr.io/roaphy/mongoscoop@<digest>",
		"cosign verify-blob ./mongoscoop --bundle ./mongoscoop.bundle",
		"--certificate-identity-regexp 'https://github.com/Roaphy/mongoscoop/'",
		"--certificate-oidc-issuer https://token.actions.githubusercontent.com",
		"Cosign v3.1.7",
		"cosign-v3-test.yml",
		"cosign-v3-test",
		"--new-bundle-format",
		"--experimental-oci11",
		"#verifying-a-release",
	} {
		if !strings.Contains(security, want) {
			t.Errorf("SECURITY.md is missing %q", want)
		}
	}
}
