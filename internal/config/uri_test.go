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

import "testing"

func TestURIStringIsUsedAsIs(t *testing.T) {
	raw := "mongodb+srv://reader:p%40ss@cluster0.example.net/sales?retryWrites=true"
	conn := Connection{URIString: "  " + raw + "  "}
	got, err := conn.URI()
	if err != nil {
		t.Fatalf("a pasted connection string should work: %v", err)
	}
	if got != raw {
		t.Errorf("URI = %q, want the string exactly as pasted", got)
	}
}

func TestURIStringIgnoresFields(t *testing.T) {
	// A half-filled field grid must not win over the pasted string.
	conn := Connection{
		Host:      "localhost",
		Port:      "1",
		URIString: "mongodb://db.internal:27017/sales",
	}
	got, err := conn.URI()
	if err != nil {
		t.Fatal(err)
	}
	if got != "mongodb://db.internal:27017/sales" {
		t.Errorf("URI = %q", got)
	}
}

// The table reads the server, the database and the login out of a pasted string,
// so a source saved as one string is not a row of dashes.
func TestURIStringGivesTheReadableParts(t *testing.T) {
	conn := Connection{URIString: "mongodb://reader:p%40ss@db.internal:27018/sales?authSource=admin"}
	if got := conn.Where(); got != "db.internal:27018" {
		t.Errorf("where = %q", got)
	}
	if got := conn.DatabaseName(); got != "sales" {
		t.Errorf("database = %q", got)
	}
	if got := conn.LoginName(); got != "reader" {
		t.Errorf("login = %q", got)
	}

	// A string that names no database and no login answers with nothing.
	bare := Connection{URIString: "mongodb://db.internal:27017"}
	if got := bare.DatabaseName(); got != "" {
		t.Errorf("database of a bare string = %q", got)
	}
	if got := bare.LoginName(); got != "" {
		t.Errorf("login of a bare string = %q", got)
	}

	// An SRV string has the same three parts, and no port to show.
	srv := Connection{URIString: "mongodb+srv://reader:pw@cluster0.example.net/sales?retryWrites=true"}
	if got := srv.Where(); got != "cluster0.example.net" {
		t.Errorf("where of an SRV string = %q", got)
	}
	if got := srv.DatabaseName(); got != "sales" {
		t.Errorf("database of an SRV string = %q", got)
	}
	if got := srv.LoginName(); got != "reader" {
		t.Errorf("login of an SRV string = %q", got)
	}

	// A connection saved as fields keeps its own values.
	typed := Connection{Host: "localhost", Port: "27017", Database: "sales", Username: "testuser"}
	if got := typed.DatabaseName(); got != "sales" {
		t.Errorf("database of a fields connection = %q", got)
	}
	if got := typed.LoginName(); got != "testuser" {
		t.Errorf("login of a fields connection = %q", got)
	}
}

func TestURIStringRejected(t *testing.T) {
	for _, bad := range []string{
		"https://db.internal:27017",
		"db.internal:27017",
		"mongodb://",
	} {
		if _, err := (Connection{URIString: bad}).URI(); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func TestURIStringBecomesTheName(t *testing.T) {
	cfg := Default()
	id := cfg.PutConnection(Connection{URIString: "mongodb://user:pw@db.internal:27018/sales?authSource=admin"})

	conn, ok := cfg.FindConnection(id)
	if !ok {
		t.Fatal("the connection cannot be found")
	}
	if conn.Name != "db.internal:27018" {
		t.Errorf("name = %q, want the host from the string and no password", conn.Name)
	}
	if conn.URIString == "" {
		t.Error("the connection string was dropped")
	}
}
