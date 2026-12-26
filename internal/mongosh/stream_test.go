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
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRunStreamBatchesColumnsAndRows(t *testing.T) {
	var rows []map[string]any
	var columns []string
	out, err := runner(t).RunStream(context.Background(), "mongodb://localhost/test", "// FAKE_STREAM_SMALL", TextNoHeader, StreamOptions{
		Columns: func(newColumns []string) error {
			columns = append(columns, newColumns...)
			return nil
		},
		Row: func(row map[string]any) error {
			rows = append(rows, row)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if out.TextFallback {
		t.Fatal("a batch stream was marked as text fallback")
	}
	if len(rows) != 4 {
		t.Fatalf("rows = %v", rows)
	}
	if rows[0]["name"] != "ana" || rows[0]["code"] != "007" {
		t.Fatalf("first row = %v", rows[0])
	}
	wantCols := []string{"name", "total", "customer", "code", "extra"}
	if !reflect.DeepEqual(columns, wantCols) {
		t.Fatalf("columns = %v, want %v", columns, wantCols)
	}
}

func TestRunStreamStopsEarlyOnRowLimit(t *testing.T) {
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	count := 0
	_, err := runner(t).RunStream(ctx, "mongodb://localhost/test", "// FAKE_STREAM_FOREVER", TextNoHeader, StreamOptions{
		MaxRows: 25,
		Row: func(map[string]any) error {
			count++
			return nil
		},
	})
	var limit *RowLimitError
	if !errors.As(err, &limit) || limit.Limit != 25 {
		t.Fatalf("error = %v, want RowLimitError(25)", err)
	}
	if count != 25 {
		t.Fatalf("consumed %d rows, want 25", count)
	}
	if time.Since(started) > 3*time.Second {
		t.Fatalf("row limit stop took %s; mongosh was not killed early", time.Since(started))
	}
}

func TestRunStreamCancelStopsPromptly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	seen := false
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()
	started := time.Now()
	_, err := runner(t).RunStream(ctx, "mongodb://localhost/test", "// FAKE_STREAM_SLOW", TextNoHeader, StreamOptions{
		Row: func(map[string]any) error {
			seen = true
			return nil
		},
	})
	if !errors.Is(err, ErrCancelled) {
		t.Fatalf("error = %v, want ErrCancelled", err)
	}
	if !seen {
		t.Fatal("the batch before cancel was not delivered")
	}
	if time.Since(started) > 3*time.Second {
		t.Fatalf("cancel took %s; mongosh was not stopped promptly", time.Since(started))
	}
}

func TestRunStreamConsumerBackpressureAndError(t *testing.T) {
	boom := errors.New("disk full")
	count := 0
	_, err := runner(t).RunStream(context.Background(), "mongodb://localhost/test", "// FAKE_STREAM_SMALL", TextNoHeader, StreamOptions{
		Row: func(map[string]any) error {
			count++
			time.Sleep(10 * time.Millisecond)
			if count == 2 {
				return boom
			}
			return nil
		},
	})
	if !errors.Is(err, boom) {
		t.Fatalf("consumer error = %v, want the row error", err)
	}
	if count != 2 {
		t.Fatalf("consumer saw %d rows after its error", count)
	}
}

func TestRunStreamFailureReturnsMongoshError(t *testing.T) {
	var rows []map[string]any
	_, err := runner(t).RunStream(context.Background(), "mongodb://localhost/test", "// FAKE_STREAM_FAIL", TextNoHeader, StreamOptions{
		Row: func(row map[string]any) error {
			rows = append(rows, row)
			return nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), "MongoNetworkError") {
		t.Fatalf("error = %v, want the mongosh connection error", err)
	}
	if len(rows) != 1 || rows[0]["name"] != "partial" {
		t.Fatalf("rows before failure = %v", rows)
	}
}

func TestRunStreamTextFallbackAndLimit(t *testing.T) {
	var rows []map[string]any
	out, err := runner(t).RunStream(context.Background(), "mongodb://localhost/test", "// FAKE_STREAM_TEXT", TextNoHeader, StreamOptions{
		Row: func(row map[string]any) error {
			rows = append(rows, row)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.TextFallback || len(rows) != 3 {
		t.Fatalf("text fallback: out=%+v rows=%v", out, rows)
	}
	rows = nil
	_, err = runner(t).RunStream(context.Background(), "mongodb://localhost/test", "// FAKE_STREAM_TEXT", TextNoHeader, StreamOptions{
		MaxRows: 2,
		Row: func(row map[string]any) error {
			rows = append(rows, row)
			return nil
		},
	})
	var limit *RowLimitError
	if !errors.As(err, &limit) {
		t.Fatalf("text fallback limit error = %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("rows passed before rejecting over-limit text = %v", rows)
	}
}
