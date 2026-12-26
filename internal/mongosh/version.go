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

package mongosh

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// MinSSHVersion is the first mongosh release with the Node driver SOCKS5
// proxy options (proxyHost, proxyPort, proxyUsername, proxyPassword).
const MinSSHVersion = "1.1.8"

var versionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// RequireVersion checks that the mongosh binary is at least minimum. It is used
// before an SSH tunnel is opened; direct connections keep the older preflight
// minimum.
func RequireVersion(ctx context.Context, bin, minimum string) error {
	bin = strings.TrimSpace(bin)
	if bin == "" {
		bin = "mongosh"
	}
	out, err := exec.CommandContext(ctx, bin, "--version").CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) || strings.Contains(strings.ToLower(err.Error()), "executable file not found") || strings.Contains(strings.ToLower(err.Error()), "system cannot find the file") {
			return fmt.Errorf("%w (%s)", ErrNotFound, bin)
		}
		if text != "" {
			return fmt.Errorf("mongosh at %q could not be started: %v (%s)", bin, err, firstLineText(text))
		}
		return fmt.Errorf("mongosh at %q could not be started: %v", bin, err)
	}
	got, ok := parseVersion(text)
	if !ok {
		return fmt.Errorf("mongosh at %q did not report a version (got %q)", bin, firstLineText(text))
	}
	want, ok := parseVersion(minimum)
	if !ok {
		return fmt.Errorf("internal version check: %q is not a version", minimum)
	}
	for i := 0; i < 3; i++ {
		if got[i] > want[i] {
			return nil
		}
		if got[i] < want[i] {
			return fmt.Errorf("SSH jump host needs mongosh %s or newer; %s reports %s. Install mongosh %s or newer, or turn off SSH for this data source.", minimum, bin, versionText(got), minimum)
		}
	}
	return nil
}

func parseVersion(text string) ([3]int, bool) {
	var out [3]int
	match := versionPattern.FindStringSubmatch(text)
	if len(match) != 4 {
		return out, false
	}
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(match[i+1])
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func versionText(v [3]int) string {
	return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2])
}

func firstLineText(text string) string {
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		return strings.TrimSpace(text[:i])
	}
	return strings.TrimSpace(text)
}
