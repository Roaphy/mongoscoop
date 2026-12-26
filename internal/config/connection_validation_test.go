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
	"strings"
	"testing"
)

func validFieldsConnection() Connection {
	return Connection{
		Name:         "Reporting",
		Host:         "localhost",
		Port:         "27017",
		Database:     "sales",
		AuthDatabase: "admin",
		Username:     "reader",
		Password:     "secret",
	}
}

func TestValidateConnectionFields(t *testing.T) {
	good := validFieldsConnection()
	if problem := ValidateConnection(good, false); problem != nil {
		t.Fatalf("a valid connection was refused: %+v", problem)
	}

	cases := []struct {
		name  string
		edit  func(*Connection)
		field string
		part  string
	}{
		{"missing name", func(c *Connection) { c.Name = " " }, "name", "Name"},
		{"missing host", func(c *Connection) { c.Host = "" }, "host", "Host"},
		{"bad host", func(c *Connection) { c.Host = "bad host" }, "host", "Host"},
		{"bad port text", func(c *Connection) { c.Port = "abc" }, "port", "Port"},
		{"port low", func(c *Connection) { c.Port = "0" }, "port", "Port"},
		{"port high", func(c *Connection) { c.Port = "65536" }, "port", "Port"},
		{"missing database", func(c *Connection) { c.Database = "" }, "database", "Database"},
		{"bad database", func(c *Connection) { c.Database = "sales$" }, "database", "Database"},
		{"bad auth database", func(c *Connection) { c.AuthDatabase = "ad min" }, "auth_database", "Auth database"},
		{"missing user", func(c *Connection) { c.Username = "" }, "username", "User"},
		{"missing password", func(c *Connection) { c.Password = "" }, "password", "Password"},
		{"option without value", func(c *Connection) { c.Options = "tls" }, "options", "Extra options"},
		{"bad tls value", func(c *Connection) { c.Options = "tls=maybe" }, "options", "Extra options (tls)"},
		{"tls and ssl conflict", func(c *Connection) { c.Options = "tls=true&ssl=false" }, "options", "Extra options (TLS)"},
		{"bad authSource", func(c *Connection) { c.Options = "authSource=bad db" }, "options", "Extra options (authSource)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn := validFieldsConnection()
			tc.edit(&conn)
			problem := ValidateConnection(conn, false)
			if problem == nil {
				t.Fatal("the connection was accepted")
			}
			if problem.Field != tc.field {
				t.Errorf("field = %q, want %q", problem.Field, tc.field)
			}
			if problem.Part != tc.part && !strings.HasPrefix(problem.Part, tc.part) {
				t.Errorf("part = %q, want %q", problem.Part, tc.part)
			}
			if problem.Message == "" {
				t.Error("the problem has no message")
			}
		})
	}

	// Options that are valid, including a leading question mark from a pasted
	// tail, pass.
	for _, options := range []string{"tls=true&replicaSet=rs0", "?authSource=admin&retryWrites=true", "tls=true&ssl=true"} {
		conn := validFieldsConnection()
		conn.Options = options
		if problem := ValidateConnection(conn, false); problem != nil {
			t.Errorf("options %q were refused: %+v", options, problem)
		}
	}
}

func TestValidateConnectionString(t *testing.T) {
	uriConn := func(raw string) Connection {
		return Connection{Name: "Pasted", URIString: raw}
	}
	valid := []string{
		"mongodb://reader:secret@localhost:27017/sales?authSource=admin",
		"mongodb://reader:secret@h1:27017,h2:27018/sales?replicaSet=rs0",
		"mongodb+srv://reader:secret@cluster.example.net/sales?retryWrites=true&w=majority",
		"mongodb://localhost",
		"mongodb://[::1]:27017/sales",
		"mongodb://reader:secret@localhost/sales?tls=true&tlsCAFile=%2Fetc%2Fca.pem",
	}
	for _, raw := range valid {
		if problem := ValidateConnection(uriConn(raw), true); problem != nil {
			t.Errorf("valid string %q was refused: %+v", raw, problem)
		}
		if _, err := uriConn(raw).URI(); err != nil {
			t.Errorf("valid string %q failed URI(): %v", raw, err)
		}
	}

	cases := []struct {
		name string
		raw  string
		part string
	}{
		{"empty", "", "Connection string"},
		{"wrong scheme", "https://db:27017", "Connection string (scheme)"},
		{"no scheme", "db:27017/sales", "Connection string (scheme)"},
		{"no host", "mongodb:///sales", "Connection string (host)"},
		{"space", "mongodb://db:27017/sales name", "Connection string"},
		{"bad port", "mongodb://db:notaport/sales", "Connection string (port)"},
		{"port high", "mongodb://db:70000/sales", "Connection string (port)"},
		{"srv port", "mongodb+srv://cluster.example.net:27017/sales", "Connection string (port)"},
		{"srv multi host", "mongodb+srv://a.example.net,b.example.net/sales", "Connection string (host)"},
		{"bad database", "mongodb://db:27017/sales$", "Connection string (database)"},
		{"empty authSource", "mongodb://db:27017/sales?authSource=", "Connection string (authSource)"},
		{"bad tls", "mongodb://db:27017/sales?tls=maybe", "Connection string (tls)"},
		{"tls conflict", "mongodb://db:27017/sales?tls=true&ssl=false", "Connection string (TLS)"},
		{"bad query escape", "mongodb://db:27017/sales?x=%zz", "Connection string (options)"},
		{"empty user", "mongodb://:secret@db:27017/sales", "Connection string (login)"},
		{"bad ipv6", "mongodb://::1:27017/sales", "Connection string (host)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			problem := ValidateConnection(uriConn(tc.raw), true)
			if problem == nil {
				t.Fatal("the connection string was accepted")
			}
			if problem.Field != "uri" {
				t.Errorf("field = %q, want uri", problem.Field)
			}
			if problem.Part != tc.part {
				t.Errorf("part = %q, want %q", problem.Part, tc.part)
			}
			if _, err := uriConn(tc.raw).URI(); err == nil {
				t.Error("URI() accepted the same bad string")
			}
		})
	}
}
