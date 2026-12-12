package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const pastedURI = "mongodb://testuser:testpass@localhost:27018/sales?authSource=admin"

func TestSaveConnectionAsURIString(t *testing.T) {
	handler := newServer(t, "")

	recorder := post(t, handler, "/api/connection",
		`{"name":"Pasted","mode":"uri","uri":"`+pastedURI+`"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("save: %d %s", recorder.Code, recorder.Body)
	}
	var answer struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}

	state := get(t, handler, "/api/state")
	if state.Code != http.StatusOK {
		t.Fatalf("state: %d", state.Code)
	}
	body := state.Body.String()
	if !strings.Contains(body, `"uri_set":true`) {
		t.Errorf("state should say a connection string is saved: %s", body)
	}
	if strings.Contains(body, "testpass") || strings.Contains(body, pastedURI) {
		t.Errorf("the connection string leaked to the browser: %s", body)
	}
}

func TestURIStringIsRequiredAndChecked(t *testing.T) {
	handler := newServer(t, "")

	empty := post(t, handler, "/api/connection", `{"name":"Pasted","mode":"uri"}`)
	if empty.Code != http.StatusBadRequest {
		t.Errorf("an empty connection string should be refused, got %d", empty.Code)
	}

	bad := post(t, handler, "/api/connection", `{"name":"Pasted","mode":"uri","uri":"https://db:27017"}`)
	if bad.Code != http.StatusBadRequest {
		t.Errorf("a non-mongodb string should be refused, got %d", bad.Code)
	}
}

func TestSwitchingToFieldsKeepsTheSavedURI(t *testing.T) {
	handler := newServer(t, "")

	saved := post(t, handler, "/api/connection", `{"name":"Pasted","mode":"uri","uri":"`+pastedURI+`"}`)
	if saved.Code != http.StatusOK {
		t.Fatalf("save: %d %s", saved.Code, saved.Body)
	}
	var answer struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(saved.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}

	// Reusing the id with the other mode cannot replace the URI.
	fields := post(t, handler, "/api/connection",
		`{"id":"`+answer.ID+`","name":"Pasted","mode":"fields","host":"localhost","port":"27018"}`)
	if fields.Code != http.StatusBadRequest {
		t.Fatalf("save over the uri: %d %s", fields.Code, fields.Body)
	}
	if body := get(t, handler, "/api/state").Body.String(); !strings.Contains(body, `"uri_set":true`) {
		t.Errorf("the connection string should still be there: %s", body)
	}

	// Without the id it is a new connection, and the URI stays.
	fields = post(t, handler, "/api/connection",
		`{"name":"Fields","mode":"fields","host":"localhost","port":"27018","database":"sales","username":"testuser","password":"testpass"}`)
	if fields.Code != http.StatusOK {
		t.Fatalf("save the new fields connection: %d %s", fields.Code, fields.Body)
	}
	body := get(t, handler, "/api/state").Body.String()
	if !strings.Contains(body, `"uri_set":true`) {
		t.Errorf("the connection string is gone after adding fields: %s", body)
	}
	if strings.Count(body, `"name":"Pasted"`) != 1 {
		t.Errorf("the saved URI connection disappeared: %s", body)
	}
}
