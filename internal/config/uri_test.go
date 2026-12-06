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
