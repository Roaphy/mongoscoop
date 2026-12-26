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

package config

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/Roaphy/mongoscoop/internal/sshtunnel"
)

// ConnectionProblem is one failed check on a connection. Field is the box in
// the form that must change, Part names the failing part of the connection,
// and Message is the line the page shows.
type ConnectionProblem struct {
	Field   string `json:"field"`
	Part    string `json:"part"`
	Message string `json:"message"`
}

func (p *ConnectionProblem) Error() string { return p.Message }

func fieldProblem(field, part, message string) *ConnectionProblem {
	return &ConnectionProblem{Field: field, Part: part, Message: message}
}

var boolConnectionOptions = map[string]bool{
	"tls":                         true,
	"ssl":                         true,
	"tlsinsecure":                 true,
	"tlsallowinvalidcertificates": true,
	"tlsallowinvalidhostnames":    true,
	"directconnection":            true,
	"retrywrites":                 true,
	"retryreads":                  true,
	"ipv6":                        true,
	"loadbalanced":                true,
}

// ValidateConnection checks everything the form can check before mongosh is
// started. Every problem names the field in the page and the part of the
// connection string or settings that is wrong.
func ValidateConnection(c Connection, uriMode bool) *ConnectionProblem {
	if strings.TrimSpace(c.Name) == "" {
		return fieldProblem("name", "Name", "Name: give the data source a name.")
	}
	if uriMode {
		if problem := validateConnectionString(strings.TrimSpace(c.URIString)); problem != nil {
			return problem
		}
	} else {
		host := strings.Trim(strings.TrimSpace(c.Host), "[]")
		if host == "" {
			return fieldProblem("host", "Host", "Host: enter a host name or IP address.")
		}
		if !validHost(host) {
			return fieldProblem("host", "Host", fmt.Sprintf("Host: %q is not a server name or IP address.", host))
		}
		port := strings.TrimSpace(c.Port)
		if port == "" {
			port = "27017"
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return fieldProblem("port", "Port", fmt.Sprintf("Port: %q is not a number between 1 and 65535.", port))
		}
		database := strings.Trim(strings.TrimSpace(c.Database), "/")
		if database == "" {
			return fieldProblem("database", "Database", "Database: enter a database name.")
		}
		if !validDatabaseName(database) {
			return fieldProblem("database", "Database", fmt.Sprintf("Database: %q is not a valid database name.", database))
		}
		authDatabase := strings.TrimSpace(c.AuthDatabase)
		if authDatabase != "" && !validDatabaseName(authDatabase) {
			return fieldProblem("auth_database", "Auth database", fmt.Sprintf("Auth database: %q is not a valid database name.", authDatabase))
		}
		username := strings.TrimSpace(c.Username)
		if username == "" {
			return fieldProblem("username", "User", "User: enter the user name.")
		}
		if hasControl(username) {
			return fieldProblem("username", "User", "User: remove control characters from the user name.")
		}
		if c.Password == "" {
			return fieldProblem("password", "Password", "Password: enter the password.")
		}
		if problem := validateOptions(c.Options, "options", "Extra options"); problem != nil {
			return problem
		}
	}
	return validateSSHConnection(c, uriMode)
}

// validateSSHConnection checks the optional jump host settings and the
// combinations that cannot use a SOCKS5 tunnel safely.
func validateSSHConnection(c Connection, uriMode bool) *ConnectionProblem {
	anySSH := strings.TrimSpace(c.SSHHost) != "" || strings.TrimSpace(c.SSHPort) != "" ||
		strings.TrimSpace(c.SSHUser) != "" || strings.TrimSpace(c.SSHAuth) != "" ||
		strings.TrimSpace(c.SSHKeyPath) != "" || strings.TrimSpace(c.SSHKnownHosts) != "" ||
		strings.TrimSpace(c.SSHFingerprint) != "" || c.SSHPassword != "" || c.SSHPassphrase != ""
	if !anySSH {
		return nil
	}
	if strings.TrimSpace(c.SSHHost) == "" {
		return fieldProblem("ssh_host", "SSH host", "SSH host: enter the jump host name or IP address.")
	}
	if err := sshtunnel.Validate(c.SSHConfig()); err != nil {
		field := "ssh_host"
		part := "SSH jump host"
		msg := err.Error()
		switch {
		case strings.HasPrefix(msg, "SSH host:"):
			field, part = "ssh_host", "SSH host"
		case strings.HasPrefix(msg, "SSH port:"):
			field, part = "ssh_port", "SSH port"
		case strings.HasPrefix(msg, "SSH user:"):
			field, part = "ssh_user", "SSH user"
		case strings.HasPrefix(msg, "SSH password:"):
			field, part = "ssh_password", "SSH password"
		case strings.HasPrefix(msg, "SSH authentication:"):
			field, part = "ssh_auth", "SSH authentication"
		case strings.HasPrefix(msg, "SSH private key"):
			field, part = "ssh_key_path", "SSH private key"
		case strings.HasPrefix(msg, "SSH known_hosts"):
			field, part = "ssh_known_hosts", "SSH known_hosts file"
		case strings.HasPrefix(msg, "SSH fingerprint:"):
			field, part = "ssh_fingerprint", "SSH fingerprint"
		case strings.HasPrefix(msg, "SSH host key"):
			field, part = "ssh_fingerprint", "SSH host key"
		}
		return fieldProblem(field, part, msg)
	}
	if uriMode {
		raw := strings.TrimSpace(c.URIString)
		if strings.HasPrefix(strings.ToLower(raw), "mongodb+srv://") {
			return fieldProblem("uri", "Connection string (SSH)", "SSH jump host: mongodb+srv:// is not supported with SSH; use mongodb:// with the database host and port.")
		}
		if parsed, err := url.Parse(raw); err == nil {
			for key := range parsed.Query() {
				switch strings.ToLower(key) {
				case "proxyhost", "proxyport", "proxyusername", "proxypassword":
					return fieldProblem("uri", "Connection string (SSH)", "SSH jump host: remove proxyHost, proxyPort, proxyUsername and proxyPassword from the connection string.")
				}
			}
		}
	} else {
		for key := range parseOptions(c.Options) {
			switch strings.ToLower(strings.TrimSpace(key)) {
			case "proxyhost", "proxyport", "proxyusername", "proxypassword":
				return fieldProblem("options", "Extra options (SSH)", "SSH jump host: remove proxyHost, proxyPort, proxyUsername and proxyPassword from Extra options.")
			}
		}
	}
	return nil
}

func validDatabaseName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
		switch r {
		case '/', '\\', '.', ' ', '"', '$', '*', '<', '>', ':', '|', '?':
			return false
		}
	}
	return true
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// validateOptions checks the "Extra options" box, which holds key=value pairs
// such as tls=true&replicaSet=rs0.
func validateOptions(raw, field, part string) *ConnectionProblem {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimLeft(raw, "?&")
	if raw == "" {
		return nil
	}
	seen := map[string]string{}
	for _, item := range strings.Split(raw, "&") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		key, value, ok := strings.Cut(item, "=")
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if !ok || key == "" {
			label := part
			if key != "" {
				label = part + " (" + key + ")"
			}
			return fieldProblem(field, label, fmt.Sprintf("%s: use key=value pairs, for example tls=true.", part))
		}
		if !validOptionKey(key) {
			return fieldProblem(field, part+" ("+key+")", fmt.Sprintf("%s: %q is not a valid option name.", part, key))
		}
		if problem := validateOneOption(key, value, field, part, seen, false); problem != nil {
			return problem
		}
	}
	return checkTLSConflict(seen, field, part)
}

func validateConnectionString(raw string) *ConnectionProblem {
	if raw == "" {
		return fieldProblem("uri", "Connection string", "Connection string: paste the connection string.")
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f {
			return fieldProblem("uri", "Connection string", "Connection string: remove spaces and line breaks.")
		}
	}
	if strings.Contains(raw, "#") {
		return fieldProblem("uri", "Connection string", "Connection string: remove the # part.")
	}
	schemeEnd := strings.Index(raw, "://")
	if schemeEnd <= 0 {
		return fieldProblem("uri", "Connection string (scheme)", "Connection string (scheme): start with mongodb:// or mongodb+srv://.")
	}
	scheme := strings.ToLower(raw[:schemeEnd])
	if scheme != "mongodb" && scheme != "mongodb+srv" {
		return fieldProblem("uri", "Connection string (scheme)", "Connection string (scheme): start with mongodb:// or mongodb+srv://.")
	}
	rest := raw[schemeEnd+3:]
	authority := rest
	tail := ""
	if end := strings.IndexAny(rest, "/?"); end >= 0 {
		authority, tail = rest[:end], rest[end:]
	}
	if authority == "" {
		return fieldProblem("uri", "Connection string (host)", "Connection string (host): no host is given.")
	}
	hostPart := authority
	if at := strings.LastIndex(authority, "@"); at >= 0 {
		if problem := validateLoginPart(authority[:at]); problem != nil {
			return problem
		}
		hostPart = authority[at+1:]
	}
	if hostPart == "" {
		return fieldProblem("uri", "Connection string (host)", "Connection string (host): no host is given.")
	}
	if scheme == "mongodb+srv" && strings.Contains(hostPart, ",") {
		return fieldProblem("uri", "Connection string (host)", "Connection string: mongodb+srv:// takes one host name; use mongodb:// for a host list.")
	}
	for _, entry := range strings.Split(hostPart, ",") {
		if problem := validateURIAddress(entry, scheme == "mongodb+srv"); problem != nil {
			return problem
		}
	}

	pathPart, query := "", ""
	if strings.HasPrefix(tail, "/") {
		after := tail[1:]
		if q := strings.Index(after, "?"); q >= 0 {
			pathPart, query = after[:q], after[q+1:]
		} else {
			pathPart = after
		}
	} else if strings.HasPrefix(tail, "?") {
		query = tail[1:]
	}
	if pathPart != "" {
		database, err := url.PathUnescape(pathPart)
		if err != nil || database == "" || !validDatabaseName(database) {
			return fieldProblem("uri", "Connection string (database)", fmt.Sprintf("Connection string (database): %q is not a valid database name.", pathPart))
		}
	}
	if query != "" {
		if problem := validateURIQuery(query); problem != nil {
			return problem
		}
	}
	return nil
}

func validateLoginPart(userinfo string) *ConnectionProblem {
	if userinfo == "" {
		return fieldProblem("uri", "Connection string (login)", "Connection string (login): add a user name before the @.")
	}
	user, pass, hasPass := strings.Cut(userinfo, ":")
	if user == "" {
		return fieldProblem("uri", "Connection string (login)", "Connection string (login): add a user name before the password.")
	}
	if _, err := url.PathUnescape(user); err != nil {
		return fieldProblem("uri", "Connection string (login)", "Connection string (login): the user name has invalid percent-encoding.")
	}
	if hasPass {
		if _, err := url.PathUnescape(pass); err != nil {
			return fieldProblem("uri", "Connection string (login)", "Connection string (login): the password has invalid percent-encoding.")
		}
	}
	return nil
}

func validateURIAddress(entry string, srv bool) *ConnectionProblem {
	if entry == "" {
		return fieldProblem("uri", "Connection string (host)", "Connection string (host): a host in the list is empty.")
	}
	host, port := entry, ""
	if strings.HasPrefix(entry, "[") {
		end := strings.Index(entry, "]")
		if end < 0 {
			return fieldProblem("uri", "Connection string (host)", "Connection string (host): the IPv6 address is missing its closing bracket.")
		}
		host = entry[1:end]
		rest := entry[end+1:]
		if rest != "" {
			if !strings.HasPrefix(rest, ":") {
				return fieldProblem("uri", "Connection string (host)", fmt.Sprintf("Connection string (host): %q has text after the IPv6 bracket.", entry))
			}
			port = rest[1:]
		}
	} else {
		if strings.Count(entry, ":") > 1 {
			return fieldProblem("uri", "Connection string (host)", "Connection string (host): put an IPv6 address in [brackets].")
		}
		if colon := strings.Index(entry, ":"); colon >= 0 {
			host, port = entry[:colon], entry[colon+1:]
		}
	}
	if host == "" || !validHost(host) {
		return fieldProblem("uri", "Connection string (host)", fmt.Sprintf("Connection string (host): %q is not a server name or IP address.", host))
	}
	if port != "" {
		if srv {
			return fieldProblem("uri", "Connection string (port)", "Connection string (port): mongodb+srv:// must not give a port; remove it.")
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return fieldProblem("uri", "Connection string (port)", fmt.Sprintf("Connection string (port): port %q is not a number between 1 and 65535.", port))
		}
	}
	return nil
}

func validateURIQuery(query string) *ConnectionProblem {
	values, err := url.ParseQuery(query)
	if err != nil {
		return fieldProblem("uri", "Connection string (options)", "Connection string (options): "+err.Error())
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	seen := map[string]string{}
	for _, key := range keys {
		if !validOptionKey(key) {
			return fieldProblem("uri", "Connection string (options)", fmt.Sprintf("Connection string (options): %q is not a valid option name.", key))
		}
		for _, value := range values[key] {
			if problem := validateOneOption(key, value, "uri", "Connection string", seen, true); problem != nil {
				return problem
			}
		}
	}
	return checkTLSConflict(seen, "uri", "Connection string")
}

func validateOneOption(key, value, field, part string, seen map[string]string, uri bool) *ConnectionProblem {
	low := strings.ToLower(key)
	prefix := part
	if uri {
		prefix = "Connection string"
	}
	label := prefix + " (" + key + ")"
	if low == "authsource" {
		if value == "" || !validDatabaseName(value) {
			return fieldProblem(field, label, fmt.Sprintf("%s: authSource must be a database name.", label))
		}
		return nil
	}
	if low == "tlscafile" && value == "" {
		return fieldProblem(field, label, fmt.Sprintf("%s: tlsCAFile needs a file path.", label))
	}
	if boolConnectionOptions[low] {
		v := strings.ToLower(value)
		if v != "true" && v != "false" {
			return fieldProblem(field, label, fmt.Sprintf("%s: %s must be true or false.", label, key))
		}
		if low == "tls" || low == "ssl" {
			seen[low] = v
		}
	}
	return nil
}

func checkTLSConflict(seen map[string]string, field, part string) *ConnectionProblem {
	tls, hasTLS := seen["tls"]
	ssl, hasSSL := seen["ssl"]
	if hasTLS && hasSSL && tls != ssl {
		label := part + " (TLS)"
		return fieldProblem(field, label, label+": tls and ssl disagree; set tls= or use one value.")
	}
	return nil
}

func validOptionKey(key string) bool {
	if key == "" {
		return false
	}
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == '.':
		default:
			return false
		}
	}
	return true
}
