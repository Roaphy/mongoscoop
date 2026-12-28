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
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// markerStream starts one newline-delimited batch of rows from the streaming
// prelude. Each line is {"columns":[new column names],"rows":[documents]}.
const markerStream = "__MONGOSCOOP_STREAM__"

// RowLimitError says a streaming run stopped as soon as it passed the row
// limit, before mongosh could produce the rest of the result.
type RowLimitError struct {
	Limit int
}

func (e *RowLimitError) Error() string {
	return fmt.Sprintf("this result has more rows than the limit of %d. Add a filter, or ask the administrator to raise the limit.", e.Limit)
}

// StreamOptions controls the bounded streaming path. Row is called from one
// consumer goroutine, in row order; returning an error stops mongosh at once.
type StreamOptions struct {
	MaxRows int
	Row     func(row map[string]any) error
	Columns func(newColumns []string) error
	Queue   int
}

// preludeStream gives the script the same emit() and emitRow() as the normal
// prelude, but sends rows as newline-delimited batches instead of keeping them
// in the __mcsv_rows array.
const preludeStream = `// ----- added by mongoscoop, keep your own code below -----
const __mcsv_batch = [];
const __mcsv_seen_cols = Object.create(null);
const __mcsv_col_hints = [];
let __mcsv_sent_cols = 0;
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
function __mcsv_collect(doc) {
  if (doc !== null && typeof doc === "object" && !Array.isArray(doc) && !(doc instanceof Date)) {
    for (const key in doc) {
      if (!__mcsv_seen_cols[key]) { __mcsv_seen_cols[key] = true; __mcsv_col_hints.push(key); }
    }
  } else if (!__mcsv_seen_cols.value) {
    __mcsv_seen_cols.value = true; __mcsv_col_hints.push("value");
  }
}
function __mcsv_flush() {
  if (__mcsv_batch.length === 0) return;
  const batch = __mcsv_batch.splice(0, __mcsv_batch.length);
  const newCols = __mcsv_col_hints.slice(__mcsv_sent_cols);
  __mcsv_sent_cols = __mcsv_col_hints.length;
  print("__MONGOSCOOP_STREAM__" + JSON.stringify({ columns: newCols, rows: batch }, function (key, value) { return __mcsv_plain(value); }));
  if (typeof process !== "undefined" && process.stdout && typeof process.stdout.write === "function") {
    try { process.stdout.write(""); } catch (e) {}
  }
}
function __mcsv_push(doc) {
  __mcsv_collect(doc);
  __mcsv_batch.push(doc);
  if (__mcsv_batch.length >= 250) __mcsv_flush();
}
globalThis.emit = function (docs) {
  if (docs === null || docs === undefined) return;
  if (Array.isArray(docs)) {
    for (let i = 0; i < docs.length; i++) __mcsv_push(docs[i]);
    __mcsv_flush();
    return;
  }
  if (Array.isArray(docs)) {
    for (let i = 0; i < docs.length; i++) __mcsv_push(docs[i]);
  } else if (docs && typeof docs.forEach === "function") {
    docs.forEach(function (doc) { __mcsv_push(doc); });
  } else if (docs && typeof docs[Symbol.iterator] === "function") {
    for (const doc of docs) __mcsv_push(doc);
  } else {
    __mcsv_push(docs);
  }
  __mcsv_flush();
};
globalThis.emitRow = function (doc) { __mcsv_push(doc); };
// ----- your script -----`

const footerStream = `// ----- added by mongoscoop -----
__mcsv_flush();
`

// RunStream runs a script through the streaming prelude. Lines from stdout are
// read one at a time and sent over a bounded channel to one consumer goroutine,
// which calls opts.Row. Backpressure from a slow writer pauses mongosh through
// the stdout pipe. On success, error, cancellation or timeout the process is
// killed and waited for before this function returns.
func (r Runner) RunStream(ctx context.Context, uri, code string, text TextOption, opts StreamOptions) (*Output, error) {
	if opts.Row == nil {
		return nil, errors.New("streaming run needs a row consumer")
	}
	dir, err := os.MkdirTemp("", "mongoscoop-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "query.js")
	script := connectLine(uri) + "\n" + preludeStream + "\n" + guardPrelude + "\n" + code + "\n" + footerStream
	if err2 := os.WriteFile(path, []byte(script), 0o600); err2 != nil {
		return nil, err2
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(runCtx, r.bin(), fileArgs(path)...)
	configureProcess(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr boundedBuffer
	cmd.Stderr = &stderr
	start := time.Now()
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w (%s)", ErrNotFound, r.bin())
		}
		return nil, err
	}

	type lineMsg struct {
		line string
		err  error
	}
	// Reading stdout on its own goroutine keeps the pipe drained only when the
	// consumer is ready: the bounded channel below carries the backpressure.
	lines := make(chan lineMsg, 8)
	go func() {
		defer close(lines)
		reader := bufio.NewReaderSize(stdout, 64<<10)
		for {
			line, readErr := reader.ReadString('\n')
			if len(line) > 0 {
				select {
				case lines <- lineMsg{line: strings.TrimRight(line, "\r\n")}:
				case <-runCtx.Done():
					return
				}
			}
			if readErr != nil {
				if !errors.Is(readErr, io.EOF) {
					select {
					case lines <- lineMsg{err: readErr}:
					case <-runCtx.Done():
					}
				}
				return
			}
		}
	}()

	queueSize := opts.Queue
	if queueSize <= 0 {
		queueSize = 16
	}
	type batchMsg struct {
		rows    []map[string]any
		columns []string
	}
	batches := make(chan batchMsg, queueSize)
	consumerDone := make(chan error, 1)
	streamedRows := 0
	go func() {
		var consumerErr error
		defer func() { consumerDone <- consumerErr }()
		for batch := range batches {
			if consumerErr != nil {
				continue
			}
			if opts.Columns != nil && len(batch.columns) > 0 {
				if err := opts.Columns(batch.columns); err != nil {
					consumerErr = err
					cancel()
					continue
				}
			}
			for _, row := range batch.rows {
				streamedRows++
				if opts.MaxRows > 0 && streamedRows > opts.MaxRows {
					consumerErr = &RowLimitError{Limit: opts.MaxRows}
					cancel()
					break
				}
				if err := opts.Row(row); err != nil {
					consumerErr = err
					cancel()
					break
				}
			}
		}
	}()

	res := &Output{}
	var logLines []string
	maxLogs := 100000
	if opts.MaxRows > 0 && opts.MaxRows+1000 < maxLogs {
		maxLogs = opts.MaxRows + 1000
	}
	var parseErr error
feed:
	for msg := range lines {
		if msg.err != nil {
			parseErr = msg.err
			break
		}
		line := msg.line
		if strings.HasPrefix(line, markerStream) {
			var batch struct {
				Columns []string         `json:"columns"`
				Rows    []map[string]any `json:"rows"`
			}
			decoder := json.NewDecoder(strings.NewReader(strings.TrimPrefix(line, markerStream)))
			decoder.UseNumber()
			if err := decoder.Decode(&batch); err != nil {
				parseErr = fmt.Errorf("cannot read a streaming row batch: %w", err)
				break
			}
			select {
			case batches <- batchMsg{rows: batch.Rows, columns: batch.Columns}:
			case <-runCtx.Done():
				break feed
			}
			continue
		}
		if strings.HasPrefix(line, markerColumns) || strings.HasPrefix(line, markerRows) {
			continue
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		if len(logLines) < maxLogs {
			logLines = append(logLines, line)
		} else if opts.MaxRows > 0 {
			parseErr = &RowLimitError{Limit: opts.MaxRows}
			cancel()
			break
		}
	}
	close(batches)
	waitErr := cmd.Wait()
	cancel()
	consumerErr := <-consumerDone
	res.Stderr = stderr.String()
	res.Log = logLines
	res.Elapsed = time.Since(start)

	if consumerErr != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return res, ErrCancelled
		}
		return res, consumerErr
	}
	if parseErr != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return res, ErrCancelled
		}
		return res, parseErr
	}
	if ctx.Err() == context.DeadlineExceeded {
		return res, fmt.Errorf("mongosh did not finish before the time limit for %s", serverLabel(uri))
	}
	if waitErr != nil {
		if ctx.Err() == context.Canceled {
			return res, ErrCancelled
		}
		label := serverLabel(uri)
		detail := firstErrorLine(res.Stderr, "")
		if detail != "" {
			return res, fmt.Errorf("%s: %s", label, detail)
		}
		return res, fmt.Errorf("%s: mongosh failed: %w", label, waitErr)
	}

	// Scripts that print instead of emit() stay compatible: when no batch was
	// produced, turn the printed lines into rows with the existing text rules,
	// still under the row limit.
	if streamedRows == 0 && len(logLines) > 0 {
		if cols, rows, ok := splitPrinted(logLines, text); ok {
			if opts.MaxRows > 0 && len(rows) > opts.MaxRows {
				return res, &RowLimitError{Limit: opts.MaxRows}
			}
			for _, row := range rows {
				if err := opts.Row(row); err != nil {
					return res, err
				}
			}
			res.Columns = cols
			res.TextFallback = true
		} else {
			if opts.MaxRows > 0 && len(logLines) > opts.MaxRows {
				return res, &RowLimitError{Limit: opts.MaxRows}
			}
			for _, line := range logLines {
				if err := opts.Row(map[string]any{"output": line}); err != nil {
					return res, err
				}
			}
			res.Columns = []string{"output"}
			res.TextFallback = true
		}
		res.Log = nil
	}
	return res, nil
}

// boundedBuffer keeps stderr to a sensible size while a long streaming run
// talks. It keeps the last 1 MiB.
type boundedBuffer struct {
	buf bytes.Buffer
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	const limit = 1 << 20
	if b.buf.Len()+len(p) > limit {
		trimmed := b.buf.Bytes()
		if len(trimmed) > limit/2 {
			trimmed = trimmed[len(trimmed)-limit/2:]
		}
		b.buf.Reset()
		b.buf.Write(trimmed)
	}
	if len(p) > limit {
		p = p[len(p)-limit:]
	}
	return b.buf.Write(p)
}

func (b *boundedBuffer) String() string { return b.buf.String() }
