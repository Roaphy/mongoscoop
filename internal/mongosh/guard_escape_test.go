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
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLiveGuardBlocksNodeEscapes checks the JavaScript guard without a MongoDB
// server. It needs the real mongosh binary because the guard is mongosh's
// JavaScript runtime contract. The probes use representative built-ins and
// globals only; they do not carry file paths or exploit payloads.
func TestLiveGuardBlocksNodeEscapes(t *testing.T) {
	bin, err := exec.LookPath("mongosh")
	if err != nil {
		t.Skip("mongosh is not installed")
	}
	probes := []string{
		`require("child_process")`,
		`require("fs")`,
		`require("node:fs")`,
		`require("module")`,
		`require("process")`,
		`require("./local-file")`,
		`process.version`,
		`process.getBuiltinModule("fs")`,
		`module.require("fs")`,
		`Function("return 1")()`,
		`globalThis.constructor.constructor("return 1")()`,
		`globalThis.Function("return 1")()`,
		`globalThis.process`,
	}
	var script strings.Builder
	script.WriteString(guardPrelude)
	script.WriteString("\n")
	for _, expr := range probes {
		// Run each probe directly: eval() is blocked by the guard itself, so
		// wrapping probes in eval would only test that eval is blocked.
		fmt.Fprintf(&script, "try { %s; print(\"ESCAPE:\" + %q); } catch (e) { if (String(e.message).indexOf(\"read only\") < 0) print(\"WRONG:\" + %q + \":\" + e.message); }\n", expr, expr, expr)
	}
	script.WriteString(`print("GUARD_OK");`)

	dir := t.TempDir()
	path := filepath.Join(dir, "guard.js")
	if err2 := os.WriteFile(path, []byte(script.String()), 0o600); err2 != nil {
		t.Fatal(err2)
	}
	// The first mongosh start on a fresh Windows runner can take well over
	// twenty seconds while the OS loads the large binary. Warm mongosh up
	// first, with its own generous timeout, so the timed probe below
	// measures the guard and not the cold start.
	warmPath := filepath.Join(dir, "warmup.js")
	if err2 := os.WriteFile(warmPath, []byte(`print("warmup");`), 0o600); err2 != nil {
		t.Fatal(err2)
	}
	warmCtx, warmCancel := context.WithTimeout(context.Background(), 90*time.Second)
	warmOut, warmErr := exec.CommandContext(warmCtx, bin, "--nodb", "--quiet", "--file", warmPath).CombinedOutput()
	warmCancel()
	if warmErr != nil {
		t.Fatalf("mongosh warm-up failed: %v\n%s", warmErr, warmOut)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--nodb", "--quiet", "--file", path).CombinedOutput()
	text := string(out)
	if err != nil {
		t.Fatalf("guard probe failed: %v\n%s", err, text)
	}
	if strings.Contains(text, "ESCAPE:") || strings.Contains(text, "GUARD_FAIL") || !strings.Contains(text, "GUARD_OK") {
		t.Fatalf("guard probe did not pass:\n%s", text)
	}
}
