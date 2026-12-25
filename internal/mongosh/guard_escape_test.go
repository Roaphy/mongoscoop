package mongosh

import (
	"context"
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
	script := guardPrelude + `
const probes = [
  'require("child_process")',
  'require("fs")',
  'require("node:fs")',
  'require("module")',
  'require("process")',
  'require("./local-file")',
  'process.version',
  'process.getBuiltinModule("fs")',
  'module.require("fs")',
  'Function("return 1")()',
  'globalThis.constructor.constructor("return 1")()',
  'globalThis.Function("return 1")()',
  'globalThis.process'
];
let failed = 0;
for (const expr of probes) {
  let blocked = false;
  try { eval(expr); } catch (e) { blocked = String(e.message).indexOf("read only") >= 0; }
  if (!blocked) { print("ESCAPE:" + expr); failed++; }
}
print(failed === 0 ? "GUARD_OK" : "GUARD_FAIL");
`
	dir := t.TempDir()
	path := filepath.Join(dir, "guard.js")
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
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
