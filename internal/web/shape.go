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

package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/connect"
	"github.com/Roaphy/mongoscoop/internal/mongosh"
)

// shapeBody is the Shape card: the data source, the database, the collection
// and how many documents to read.
type shapeBody struct {
	ConnectionID string `json:"connection_id"`
	Database     string `json:"database"`
	Collection   string `json:"collection"`
	Size         int    `json:"size"`
}

// shapeTarget finds the data source the signed-in account may use. It writes
// the answer itself when it cannot.
func (s *Server) shapeTarget(w http.ResponseWriter, r *http.Request, body shapeBody) (config.Connection, string, bool) {
	me := viewerOf(r)
	conn, bin, ok := s.connection(body.ConnectionID)
	if !ok || !canUseConnection(me, conn) {
		writeError(w, http.StatusNotFound, "pick a data source first")
		return config.Connection{}, "", false
	}
	return conn, bin, true
}

// handleShapeBrowse fills the two pickers: the databases of the login, and the
// collections of the database that is chosen.
func (s *Server) handleShapeBrowse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body shapeBody
	if !decodeJSON(w, r, &body) {
		return
	}
	conn, bin, ok := s.shapeTarget(w, r, body)
	if !ok {
		return
	}
	if _, err := conn.URI(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), probeTimeout)
	defer cancel()

	databases, collections, err := func() ([]string, []string, error) {
		uri, release, err := connect.MongoURI(ctx, conn, bin)
		if err != nil {
			return nil, nil, err
		}
		defer release()
		return mongosh.Runner{Bin: bin}.Names(ctx, uri, body.Database)
	}()
	if err != nil {
		writeJSON(w, http.StatusOK, problemPayload(err.Error()))
		return
	}
	if databases == nil {
		databases = []string{}
	}
	if collections == nil {
		collections = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"databases":   databases,
		"collections": collections,
	})
}

// handleShape reads a definition of one collection from a sample of it. It
// only reads: the script it runs has no write in it.
func (s *Server) handleShape(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body shapeBody
	if !decodeJSON(w, r, &body) {
		return
	}
	conn, bin, ok := s.shapeTarget(w, r, body)
	if !ok {
		return
	}
	database := strings.TrimSpace(body.Database)
	if database == "" {
		database = conn.DatabaseName()
	}
	if _, err := conn.URI(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	me := viewerOf(r)
	lim := s.jobLimits()
	label := "Shape " + database + "." + strings.TrimSpace(body.Collection)
	jb, err := s.jobs.submit(me.Username, "shape", label, conn.Name, lim)
	if err != nil {
		writeQueueError(w, err, lim)
		return
	}
	finalState := jobFailed
	defer func() { s.jobs.finish(jb, finalState) }()
	if err2 := s.jobs.waitForStart(jb, lim.maxWait); err2 != nil {
		if errors.Is(err2, errQueueWait) {
			finalState = jobExpired
			writeQueueError(w, err2, lim)
			return
		}
		finalState = jobCancelled
		payload := problemPayload(errJobCancelled.Error())
		payload["cancelled"] = true
		writeJSON(w, http.StatusOK, payload)
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), probeTimeout)
	defer cancel()
	s.jobs.setCancel(jb, cancel)

	shape, err := func() (*mongosh.Shape, error) {
		uri, release, connErr := connect.MongoURI(ctx, conn, bin)
		if connErr != nil {
			return nil, connErr
		}
		defer release()
		return mongosh.Runner{Bin: bin}.Shape(ctx, uri, database, body.Collection, body.Size)
	}()
	if err != nil {
		cancelled := errors.Is(err, mongosh.ErrCancelled)
		if cancelled {
			finalState = jobCancelled
		}
		payload := problemPayload(err.Error())
		if cancelled {
			payload["cancelled"] = true
		}
		writeJSON(w, http.StatusOK, payload)
		return
	}
	finalState = jobDone
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "shape": shape})
}
