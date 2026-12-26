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

package errhelp

import "testing"

func TestExplainClassifiesKnownErrors(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"authentication", "MongoServerError: Authentication failed.", KindAuthentication},
		{"authentication code", "MongoServerError: command find failed: code 18", KindAuthentication},
		{"not authorized", "MongoServerError: not authorized on sales to execute command { find: \"orders\" }", KindNotAuthorized},
		{"code 13", "MongoError: code 13: not authorized", KindNotAuthorized},
		{"time limit", "mongosh did not finish before the time limit for db:27017; check the host/IP, port and network", KindTimeout},
		{"exceeded time limit", "MongoServerError: ExceededTimeLimit: operation exceeded time limit", KindTimeout},
		{"deadline", "context deadline exceeded", KindTimeout},
		{"connection refused", "MongoNetworkError: connect ECONNREFUSED 127.0.0.1:27017", KindNetwork},
		{"dns", "MongoServerSelectionError: getaddrinfo ENOTFOUND db.internal", KindNetwork},
		{"server selection", "MongoServerSelectionError: server selection timed out after 30000 ms", KindNetwork},
		{"connection reset", "MongoNetworkError: connection reset by peer", KindNetwork},
		{"tls certificate", "MongoServerSelectionError: SSL TLS handshake failed: self signed certificate", KindTLS},
		{"x509", "MongoServerError: x509 certificate validation failed", KindTLS},
		{"mongosh missing", "mongosh is not installed or not on PATH (/usr/bin/mongosh)", KindDependencyMissing},
		{"read only guard", "This data source is read only: insertOne is a write. Ask an administrator to turn off Read only for this data source.", KindReadOnly},
		{"unknown", "something unexpected happened", KindUnknown},
		{"empty", "", KindUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			help := Explain(tc.raw)
			if help.Kind != tc.want {
				t.Fatalf("Explain(%q) kind = %q, want %q", tc.raw, help.Kind, tc.want)
			}
			if help.Title == "" || help.Remedy == "" {
				t.Errorf("Explain(%q) has no title or remedy: %+v", tc.raw, help)
			}
		})
	}
}

func TestExplainIgnoresCase(t *testing.T) {
	help := Explain("AUTHENTICATION FAILED")
	if help.Kind != KindAuthentication {
		t.Fatalf("kind = %q, want %q", help.Kind, KindAuthentication)
	}
}

func TestHostNameWithTLSDoesNotBecomeTLSError(t *testing.T) {
	// A plain network error must stay a network error even when a host name
	// happens to hold letters that look like TLS.
	help := Explain("mongodb+tls-db:27017: MongoNetworkError: connect ECONNREFUSED 10.0.0.5:27017")
	if help.Kind != KindNetwork {
		t.Fatalf("kind = %q, want %q", help.Kind, KindNetwork)
	}
}
