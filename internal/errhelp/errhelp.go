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

// Package errhelp turns tool and server error text into a small catalog of
// error kinds with a short title and a remedy. The kinds name the class of
// failure, not the runner that produced it, so the same catalog can classify
// mongosh errors now and mongo-go-driver errors after the runner moves to the
// driver.
package errhelp

import "strings"

// Error kinds. Keep these abstract: a runner maps its own error text or codes
// onto one of these values.
const (
	KindDependencyMissing = "dependency_missing"
	KindAuthentication    = "authentication_failed"
	KindNotAuthorized     = "not_authorized"
	KindTimeout           = "timeout"
	KindNetwork           = "network_unreachable"
	KindTLS               = "tls_failure"
	KindReadOnly          = "read_only"
	KindCancelled         = "cancelled"
	KindUnknown           = "unknown"
)

// Help is the user-facing meaning of one failure.
type Help struct {
	Kind   string
	Title  string
	Remedy string
}

var catalog = map[string]Help{
	KindDependencyMissing: {
		Kind:   KindDependencyMissing,
		Title:  "A required tool is missing",
		Remedy: "Install mongodb-mongosh, or set mongosh_bin in config.json to its full path, then try again.",
	},
	KindAuthentication: {
		Kind:   KindAuthentication,
		Title:  "Authentication failed",
		Remedy: "Check the user name and password. Set Auth database (authSource) to the database where the user was created, often admin.",
	},
	KindNotAuthorized: {
		Kind:   KindNotAuthorized,
		Title:  "The login is not allowed to do that",
		Remedy: "The MongoDB login lacks the role for this database or command. Ask an administrator to check its roles.",
	},
	KindTimeout: {
		Kind:   KindTimeout,
		Title:  "The operation ran out of time",
		Remedy: "Check the host, port and network, narrow the query with a filter or limit, or raise timeout_seconds.",
	},
	KindNetwork: {
		Kind:   KindNetwork,
		Title:  "Cannot reach the MongoDB server",
		Remedy: "Check the host, port and network path, and that the server is running and accepts connections from this machine.",
	},
	KindTLS: {
		Kind:   KindTLS,
		Title:  "TLS connection failed",
		Remedy: "Check that TLS is enabled for this server (tls=true or the right connection option), and that its certificate and host name match. Use tlsCAFile for a private CA.",
	},
	KindReadOnly: {
		Kind:   KindReadOnly,
		Title:  "This data source is read only",
		Remedy: "Change the script to a read query. Writing is not supported.",
	},
	KindCancelled: {
		Kind:   KindCancelled,
		Title:  "The run was cancelled",
		Remedy: "Run it again when you are ready, or make the script smaller if it takes too long.",
	},
	KindUnknown: {
		Kind:   KindUnknown,
		Title:  "The command failed",
		Remedy: "Open Technical details and check the Troubleshooting table in README.md for the error text.",
	},
}

// Explain classifies raw error text. It never returns an empty Help.
func Explain(raw string) Help {
	text := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case text == "":
		return catalog[KindUnknown]
	case containsAny(text,
		"mongosh is not installed", "not on path", "executable file not found", "no such file or directory"):
		return catalog[KindDependencyMissing]
	case containsAny(text,
		"this data source is read only", "is a write. ask an administrator", "__mongoscoop_read_only__"):
		return catalog[KindReadOnly]
	case containsAny(text, "the run was cancelled"):
		return catalog[KindCancelled]
	case containsAny(text,
		"authentication failed", "authenticationfailed", "bad auth", "auth failed",
		"invalid credentials", "code 18", "code: 18"):
		return catalog[KindAuthentication]
	case containsAny(text,
		"not authorized", "unauthorized", "code 13", "code: 13"):
		return catalog[KindNotAuthorized]
	case containsAny(text,
		"ssl", "tls handshake", "tls alert", "tls error", "tlsv1", "x509",
		"certificate", "self signed", "self-signed"):
		return catalog[KindTLS]
	case containsAny(text,
		"did not finish before the time limit", "exceeded time limit", "exceededtimelimit",
		"deadline exceeded"):
		return catalog[KindTimeout]
	case containsAny(text,
		"connection refused", "econnrefused", "no such host", "getaddrinfo", "enotfound",
		"name or service not known", "server selection", "network error",
		"connection reset", "connection closed", "connection timed out", "i/o timeout",
		"host unreachable", "no route to host", "could not connect", "failed to connect"):
		return catalog[KindNetwork]
	case containsAny(text, "timed out", "timeout"):
		return catalog[KindTimeout]
	default:
		return catalog[KindUnknown]
	}
}

func containsAny(text string, patterns ...string) bool {
	for _, pattern := range patterns {
		if strings.Contains(text, pattern) {
			return true
		}
	}
	return false
}
