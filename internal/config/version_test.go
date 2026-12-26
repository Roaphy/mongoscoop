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

package config

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// repoFile reads one file of the repository, so a release test can look at the
// files that name the version.
func repoFile(t *testing.T, rel string) string {
	t.Helper()
	_, here, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot find this test file")
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(here)))
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatalf("cannot read %s: %v", rel, err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

// A release names one version everywhere. A page that asks for one version of
// its files while the binary says another is the kind of mistake a browser
// cache turns into a broken page, so the files are checked together.
func TestTheVersionIsTheSameEverywhere(t *testing.T) {
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(Version) {
		t.Fatalf("Version = %q, want a plain dotted number", Version)
	}

	spec := repoFile(t, "packaging/mongoscoop.spec")
	if got := regexp.MustCompile(`(?m)^Version:\s+(\S+)`).FindStringSubmatch(spec); got == nil || got[1] != Version {
		t.Errorf("the spec builds version %v, the code says %s", got, Version)
	}
	newest := newestChangelogEntry(spec)
	if !strings.Contains(newest, "- "+Version+"-1") {
		t.Errorf("the newest spec changelog entry is not %s-1:\n%s", Version, newest)
	}

	changelog := repoFile(t, "packaging/debian/changelog")
	if first := strings.SplitN(changelog, "\n", 2)[0]; first != "mongoscoop ("+Version+"-1) jammy; urgency=medium" {
		t.Errorf("the Debian changelog starts with %q", first)
	}

	for _, page := range []string{"internal/web/assets/index.html", "internal/web/assets/login.html"} {
		body := repoFile(t, page)
		if count := strings.Count(body, "?v="+Version+"n"); count < 2 {
			t.Errorf("%s asks for %d files at ?v=%sn, want the page and its stylesheet", page, count, Version)
		}
	}

	readme := repoFile(t, "README.md")
	for _, name := range []string{"mongoscoop-" + Version + "-1", "mongoscoop_" + Version + "_amd64.deb"} {
		if !strings.Contains(readme, name) {
			t.Errorf("the README upgrade example does not name %s", name)
		}
	}
}

// The release notes lead with Security, then read New, Changed, Fixed and Docs,
// so the same kind of change is never in two places.
func TestReleaseNotesKeepTheirOrder(t *testing.T) {
	spec := repoFile(t, "packaging/mongoscoop.spec")
	entry := newestChangelogEntry(spec)

	rank := map[string]int{"Security": 0, "New": 1, "Changed": 2, "Fixed": 3, "CI": 3, "Docs": 4}
	last := -1
	for _, line := range strings.Split(entry, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		kind := strings.SplitN(strings.TrimPrefix(line, "- "), ":", 2)[0]
		value, known := rank[kind]
		if !known {
			t.Errorf("the notes start a line with %q, want Security, New, Changed, Fixed or Docs", kind)
			continue
		}
		if value < last {
			t.Errorf("a %s line comes after a later kind: %q", kind, line)
		}
		last = value
	}
	if last < 0 {
		t.Error("the newest entry holds no release notes")
	}
}

// newestChangelogEntry is the text of the top entry of a spec changelog.
func newestChangelogEntry(spec string) string {
	index := strings.Index(spec, "%changelog")
	if index < 0 {
		return ""
	}
	rest := strings.TrimPrefix(spec[index+len("%changelog"):], "\n")
	if end := strings.Index(rest, "\n* "); end >= 0 {
		return rest[:end]
	}
	return rest
}
