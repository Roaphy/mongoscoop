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

// Package testfake is a stand-in for the mongosh binary.
//
// A test starts the test binary itself as "mongosh" (the runner is pointed at
// os.Args[0]) with FAKE_MONGOSH=1, and TestMain hands control to Main here.
// That means the whole path — temp file, process, markers, CSV — is exercised
// without a MongoDB server.
package testfake

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// ModeEnv switches the test binary into fake mongosh mode.
	ModeEnv = "FAKE_MONGOSH"

	columns = "__MONGOSCOOP_COLS__"
	rows    = "__MONGOSCOOP_ROWS__"
)

// Enabled reports whether this process should act as mongosh.
func Enabled() bool { return os.Getenv(ModeEnv) == "1" }

// probeFailure prints the error a probe asks for through FAKE_PING_FAIL.
func probeFailure(mode string) {
	switch mode {
	case "auth":
		fmt.Fprintln(os.Stderr, "MongoServerError: Authentication failed.")
	case "network":
		fmt.Fprintln(os.Stderr, "MongoNetworkError: connect ECONNREFUSED 127.0.0.1:27017")
	case "tls":
		fmt.Fprintln(os.Stderr, "MongoServerSelectionError: SSL TLS handshake failed: self signed certificate")
	case "timeout":
		fmt.Fprintln(os.Stderr, "MongoServerError: ExceededTimeLimit: operation exceeded time limit")
	default:
		fmt.Fprintln(os.Stderr, "MongoServerError: "+mode)
	}
}

// fakeExplainPlan answers the query plan modes used by the web tests.
func fakeExplainPlan(mode string) string {
	switch mode {
	case "collscan":
		return `{"queryPlanner":{"winningPlan":{"stage":"COLLSCAN","direction":"forward"}},"executionStats":{"nReturned":2,"executionTimeMillis":5,"totalKeysExamined":0,"totalDocsExamined":250000}}`
	case "blocking_sort":
		return `{"queryPlanner":{"winningPlan":{"stage":"SORT","sortPattern":{"created_at":-1},"inputStage":{"stage":"COLLSCAN","direction":"forward"}}},"executionStats":{"nReturned":5,"executionTimeMillis":9,"totalKeysExamined":0,"totalDocsExamined":120}}`
	case "over_threshold":
		return `{"queryPlanner":{"winningPlan":{"stage":"FETCH","inputStage":{"stage":"IXSCAN","indexName":"status_1"}}},"executionStats":{"nReturned":3,"executionTimeMillis":4,"totalKeysExamined":100001,"totalDocsExamined":100001}}`
	case "missing_stats":
		return `{"queryPlanner":{"winningPlan":{"stage":"FETCH","inputStage":{"stage":"IXSCAN","indexName":"status_1"}}}}`
	case "malformed":
		return `{not json`
	default:
		return `{"queryPlanner":{"winningPlan":{"stage":"FETCH","inputStage":{"stage":"IXSCAN","indexName":"status_1","keyPattern":{"status":1}}}},"executionStats":{"nReturned":3,"executionTimeMillis":1,"totalKeysExamined":3,"totalDocsExamined":3}}`
	}
}

// Main reads the script the runner wrote and answers like mongosh would.
func Main() int {
	script := ""
	args := os.Args[1:]
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-v") {
		if delay := os.Getenv("FAKE_MONGOSH_VERSION_DELAY"); delay != "" {
			if d, err := time.ParseDuration(delay); err == nil && d > 0 {
				time.Sleep(d)
			}
		}
		version := os.Getenv("FAKE_MONGOSH_VERSION")
		if version == "" {
			version = "2.5.0"
		}
		fmt.Println(version)
		return 0
	}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--file":
			if i+1 < len(args) {
				data, err := os.ReadFile(args[i+1])
				if err != nil {
					fmt.Fprintf(os.Stderr, "cannot read %s\n", args[i+1])
					return 3
				}
				script = string(data)
				i++
			}
		case "--eval":
			if i+1 < len(args) {
				script = args[i+1]
				i++
			}
		}
	}

	switch {
	case strings.Contains(script, "FAKE_STREAM_FOREVER"):
		for i := 0; ; i++ {
			rows := make([]map[string]any, 20)
			for j := range rows {
				rows[j] = map[string]any{"n": i*20 + j, "text": "row", "code": "007"}
			}
			line, _ := json.Marshal(map[string]any{"columns": []string{"n", "text", "code"}, "rows": rows})
			fmt.Println("__MONGOSCOOP_STREAM__" + string(line))
			time.Sleep(10 * time.Millisecond)
		}
	case strings.Contains(script, "FAKE_STREAM_PROXY"):
		first := strings.SplitN(strings.TrimSpace(script), "\n", 2)[0]
		uri := ""
		const prefix = "db = connect("
		if strings.HasPrefix(first, prefix) && strings.HasSuffix(first, ");") {
			inner := strings.TrimSuffix(strings.TrimPrefix(first, prefix), ");")
			_ = json.Unmarshal([]byte(inner), &uri)
		}
		parsed, _ := url.Parse(uri)
		q := parsed.Query()
		args := strings.Join(os.Args[1:], " ")
		row := map[string]string{
			"db_host":        parsed.Host,
			"proxy_host":     q.Get("proxyHost"),
			"proxy_port":     q.Get("proxyPort"),
			"proxy_auth_set": strconv.FormatBool(q.Get("proxyUsername") != "" && q.Get("proxyPassword") != ""),
			"args_safe":      strconv.FormatBool(!strings.Contains(args, "proxyPassword") && !strings.Contains(args, "dbpass")),
			"downgrade":      strconv.FormatBool(strings.Contains(uri, "tlsAllowInvalidHostnames") || strings.Contains(uri, "tlsInsecure") || strings.Contains(uri, "tlsAllowInvalidCertificates")),
		}
		line, _ := json.Marshal(map[string]any{
			"columns": []string{"db_host", "proxy_host", "proxy_port", "proxy_auth_set", "args_safe", "downgrade"},
			"rows":    []map[string]string{row},
		})
		fmt.Println("__MONGOSCOOP_STREAM__" + string(line))
		return 0
	case strings.Contains(script, "FAKE_STREAM_SMALL"):
		fmt.Println("__MONGOSCOOP_STREAM__" + `{"columns":["name","total","customer","code"],"rows":[{"name":"ana","total":12.5,"customer":{"name":"ACME"},"code":"007"},{"name":"bo","total":"21","customer":{"name":"Beta"},"code":"0042"}]}`)
		fmt.Println("__MONGOSCOOP_STREAM__" + `{"columns":["extra"],"rows":[{"name":"cy","total":3,"extra":{"$date":"2026-11-10T10:00:00.000Z"}},{"name":"di","total":4,"code":"008","extra":null}]}`)
		return 0
	case strings.Contains(script, "FAKE_STREAM_FAIL"):
		fmt.Println("__MONGOSCOOP_STREAM__" + `{"columns":["name"],"rows":[{"name":"partial"}]}`)
		fmt.Fprintln(os.Stderr, "MongoNetworkError: connect ECONNREFUSED 127.0.0.1:27017")
		return 1
	case strings.Contains(script, "FAKE_STREAM_SLOW"):
		fmt.Println("__MONGOSCOOP_STREAM__" + `{"columns":["name"],"rows":[{"name":"slow"}]}`)
		time.Sleep(10 * time.Second)
		return 0
	case strings.Contains(script, "FAKE_STREAM_TEXT"):
		fmt.Println("one")
		fmt.Println("two")
		fmt.Println("three")
		return 0
	case strings.Contains(script, "// mongoscoop explain"):
		mode := os.Getenv("FAKE_EXPLAIN")
		if mode == "slow" {
			time.Sleep(5 * time.Second)
			fmt.Println("finally")
			return 0
		}
		plan := fakeExplainPlan(mode)
		row, _ := json.Marshal([]map[string]string{{"plan": plan}})
		fmt.Println(columns + `["plan"]`)
		fmt.Println(rows + string(row))
		return 0
	case strings.Contains(script, "FAKE_TRANSIENT"):
		countPath := os.Getenv("FAKE_TRANSIENT_FILE")
		if countPath != "" {
			data, err := os.ReadFile(countPath)
			if err == nil {
				remaining, _ := strconv.Atoi(strings.TrimSpace(string(data)))
				if remaining > 0 {
					_ = os.WriteFile(countPath, []byte(strconv.Itoa(remaining-1)), 0o600)
					message := os.Getenv("FAKE_TRANSIENT_ERROR")
					if message == "" {
						message = "MongoNetworkError: connect ECONNREFUSED 127.0.0.1:27017"
					}
					fmt.Fprintln(os.Stderr, message)
					return 1
				}
			}
		}
		fmt.Println(columns + `["name"]`)
		fmt.Println(rows + `[{"name":"ok"}]`)
		return 0
	case strings.Contains(script, "// mongoscoop summary"):
		if os.Getenv("FAKE_SUMMARY_SLOW") == "1" {
			time.Sleep(5 * time.Second)
			fmt.Println("finally")
			return 0
		}
		if os.Getenv("FAKE_SUMMARY_EMPTY") == "1" {
			return 0
		}
		fmt.Println(columns + `["status","count"]`)
		fmt.Println(rows + `[{"status":"paid","count":3},{"status":"new","count":1}]`)
		return 0
	case strings.Contains(script, "FAKE_SLOW"):
		time.Sleep(5 * time.Second)
		fmt.Println("finally")
		return 0
	case strings.Contains(script, "FAKE_RUN_FAIL_NETWORK"):
		fmt.Fprintln(os.Stderr, "MongoNetworkError: connect ECONNREFUSED 127.0.0.1:27017")
		return 1
	case strings.Contains(script, "FAKE_RUN_FAIL_TLS"):
		fmt.Fprintln(os.Stderr, "MongoServerSelectionError: SSL TLS handshake failed: self signed certificate")
		return 1
	case strings.Contains(script, "FAKE_RUN_FAIL_TIMEOUT"):
		fmt.Fprintln(os.Stderr, "MongoServerError: ExceededTimeLimit: operation exceeded time limit")
		return 1
	case strings.Contains(script, "FAKE_FAIL"):
		fmt.Fprintln(os.Stderr, "MongoServerError: Authentication failed.")
		return 1
	case strings.Contains(script, "FAKE_PROXY"):
		// Reports the proxy options from the connect line without printing the
		// database password or the loopback proxy password.
		first := strings.SplitN(strings.TrimSpace(script), "\n", 2)[0]
		uri := ""
		const prefix = "db = connect("
		if strings.HasPrefix(first, prefix) && strings.HasSuffix(first, ");") {
			inner := strings.TrimSuffix(strings.TrimPrefix(first, prefix), ");")
			_ = json.Unmarshal([]byte(inner), &uri)
		}
		parsed, _ := url.Parse(uri)
		q := parsed.Query()
		args := strings.Join(os.Args[1:], " ")
		row, _ := json.Marshal([]map[string]string{{
			"db_host":        parsed.Host,
			"proxy_host":     q.Get("proxyHost"),
			"proxy_port":     q.Get("proxyPort"),
			"proxy_auth_set": strconv.FormatBool(q.Get("proxyUsername") != "" && q.Get("proxyPassword") != ""),
			"args_safe":      strconv.FormatBool(!strings.Contains(args, "proxyPassword") && !strings.Contains(args, "dbpass")),
			"downgrade":      strconv.FormatBool(strings.Contains(uri, "tlsAllowInvalidHostnames") || strings.Contains(uri, "tlsInsecure") || strings.Contains(uri, "tlsAllowInvalidCertificates")),
		}})
		fmt.Println(columns + `["db_host","proxy_host","proxy_port","proxy_auth_set","args_safe","downgrade"]`)
		fmt.Println(rows + string(row))
		return 0
	case strings.Contains(script, "FAKE_ARGS"):
		// The arguments and the first script line, so a test can prove that the
		// connection string stays out of the process arguments.
		first := strings.SplitN(strings.TrimSpace(script), "\n", 2)[0]
		row, _ := json.Marshal([]map[string]string{{
			"args":    strings.Join(os.Args[1:], " | "),
			"connect": first,
		}})
		fmt.Println(columns + `["args","connect"]`)
		fmt.Println(rows + string(row))
		return 0
	case strings.Contains(script, "listDatabases") && os.Getenv("FAKE_PING_FAIL") != "":
		probeFailure(os.Getenv("FAKE_PING_FAIL"))
		return 1
	case strings.Contains(script, "listDatabases") && os.Getenv("FAKE_DB_NULL") == "1":
		fmt.Println("null")
		return 0
	case strings.Contains(script, "listDatabases"):
		fmt.Println(`["admin","sales","warehouse"]`)
		return 0
	case strings.Contains(script, "db.version()") && os.Getenv("FAKE_PING_FAIL") != "":
		probeFailure(os.Getenv("FAKE_PING_FAIL"))
		return 1
	case strings.Contains(script, "db.version()"):
		fmt.Println(`{"version":"8.0.4","ping":1}`)
		return 0
	case strings.Contains(script, "FAKE_CSV"):
		fmt.Println("Date_created_at,transaction_id,amount")
		fmt.Println(`"2026-11-10","1320000162","190.00"`)
		fmt.Println(`"2026-11-11","1320000163","{""LOGIN"":""x"",""PIN"":""y""}"`)
		return 0
	case strings.Contains(script, "FAKE_TEXT"):
		fmt.Println("first line")
		fmt.Println("second line")
		return 0
	case strings.Contains(script, "FAKE_JSON"):
		fmt.Println(`[{"name":"cid","total":5},{"name":"dee","total":7}]`)
		return 0
	case strings.Contains(script, "FAKE_ZEROS"):
		fmt.Println(columns + `["invoice","amount"]`)
		fmt.Println(rows + `[{"invoice":"007","amount":12.5},{"invoice":"0042","amount":7}]`)
		return 0
	case strings.Contains(script, "FAKE_TYPED"):
		fmt.Println(columns + `["code","long_id","amount","when","tags","note"]`)
		fmt.Println(rows + `[{"code":"007","long_id":"13200001620261100021","amount":12.5,"when":{"$date":"2026-11-10T10:00:00.000Z"},"tags":["a","b"],"note":"first"},{"code":"0042","long_id":"13200001620261100022","amount":7,"when":{"$date":"2026-11-11T10:00:00.000Z"},"tags":["c"]}]`)
		return 0
	// The guard fronts every script now, so its marker is in every file. Only
	// a script that asks for the guard's answer by name gets it; the marker
	// alone must not shadow the FAKE_ROWS answer below.
	case strings.Contains(script, "FAKE_GUARD"):
		fmt.Println(columns + `["guard"]`)
		fmt.Println(rows + `[{"guard":"on"}]`)
		return 0
	case strings.Contains(script, "FAKE_ROWS"):
		// The guard now fronts every script, so the marker is always somewhere
		// in the text; only the part after it belongs to the script this test
		// sent. A test that wants the guard's own answer asks for it by name.
		body := script[strings.LastIndex(script, "FAKE_ROWS"):]
		if strings.Contains(body, "FAKE_GUARD") {
			fmt.Println(columns + `["guard"]`)
			fmt.Println(rows + `[{"guard":"on"}]`)
			return 0
		}
		fmt.Println("read 2 documents")
		fmt.Println(columns + `["name","total","customer.name"]`)
		fmt.Println(rows + `[{"name":"ana","total":12.5,"customer":{"name":"ACME"}},{"name":"bo","total":21,"customer":{"name":"Beta"}}]`)
		return 0
	}
	return 0
}
