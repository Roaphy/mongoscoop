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

var (
	imageLinePattern = regexp.MustCompile(`(?m)^\s*image:\s*(\S+)\s*$`)
	digestOnlyImage  = regexp.MustCompile(`^([^@\s]+)@sha256:[0-9a-f]{64}$`)
)

// TestKubernetesManifestsPinImagesByDigest is the CI manifest check for #118:
// every image in deploy/kubernetes must be pinned to a full sha256 digest, with
// no mutable tag. It runs as part of `go test ./...` in the test workflow.
func TestKubernetesManifestsPinImagesByDigest(t *testing.T) {
	root := filepath.Join("..", "..", "deploy", "kubernetes")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	images := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext != ".yaml" && ext != ".yml" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range imageLinePattern.FindAllStringSubmatch(string(data), -1) {
			image := match[1]
			images++
			digest := digestOnlyImage.FindStringSubmatch(image)
			if digest == nil {
				t.Errorf("%s uses mutable or unpinned image %q; pin it as name@sha256:<64 hex>", entry.Name(), image)
				continue
			}
			name := digest[1]
			last := name
			if slash := strings.LastIndex(name, "/"); slash >= 0 {
				last = name[slash+1:]
			}
			if strings.Contains(last, ":") || strings.HasSuffix(last, ":latest") {
				t.Errorf("%s uses a tag beside the digest: %q; use the digest only", entry.Name(), image)
			}
		}
	}
	if images == 0 {
		t.Fatal("no image lines found in deploy/kubernetes")
	}
	if images < 2 {
		t.Errorf("found %d pinned image(s), want at least the app and init containers", images)
	}
}

// The init container copies secrets and config into the data folder. It must
// run as the non-root service account without added capabilities; fsGroup
// 10001 gives it write access to the volumes.
func TestKubernetesInitContainerDropsRootAndCapabilities(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "deploy", "kubernetes", "deployment.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{
		"runAsNonRoot: true",
		"runAsUser: 10001",
		"fsGroup: 10001",
		"name: seed-config-and-secrets",
		"drop: [\"ALL\"]",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("deployment.yaml lacks %q", want)
		}
	}
	for _, forbidden := range []string{"runAsUser: 0", "CHOWN", "DAC_OVERRIDE", "FOWNER", "chown "} {
		if strings.Contains(text, forbidden) {
			t.Errorf("deployment.yaml still holds root init-container escape %q", forbidden)
		}
	}
	// The source secret is mounted only in the init container and copied into
	// private 0600 files in the memory-backed emptyDir.
	initStart := strings.Index(text, "initContainers:")
	if initStart < 0 {
		t.Fatal("deployment.yaml has no initContainers")
	}
	mainStart := strings.Index(text[initStart:], "\n      containers:")
	if mainStart < 0 {
		t.Fatal("deployment.yaml has no main containers after the init container")
	}
	initBlock := text[initStart : initStart+mainStart]
	if !strings.Contains(initBlock, "runAsUser: 10001") {
		t.Error("the init container does not explicitly run as user 10001")
	}
	if !strings.Contains(initBlock, "install -m 0600 /run/secrets-src/token /run/secrets/mongoscoop/token") {
		t.Error("the init container does not copy the token with mode 0600")
	}
}
