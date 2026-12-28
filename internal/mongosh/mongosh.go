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

// Package mongosh runs a user's JavaScript through the real mongosh binary and
// brings back rows the tool can turn into a CSV.
//
// The user's script is wrapped: a small prelude gives it emit() and emitRow(),
// and a footer prints the collected rows as JSON between two markers. That is
// the whole contract — no shell quoting, no parsing of mongosh's own shell
// output, and it behaves exactly like the command it replaces:
//
//	mongosh "mongodb://user:pass@host:port/?authSource=admin" --quiet --file query.js
package mongosh

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The markers live on their own lines in stdout, so anything the script itself
// prints is still just log output.
const (
	markerColumns = "__MONGOSCOOP_COLS__"
	markerRows    = "__MONGOSCOOP_ROWS__"
)

// ErrNotFound means the mongosh binary is missing on this host.
var ErrNotFound = errors.New("mongosh is not installed or not on PATH")

// ErrCancelled means the run was stopped by a person, not by a time limit or
// a server error.
var ErrCancelled = errors.New("the run was cancelled")

// Runner knows which binary to start.
type Runner struct {
	Bin string

	// ReadOnly puts the write guard in front of a script, so the script can
	// only read even when the login may write. Writing is not supported for
	// now, so RunText sorts this field out: pass true, false, or nothing, and
	// the guard goes in front of the script all the same. The field stays, so
	// a caller that one day may write has a switch to pass.
	ReadOnly bool
}

// Output is one script's result.
type Output struct {
	Columns []string
	Rows    []map[string]any
	Log     []string
	Stdout  string
	Stderr  string
	Elapsed time.Duration

	// TextFallback is set when the script produced no rows and its plain output
	// was turned into a single "output" column, so the UI can say so.
	TextFallback bool
}

func (r Runner) bin() string {
	if strings.TrimSpace(r.Bin) == "" {
		return "mongosh"
	}
	return r.Bin
}

// TextOption says how the printed lines of a script that does not use emit()
// become columns.
type TextOption int

const (
	// TextAuto reads the first line as the header only when every field in it
	// reads like a column name.
	TextAuto TextOption = iota
	// TextHeader always reads the first line as the header, so the CSV gets
	// those names. This is what the page asks for by default.
	TextHeader
	// TextNoHeader keeps every printed line as a row, with column_1, column_2
	// and so on as names.
	TextNoHeader
)

// Run executes code against uri. The caller's context carries the time limit:
// when it expires mongosh is killed.
func (r Runner) Run(ctx context.Context, uri, code string) (*Output, error) {
	return r.RunText(ctx, uri, code, TextAuto)
}

// RunText runs code like Run, and says how to read the printed lines of a
// script that does not use emit().
func (r Runner) RunText(ctx context.Context, uri, code string, text TextOption) (*Output, error) {
	dir, err := os.MkdirTemp("", "mongoscoop-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	path := filepath.Join(dir, "query.js")
	// The guard is not a choice any more: every script through the runner can
	// only read, whatever the caller asked for. Set it here, not at each call
	// site, so a new caller cannot forget it and end up writable by mistake.
	r.ReadOnly = true
	script := connectLine(uri) + "\n" + prelude + "\n"
	if r.ReadOnly {
		script += guardPrelude + "\n"
	}
	script += code + "\n" + footer
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		return nil, err
	}
	return r.exec(ctx, uri, text, fileArgs(path)...)
}

// connectLine is the first line of every script: it opens the connection from
// inside the file. The connection string is written here, never on the command
// line, because another user on this machine can read the arguments of a running
// process but not a private file of this account.
func connectLine(uri string) string {
	quoted, err := json.Marshal(uri)
	if err != nil {
		return "db = connect(" + strconv.Quote(uri) + ");"
	}
	return "db = connect(" + string(quoted) + ");"
}

// fileArgs start mongosh with no server of its own, so it connects only where
// the script says.
func fileArgs(path string) []string {
	return []string{"--nodb", "--quiet", "--file", path}
}

// runCode runs one fixed script (the Test button, a database list, a shape) the
// same way as a user script: the connection string travels in the file.
func (r Runner) runCode(ctx context.Context, uri, code string) (*Output, error) {
	dir, err := os.MkdirTemp("", "mongoscoop-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "probe.js")
	if err := os.WriteFile(path, []byte(connectLine(uri)+"\n"+code), 0o600); err != nil {
		return nil, err
	}
	return r.exec(ctx, uri, TextAuto, fileArgs(path)...)
}

// Ping is the "Test" button: connect and ask the server for its version.
func (r Runner) Ping(ctx context.Context, uri string) (string, error) {
	out, err := r.runCode(ctx, uri,
		`print(JSON.stringify({ version: db.version(), ping: db.runCommand({ping: 1}).ok }));`)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out.Stdout), nil
}

// Databases lists the databases the login can see, for the picker in the form.
func (r Runner) Databases(ctx context.Context, uri string) ([]string, error) {
	out, err := r.runCode(ctx, uri,
		`print(JSON.stringify(db.adminCommand({listDatabases: 1, nameOnly: true}).databases.map(function (d) { return d.name; })));`)
	if err != nil {
		return nil, err
	}
	var names []string
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.Stdout)), &names); err != nil {
		return nil, fmt.Errorf("cannot read the database list: %w", err)
	}
	// The page reads the list as an array: a JSON null is an empty list, not a
	// missing value.
	if names == nil {
		names = []string{}
	}
	return names, nil
}

func (r Runner) exec(ctx context.Context, uri string, text TextOption, args ...string) (*Output, error) {
	cmd := exec.CommandContext(ctx, r.bin(), args...)
	configureProcess(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	err := cmd.Run()
	res := &Output{
		Stdout:  stdout.String(),
		Stderr:  stderr.String(),
		Elapsed: time.Since(start),
	}

	if err != nil {
		var execErr *exec.Error
		if errors.As(err, &execErr) {
			return res, fmt.Errorf("%w (%s)", ErrNotFound, r.bin())
		}
		// Name the server in every failure: a wrong host is the most common
		// mistake, and "connection failed" alone does not say which one.
		label := serverLabel(uri)
		detail := firstErrorLine(res.Stderr, res.Stdout)
		if errors.Is(ctx.Err(), context.Canceled) {
			return res, ErrCancelled
		}
		if ctx.Err() == context.DeadlineExceeded {
			if detail != "" {
				return res, fmt.Errorf("mongosh did not finish before the time limit for %s: %s", label, detail)
			}
			return res, fmt.Errorf("mongosh did not finish before the time limit for %s; check the host/IP, port and network", label)
		}
		if detail == "" {
			return res, fmt.Errorf("%s: mongosh failed: %w", label, err)
		}
		return res, fmt.Errorf("%s: %s", label, detail)
	}

	cols, rows, logLines, err := parse(res.Stdout)
	if err != nil {
		return res, err
	}
	res.Columns, res.Rows, res.Log = cols, rows, logLines
	if len(res.Rows) == 0 && len(res.Log) > 0 {
		// The script printed plain text instead of emit(). Give every printed
		// value its own cell, because a line of values in one cell cannot be
		// used in a spreadsheet. A line with no separator stays one column.
		if textColumns, textRows, ok := splitPrinted(res.Log, text); ok {
			res.Columns, res.Rows = textColumns, textRows
		} else {
			res.Rows = make([]map[string]any, 0, len(res.Log))
			for _, line := range res.Log {
				res.Rows = append(res.Rows, map[string]any{"output": line})
			}
			res.Columns = []string{"output"}
		}
		res.Log = nil
		res.TextFallback = true
	}
	return res, nil
}

// splitPrinted turns the lines a script printed into columns and rows. A script
// that prints its own comma-separated lines gets a cell per value, and the lines
// must all hold the same number of fields. The text option says whether the
// first line names the columns.
func splitPrinted(lines []string, text TextOption) ([]string, []map[string]any, bool) {
	records := make([][]string, 0, len(lines))
	for _, line := range lines {
		fields, ok := splitCSVLine(line)
		if !ok || len(fields) < 2 {
			return nil, nil, false
		}
		records = append(records, fields)
	}
	width := len(records[0])
	for _, fields := range records {
		if len(fields) != width {
			return nil, nil, false
		}
	}

	header := false
	switch text {
	case TextHeader:
		header = true
	case TextNoHeader:
		header = false
	default:
		header = len(records) > 1 && looksLikeHeader(records[0])
	}
	names := make([]string, width)
	for i := range names {
		names[i] = fmt.Sprintf("column_%d", i+1)
	}
	if header {
		for i, name := range records[0] {
			// An empty name would make a column the page cannot show.
			if name != "" {
				names[i] = name
			}
		}
		records = records[1:]
	}

	rows := make([]map[string]any, 0, len(records))
	for _, fields := range records {
		row := make(map[string]any, width)
		for i, name := range names {
			row[name] = fields[i]
		}
		rows = append(rows, row)
	}
	return names, rows, true
}

// splitCSVLine reads one printed line as comma-separated values. Quotes are
// honoured, so a JSON value with commas in it stays in one cell.
func splitCSVLine(line string) ([]string, bool) {
	reader := csv.NewReader(strings.NewReader(line))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	record, err := reader.Read()
	if err != nil {
		return nil, false
	}
	for i, field := range record {
		record[i] = strings.TrimSpace(field)
	}
	return record, true
}

// looksLikeHeader says whether a printed line names the columns instead of
// holding data: every field is a plain name, and no two fields are the same.
// A date, a number or a JSON value fails this test and stays a row.
func looksLikeHeader(fields []string) bool {
	seen := make(map[string]bool, len(fields))
	for _, field := range fields {
		if field == "" || len(field) > 64 || seen[field] {
			return false
		}
		seen[field] = true
		for i, r := range field {
			switch {
			case r == '_' || r == '.' || r == '-' || r == ' ':
			case r >= '0' && r <= '9' && i > 0:
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			default:
				return false
			}
		}
	}
	return true
}

// serverLabel is the host and port from the connection string, without the
// username and password, for error messages. mongosh's "server selection
// timed out" error does not always include the address it tried.
func serverLabel(uri string) string {
	parsed, err := url.Parse(uri)
	if err != nil || parsed.Host == "" {
		return "the server"
	}
	return parsed.Host
}

// firstErrorLine finds the useful line in mongosh's output. It prints a log id
// and the connection string before the actual error, and on a timeout the
// useful line may be the last one.
func firstErrorLine(stderr, stdout string) string {
	blocks := []string{stderr, stdout}
	for _, block := range blocks {
		for _, line := range strings.Split(block, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || isMongoshPreamble(line) || strings.HasPrefix(line, markerColumns) || strings.HasPrefix(line, markerRows) {
				continue
			}
			lower := strings.ToLower(line)
			if strings.Contains(lower, "error") || strings.Contains(lower, "failed") || strings.Contains(lower, "refused") || strings.Contains(lower, "timed out") || strings.Contains(lower, "timeout") {
				return redactCredentials(line)
			}
		}
	}
	for _, block := range blocks {
		lines := strings.Split(block, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			line := strings.TrimSpace(lines[i])
			if line == "" || isMongoshPreamble(line) || strings.HasPrefix(line, markerColumns) || strings.HasPrefix(line, markerRows) {
				continue
			}
			return redactCredentials(line)
		}
	}
	return ""
}

// isMongoshPreamble skips the two lines mongosh prints before an error. The
// "Connecting to" line contains the whole URI, including the password.
func isMongoshPreamble(line string) bool {
	return strings.HasPrefix(line, "Current Mongosh Log ID:") || strings.HasPrefix(line, "Connecting to:")
}

// Redact hides a password if a line happens to echo a connection string.
// Callers that store or show error text outside this package use it too.
func Redact(line string) string { return redactCredentials(line) }

// redactCredentials hides a password if an error line happens to echo a
// connection string.
var proxyQuerySecret = regexp.MustCompile(`(?i)([?&](?:proxyHost|proxyPort|proxyUsername|proxyPassword)=)[^&\s"'` + "`" + `]+`)

func redactCredentials(line string) string {
	// The loopback SSH proxy credentials live in query options. Hide every
	// proxy option value if a line ever echoes the connection string.
	line = proxyQuerySecret.ReplaceAllString(line, "${1}***")
	i := strings.Index(line, "://")
	if i < 0 {
		return line
	}
	rest := line[i+3:]
	// One token, up to a space: a password with a slash in it must not hide the
	// @ that ends the login part. A colon before the @ says there is a password
	// to hide; an address with no login stays readable.
	end := strings.IndexAny(rest, " \t\r\n")
	if end < 0 {
		end = len(rest)
	}
	candidate := rest[:end]
	at := strings.LastIndex(candidate, "@")
	if at < 0 || !strings.Contains(candidate[:at], ":") {
		return line
	}
	return line[:i+3] + "****@" + rest[at+1:]
}

// parse cuts the marker lines out of stdout. Everything else is log output.
func parse(stdout string) (cols []string, rows []map[string]any, logLines []string, err error) {
	var rowLines []string
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, markerColumns):
			var parsed []string
			if e := json.Unmarshal([]byte(strings.TrimPrefix(line, markerColumns)), &parsed); e == nil {
				cols = parsed
			}
		case strings.HasPrefix(line, markerRows):
			rowLines = append(rowLines, strings.TrimPrefix(line, markerRows))
		case strings.TrimSpace(line) == "":
			// blank line in the script's own output
		default:
			logLines = append(logLines, line)
		}
	}

	for _, line := range rowLines {
		decoded, e := decodeRows(line)
		if e != nil {
			return nil, nil, logLines, fmt.Errorf("cannot read the rows this script produced: %w", e)
		}
		rows = append(rows, decoded...)
	}
	if len(rows) > 0 {
		return cols, rows, logLines, nil
	}

	// No emit() in the script: accept a bare JSON array or JSON objects printed
	// one per line, which is what people write first.
	if decoded, ok := tryJSON(strings.Join(logLines, "\n")); ok {
		return nil, decoded, nil, nil
	}
	if decoded := objectsPerLine(logLines); len(decoded) > 0 {
		return nil, decoded, nil, nil
	}
	return cols, rows, logLines, nil
}

func decodeRows(line string) ([]map[string]any, error) {
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	var raw []json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		rows = append(rows, decodeRow(item))
	}
	return rows, nil
}

func decodeRow(item json.RawMessage) map[string]any {
	d := json.NewDecoder(bytes.NewReader(item))
	d.UseNumber()
	var obj map[string]any
	if err := d.Decode(&obj); err == nil && obj != nil {
		return obj
	}
	d = json.NewDecoder(bytes.NewReader(item))
	d.UseNumber()
	var value any
	if err := d.Decode(&value); err != nil {
		return map[string]any{"value": string(item)}
	}
	return map[string]any{"value": value}
}

func tryJSON(text string) ([]map[string]any, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || (trimmed[0] != '[' && trimmed[0] != '{') {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return nil, false
	}
	// More than one value in the text is the line-by-line case, not one
	// document that happens to be followed by another.
	if rest := strings.TrimSpace(trimmed[dec.InputOffset():]); rest != "" {
		return nil, false
	}
	if trimmed[0] == '[' {
		rows, err := decodeRows(string(raw))
		if err != nil || len(rows) == 0 {
			return nil, false
		}
		return rows, true
	}
	return []map[string]any{decodeRow(raw)}, true
}

func objectsPerLine(lines []string) []map[string]any {
	var rows []map[string]any
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "{") {
			continue
		}
		d := json.NewDecoder(strings.NewReader(trimmed))
		d.UseNumber()
		var obj map[string]any
		if err := d.Decode(&obj); err != nil || obj == nil {
			continue
		}
		rows = append(rows, obj)
	}
	return rows
}

// prelude gives the script emit() and emitRow().
const prelude = `// ----- added by mongoscoop, keep your own code below -----
const __mcsv_rows = [];
globalThis.emit = function (docs) {
  if (docs === null || docs === undefined) return;
  if (typeof docs.toArray === "function") docs = docs.toArray();
  if (!Array.isArray(docs)) docs = [docs];
  for (let i = 0; i < docs.length; i++) __mcsv_rows.push(docs[i]);
};
globalThis.emitRow = function (doc) { __mcsv_rows.push(doc); };
function __mcsv_plain(v) {
  if (v === null || v === undefined) return null;
  if (v instanceof Date) return { $date: v.toISOString() };
  if (typeof v === "object") {
    const kind = v._bsontype;
    if (kind === "ObjectId") return { $oid: v.toHexString ? v.toHexString() : String(v) };
    if (kind === "Decimal128" || kind === "Long" || kind === "Int32" || kind === "Double") {
      return { $number: v.toString() };
    }
    if (kind === "Timestamp") return { $timestamp: v.toString() };
    if (kind === "Binary") {
      try { return { $binary: Buffer.from(v.buffer).toString("base64") }; } catch (e) { return { $binary: String(v) }; }
    }
    if (kind === "MinKey" || kind === "MaxKey") return { $key: String(v) };
    if (typeof v.toJSON === "function") { try { return v.toJSON(); } catch (e) { return String(v); } }
  }
  return v;
}
function __mcsv_stringify(rows) {
  return JSON.stringify(rows, function (key, value) { return __mcsv_plain(value); });
}
// ----- your script -----`

// guardPrelude stops writes before a read-only script runs. It wraps db, the
// collections it hands back and the Mongo object, so a write call throws here
// instead of reaching MongoDB. It does not stop a login that bypasses this
// tool; it stops mongoscoop itself from writing through a read-only source.
const guardPrelude = `// ----- read only, added by mongoscoop -----
// __MONGOSCOOP_READ_ONLY__
const __mro_stop = function (name) {
  throw new Error("This data source is read only: " + name + " is a write. Ask an administrator to turn off Read only for this data source.");
};
const __mro_col_blocked = new Set([
  "insertOne", "insertMany", "updateOne", "updateMany", "replaceOne",
  "findOneAndUpdate", "findOneAndReplace", "findOneAndDelete",
  "deleteOne", "deleteMany", "insert", "update", "remove", "save",
  "bulkWrite", "createIndex", "createIndexes", "ensureIndex", "_createIndexes",
  "createSearchIndex", "updateSearchIndex", "dropSearchIndex",
  "drop", "dropIndex", "dropIndexes", "hideIndex", "unhideIndex",
  "renameCollection", "mapReduce", "convertToCapped",
  "initializeOrderedBulkWrite", "initializeUnorderedBulkWrite",
  "initializeOrderedBulkOp", "initializeUnorderedBulkOp",
  "compactStructuredEncryptionData"
]);
const __mro_db_blocked = new Set([
  "createCollection", "createEncryptedCollection", "createView",
  "dropDatabase", "renameCollection", "source", "loadServerScripts",
  "startTransaction", "commitTransaction", "abortTransaction",
  "shutdownServer", "executeDbAdminCommand",
  "createUser", "updateUser", "changeUserPassword", "dropUser", "dropAllUsers",
  "grantRolesToUser", "revokeRolesFromUser",
  "createRole", "updateRole", "dropRole", "dropAllRoles",
  "grantRolesToRole", "revokeRolesFromRole",
  "grantPrivilegesToRole", "revokePrivilegesFromRole",
  "cloneDatabase", "cloneCollection", "copyDatabase",
  "fsyncLock", "fsyncUnlock", "setProfilingLevel", "setLogLevel",
  "killOp"
]);
// close is not blocked: mongosh calls it on exit, and blocking it makes the
// shell wait instead of ending, which hangs every read-only run.
const __mro_mongo_blocked = new Set([
  "connect", "bulkWrite", "use"
]);
const __mro_commands = new Set([
  "insert", "update", "delete", "create", "drop", "dropdatabase",
  "renamecollection", "createindex", "createindexes", "dropindex",
  "dropindexes", "compact", "converttocapped", "ensureindex", "applyops",
  "mapreduce", "collmod", "shardcollection", "begintransaction",
  "committransaction", "aborttransaction", "preparetransaction",
  "createuser", "dropuser", "updateuser", "createrole", "droprole",
  "updaterole", "grantrolestouser", "revokerolestouser",
  "grantrolestorole", "revokerolestorole",
  "grantprivilegestoRole", "revokeprivilegestoRole",
  "createcollection", "createencryptedcollection", "createview",
  "createindexes",
  "reshardcollection", "movechunk", "split", "mergechunks",
  "cleanuporphaned", "fsync", "shutdown", "killop", "setparameter",
  "updateuser", "changeuserpassword", "dropallusers", "dropallroles",
  "validate", "repairdatabase", "cloneCollection", "clonecollection",
  "copydatabase", "setloglevel", "setprofilinglevel"
]);
function __mro_blocked_obj(name) {
  const fn = function () { __mro_stop(name); };
  return new Proxy(fn, {
    get: function () { __mro_stop(name); },
    apply: function () { __mro_stop(name); }
  });
}
function __mro_scan_stages(stages) {
  if (!Array.isArray(stages)) return;
  for (let i = 0; i < stages.length; i++) {
    const stage = stages[i];
    if (stage && typeof stage === "object") {
      const keys = Object.keys(stage);
      for (let j = 0; j < keys.length; j++) {
        if (keys[j] === "$out" || keys[j] === "$merge") __mro_stop(keys[j]);
      }
    }
  }
}
function __mro_deep_scan(value, depth) {
  if (!value || typeof value !== "object" || depth > 4) return;
  if (Array.isArray(value)) {
    for (let i = 0; i < value.length; i++) __mro_deep_scan(value[i], depth + 1);
    return;
  }
  const keys = Object.keys(value);
  for (let j = 0; j < keys.length; j++) {
    if (keys[j] === "$out" || keys[j] === "$merge") __mro_stop(keys[j]);
    __mro_deep_scan(value[keys[j]], depth + 1);
  }
}
function __mro_scan_command(cmd) {
  if (typeof cmd === "string") {
    if (__mro_commands.has(cmd.toLowerCase())) __mro_stop(cmd);
    return;
  }
  if (cmd && typeof cmd === "object") {
    const keys = Object.keys(cmd);
    for (let i = 0; i < keys.length; i++) {
      if (__mro_commands.has(keys[i].toLowerCase())) __mro_stop(keys[i]);
    }
    __mro_scan_stages(cmd.pipeline);
  }
}
function __mro_wrap_collection(coll) {
  if (!coll || typeof coll !== "object") return coll;
  return new Proxy(coll, {
    get: function (target, prop) {
      if (prop === "_database" || prop === "_mongo" || prop === "__proto__" || prop === "constructor") {
        return __mro_blocked_obj(String(prop));
      }
      const value = Reflect.get(target, prop);
      if (typeof value !== "function") return value;
      const name = String(prop);
      if (__mro_col_blocked.has(name)) {
        return function () { __mro_stop(name); };
      }
      if (name === "aggregate") {
        return function () {
          for (let a = 0; a < arguments.length; a++) __mro_deep_scan(arguments[a], 0);
          return Reflect.apply(value, target, arguments);
        };
      }
      if (name === "getDB") {
        return function () { return __mro_wrap_db(Reflect.apply(value, target, arguments)); };
      }
      if (name === "getMongo") {
        return function () { return __mro_wrap_mongo(Reflect.apply(value, target, arguments)); };
      }
      return function () { return Reflect.apply(value, target, arguments); };
    }
  });
}
function __mro_wrap_session(session) {
  if (!session || typeof session !== "object") return session;
  return new Proxy(session, {
    get: function (target, prop) {
      const value = Reflect.get(target, prop);
      if (typeof value !== "function") return value;
      const name = String(prop);
      if (name === "withTransaction" || name === "commitTransaction" || name === "abortTransaction" || name === "startTransaction") {
        return function () { __mro_stop(name); };
      }
      return function () { return Reflect.apply(value, target, arguments); };
    }
  });
}
function __mro_wrap_mongo(mongo) {
  if (!mongo || typeof mongo !== "object") return mongo;
  return new Proxy(mongo, {
    get: function (target, prop) {
      const value = Reflect.get(target, prop);
      if (typeof value !== "function") return value;
      const name = String(prop);
      if (__mro_mongo_blocked.has(name)) {
        return function () { __mro_stop(name); };
      }
      return function () {
        const reply = Reflect.apply(value, target, arguments);
        if (name === "getDB") return __mro_wrap_db(reply);
        if (name === "getCollection") return __mro_wrap_collection(reply);
        if (name === "startSession") return __mro_wrap_session(reply);
        return reply;
      };
    }
  });
}
function __mro_wrap_db(database) {
  if (!database || typeof database !== "object") return database;
  return new Proxy(database, {
    get: function (target, prop) {
      if (typeof prop !== "string") return Reflect.get(target, prop);
      if (prop === "_mongo" || prop === "__proto__" || prop === "constructor" || prop === "_collections") {
        return __mro_blocked_obj(prop);
      }
      const value = Reflect.get(target, prop);
      if (typeof value === "function") {
        const name = prop;
        if (__mro_db_blocked.has(name)) {
          return function () { __mro_stop(name); };
        }
        return function () {
          if (name === "runCommand" || name === "adminCommand" || name === "runCommandRaw" || name === "runReadCommand" || name === "runAdminReadCommand" || name === "aggregate") {
            __mro_scan_command(arguments[0]);
            if (name === "aggregate") {
              for (let a = 0; a < arguments.length; a++) __mro_deep_scan(arguments[a], 0);
            }
          }
          const reply = Reflect.apply(value, target, arguments);
          if (name === "getCollection") return __mro_wrap_collection(reply);
          if (name === "getSiblingDB") return __mro_wrap_db(reply);
          if (name === "getMongo") return __mro_wrap_mongo(reply);
          if (name === "getCollectionNames" || name === "getCollectionInfos") return reply;
          return reply;
        };
      }
      if (value && typeof value === "object" && typeof value.insertOne === "function") {
        return __mro_wrap_collection(value);
      }
      if (value && typeof value === "object" && typeof value.runCommand === "function" && typeof value.getSiblingDB === "function") {
        return __mro_wrap_db(value);
      }
      return value;
    }
  });
}
function __mro_scan_method_name(name) {
  if (__mro_col_blocked.has(name) || __mro_db_blocked.has(name) || __mro_mongo_blocked.has(name)) return true;
  const low = name.toLowerCase();
  return low.startsWith("insert") || low.startsWith("update") || low.startsWith("delete") ||
    low.startsWith("create") || low.startsWith("drop") || low.startsWith("remove") ||
    low === "save" || low === "bulkwrite" || low.startsWith("rename") ||
    low.startsWith("grant") || low.startsWith("revoke") || low.startsWith("clone") ||
    low.startsWith("copy") || low.startsWith("shutdown") || low.startsWith("fsync") ||
    low.startsWith("mapreduce");
}
try {
  const __mro_dbc = db.constructor;
  const __mro_collc = db.getCollection("x").constructor;
  const __mro_mongoc = db.getMongo().constructor;
  for (const proto of [__mro_dbc && __mro_dbc.prototype, __mro_collc && __mro_collc.prototype, __mro_mongoc && __mro_mongoc.prototype]) {
    if (!proto) continue;
    for (const name of Object.getOwnPropertyNames(proto)) {
      if (__mro_scan_method_name(name)) {
        try { Object.defineProperty(proto, name, { value: function () { __mro_stop(name); }, writable: true, configurable: true }); } catch (e) {}
      }
    }
  }
} catch (e) {}
try { delete globalThis.connect; } catch (e) {}
try { globalThis.connect = function () { __mro_stop("connect"); }; } catch (e) {}
try { globalThis.Mongo = function () { __mro_stop("new Mongo(...)"); }; } catch (e) {}
// Scripts need no host access: block Node built-ins, path loading, the process
// and module globals, and the Function constructors before user code runs.
function __mro_lock_global(name) {
  try {
    Object.defineProperty(globalThis, name, {
      configurable: true,
      enumerable: false,
      get: function () { __mro_stop(name); },
      set: function () { __mro_stop(name); }
    });
  } catch (e) {
    try { globalThis[name] = __mro_blocked_obj(name); } catch (e2) {}
  }
}
try {
  const __mro_req = globalThis.require;
  if (typeof __mro_req === "function") {
    const __mro_builtins = new Set([
      "assert", "async_hooks", "buffer", "child_process", "cluster", "console",
      "constants", "crypto", "dgram", "diagnostics_channel", "dns", "domain",
      "events", "fs", "http", "http2", "https", "inspector", "module", "net",
      "os", "path", "perf_hooks", "process", "punycode", "querystring",
      "readline", "repl", "sqlite", "stream", "string_decoder", "sys", "test",
      "timers", "tls", "trace_events", "tty", "url", "util", "v8", "vm",
      "wasi", "worker_threads", "zlib"
    ]);
    try {
      const __mro_mod = __mro_req("module");
      if (__mro_mod && Array.isArray(__mro_mod.builtinModules)) {
        for (const item of __mro_mod.builtinModules) __mro_builtins.add(String(item).toLowerCase());
      }
    } catch (e) {}
    const __mro_blocked_require = function (name) {
      if (typeof name !== "string") __mro_stop("require(...)");
      const low = name.toLowerCase();
      const bare = low.indexOf("node:") === 0 ? low.slice(5) : low;
      const head = bare.split("/")[0];
      const pathLike = low.indexOf("node:") === 0 || low.indexOf("file:") === 0 ||
        low.indexOf(".") === 0 || low.indexOf("/") === 0 || low.indexOf("\\") === 0 ||
        /^[a-z]:/.test(low) || low.indexOf("~") === 0;
      if (pathLike || __mro_builtins.has(bare) || __mro_builtins.has(head)) {
        __mro_stop("require(\"" + name + "\")");
      }
      return __mro_req.apply(this, arguments);
    };
    for (const prop of ["resolve", "cache", "main", "extensions"]) {
      try {
        Object.defineProperty(__mro_blocked_require, prop, {
          get: function () { __mro_stop("require." + prop); },
          configurable: false
        });
      } catch (e) {}
    }
    try { globalThis.require = __mro_blocked_require; } catch (e) {
      try { Object.defineProperty(globalThis, "require", { value: __mro_blocked_require, configurable: false }); } catch (e2) {}
    }
  }
} catch (e) {}
try {
  const __mro_Function = Function;
  const __mro_AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
  const __mro_GeneratorFunction = Object.getPrototypeOf(function* () {}).constructor;
  const __mro_stop_constructor = function () { __mro_stop("Function"); };
  try { Object.defineProperty(__mro_Function.prototype, "constructor", { get: function () { __mro_stop("Function"); }, configurable: false }); } catch (e) {}
  try { Object.defineProperty(__mro_AsyncFunction.prototype, "constructor", { get: function () { __mro_stop("Function"); }, configurable: false }); } catch (e) {}
  try { Object.defineProperty(__mro_GeneratorFunction.prototype, "constructor", { get: function () { __mro_stop("Function"); }, configurable: false }); } catch (e) {}
  try { globalThis.Function = __mro_stop_constructor; } catch (e) {}
  try { globalThis.eval = function () { __mro_stop("eval"); }; } catch (e) {}
} catch (e) {}
// globalThis inherits its constructor from an outer object, so lock both the
// global and that prototype; otherwise constructor.constructor reaches Function.
try { __mro_lock_global("constructor"); } catch (e) {}
try {
  const __mro_global_proto = Object.getPrototypeOf(globalThis);
  if (__mro_global_proto && __mro_global_proto !== Object.prototype) {
    Object.defineProperty(__mro_global_proto, "constructor", {
      configurable: true,
      enumerable: false,
      get: function () { __mro_stop("constructor"); },
      set: function () { __mro_stop("constructor"); }
    });
  }
} catch (e) {}
__mro_lock_global("process");
__mro_lock_global("module");
__mro_lock_global("exports");
__mro_lock_global("__filename");
__mro_lock_global("__dirname");
try {
  globalThis.db = __mro_wrap_db(globalThis.db);
} catch (e) {}
// ----- your script -----`

// footer reports what emit() collected.
const footer = `// ----- added by mongoscoop -----
if (__mcsv_rows.length > 0) {
  const __mcsv_cols = [];
  for (let i = 0; i < __mcsv_rows.length; i++) {
    const doc = __mcsv_rows[i];
    if (doc !== null && typeof doc === "object" && !Array.isArray(doc) && !(doc instanceof Date)) {
      for (const key in doc) if (__mcsv_cols.indexOf(key) < 0) __mcsv_cols.push(key);
    } else if (__mcsv_cols.indexOf("value") < 0) {
      __mcsv_cols.push("value");
    }
  }
  print("` + markerColumns + `" + JSON.stringify(__mcsv_cols));
  print("` + markerRows + `" + __mcsv_stringify(__mcsv_rows));
}`
