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
	"strings"
	"testing"
	"time"
)

// secretURI carries a password and a host a test can look for.
const secretURI = "mongodb://reporting:TopSecret-2026@db.internal:27017/sales?authSource=admin"

// answerOf reads the one row the fake mongosh prints for FAKE_ARGS: the
// arguments it was started with, and the first line of the script it was given.
func answerOf(t *testing.T, out *Output) (args, connect string) {
	t.Helper()
	if out == nil || len(out.Rows) == 0 {
		t.Fatalf("no answer from the fake mongosh: %+v", out)
	}
	args, _ = out.Rows[0]["args"].(string)
	connect, _ = out.Rows[0]["connect"].(string)
	return args, connect
}

func assertURIOutOfArguments(t *testing.T, args, connect string) {
	t.Helper()
	for _, secret := range []string{"TopSecret-2026", "db.internal", "mongodb://"} {
		if strings.Contains(args, secret) {
			t.Errorf("the arguments hold %q: %s", secret, args)
		}
	}
	if !strings.Contains(args, "--nodb") {
		t.Errorf("mongosh was not started with --nodb: %s", args)
	}
	if !strings.Contains(args, "--file") {
		t.Errorf("mongosh was not given its script as a file: %s", args)
	}
	if !strings.HasPrefix(connect, "db = connect(") {
		t.Errorf("the script does not open the connection itself: %q", connect)
	}
	if !strings.Contains(connect, "TopSecret-2026") {
		t.Errorf("the script does not hold the connection string: %q", connect)
	}
}

// A user script reaches mongosh as a file that holds the connection string, so
// another user on the machine sees no host and no password in the process list.
func TestRunKeepsTheConnectionStringOutOfTheArguments(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	out, err := runner(t).RunText(ctx, secretURI, "// FAKE_ARGS", TextAuto)
	if err != nil {
		t.Fatal(err)
	}
	args, connect := answerOf(t, out)
	assertURIOutOfArguments(t, args, connect)
}

// The Test button, the database list and a shape go the same way: the probe
// script carries the connection string, never the command line.
func TestProbeKeepsTheConnectionStringOutOfTheArguments(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	out, err := runner(t).runCode(ctx, secretURI, "// FAKE_ARGS")
	if err != nil {
		t.Fatal(err)
	}
	args, connect := answerOf(t, out)
	assertURIOutOfArguments(t, args, connect)
}

// The connection line is one line of JavaScript, and a connection string with
// quotes or a backslash in it cannot break out of it.
func TestConnectLineQuotesTheString(t *testing.T) {
	nasty := `mongodb://u:p"a\ss@h:27017/db?authSource=admin`
	line := connectLine(nasty)
	if strings.Count(line, "\n") != 0 {
		t.Errorf("the connection line spans more than one line: %q", line)
	}
	if !strings.HasPrefix(line, `db = connect("`) || !strings.HasSuffix(line, `");`) {
		t.Errorf("the connection line = %q", line)
	}
	if strings.Contains(line, `p"a`) {
		t.Errorf("the quote was not escaped: %q", line)
	}
}
