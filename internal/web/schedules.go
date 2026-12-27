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
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"github.com/Roaphy/mongoscoop/internal/mongosh"
)

const (
	repeatOnce    = "once"
	repeatHourly  = "hourly"
	repeatDaily   = "daily"
	repeatWeekly  = "weekly"
	repeatMonthly = "monthly"
)

// normalizeRepeat turns empty input into a one-time run. It returns "" when
// the value is not a repeat choice the server knows.
func normalizeRepeat(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", repeatOnce:
		return repeatOnce
	case repeatHourly, repeatDaily, repeatWeekly, repeatMonthly:
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return ""
	}
}

func scheduleLocation(timezone string) *time.Location {
	timezone = strings.TrimSpace(timezone)
	if timezone == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// nextOccurrence returns the next run time after one occurrence. It keeps the
// local clock time in the schedule's time zone across daylight saving changes.
// A one-time schedule has no next occurrence and returns the zero time.
func nextOccurrence(rec scheduleRecord, after time.Time) time.Time {
	repeat := normalizeRepeat(rec.Repeat)
	if repeat == "" || repeat == repeatOnce {
		return time.Time{}
	}
	loc := scheduleLocation(rec.Timezone)
	local := after.In(loc)
	switch repeat {
	case repeatHourly:
		return after.UTC().Add(time.Hour)
	case repeatDaily:
		return local.AddDate(0, 0, 1).UTC()
	case repeatWeekly:
		return local.AddDate(0, 0, 7).UTC()
	case repeatMonthly:
		day := rec.DayOfMonth
		if day <= 0 {
			day = local.Day()
		}
		first := time.Date(local.Year(), local.Month()+1, 1, local.Hour(), local.Minute(), local.Second(), local.Nanosecond(), loc)
		last := time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, loc).Day()
		if day > last {
			day = last
		}
		return time.Date(first.Year(), first.Month(), day, local.Hour(), local.Minute(), local.Second(), local.Nanosecond(), loc).UTC()
	}
	return time.Time{}
}

// nextScheduledTime returns the first occurrence after now. Missed occurrences
// while the service was down are skipped instead of run in a burst.
func nextScheduledTime(rec scheduleRecord, now time.Time) time.Time {
	repeat := normalizeRepeat(rec.Repeat)
	if repeat == "" || repeat == repeatOnce {
		return time.Time{}
	}
	if repeat == repeatHourly {
		next := rec.RunAt.UTC().Add(time.Hour)
		if !next.After(now) {
			steps := now.Sub(next)/time.Hour + 1
			next = next.Add(steps * time.Hour)
		}
		return next
	}
	next := nextOccurrence(rec, rec.RunAt)
	for guard := 0; guard < 100000 && !next.IsZero() && !next.After(now); guard++ {
		next = nextOccurrence(rec, next)
	}
	if !next.IsZero() && !next.After(now) {
		next = nextOccurrence(rec, now)
	}
	return next
}

// scheduleRecord is one run that waits for its time. It holds the script, the
// owner and the data source, so the server can put it in the same job queue as
// a manual run when the time comes.
type scheduleRecord struct {
	ID             string    `json:"id"`
	Owner          string    `json:"owner"`
	Label          string    `json:"label"`
	ConnectionID   string    `json:"connection_id"`
	ConnectionName string    `json:"connection_name"`
	Code           string    `json:"code"`
	Format         string    `json:"format"`
	Repeat         string    `json:"repeat,omitempty"`
	Timezone       string    `json:"timezone,omitempty"`
	DayOfMonth     int       `json:"day_of_month,omitempty"`
	RunAt          time.Time `json:"run_at"`
	CreatedAt      time.Time `json:"created_at"`
}

// scheduleStore keeps the scheduled runs in one JSON file beside the config.
type scheduleStore struct {
	path string
	mu   sync.Mutex
}

func newScheduleStore(dir string) *scheduleStore {
	return &scheduleStore{path: filepath.Join(dir, "schedules.json")}
}

func (ss *scheduleStore) load() ([]scheduleRecord, error) {
	data, err := os.ReadFile(ss.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []scheduleRecord{}, nil
		}
		return nil, err
	}
	var list []scheduleRecord
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	if list == nil {
		list = []scheduleRecord{}
	}
	return list, nil
}

func (ss *scheduleStore) save(list []scheduleRecord) error {
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(ss.path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(ss.path, append(data, '\n'), 0o600)
}

func (ss *scheduleStore) listFor(me viewer) []scheduleRecord {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	list, err := ss.load()
	if err != nil {
		return []scheduleRecord{}
	}
	out := make([]scheduleRecord, 0, len(list))
	for _, rec := range list {
		if me.isAdmin() || strings.EqualFold(rec.Owner, me.Username) {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RunAt.Equal(out[j].RunAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].RunAt.Before(out[j].RunAt)
	})
	return out
}

func (ss *scheduleStore) countOwner(owner string) int {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	list, err := ss.load()
	if err != nil {
		return 0
	}
	count := 0
	for _, rec := range list {
		if strings.EqualFold(rec.Owner, owner) {
			count++
		}
	}
	return count
}

func (ss *scheduleStore) add(rec scheduleRecord) error {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	list, err := ss.load()
	if err != nil {
		return err
	}
	list = append(list, rec)
	return ss.save(list)
}

// advance moves a repeating schedule to its next run. It reports false when
// the schedule was cancelled or is gone.
func (ss *scheduleStore) advance(id string, next time.Time) (bool, error) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	list, err := ss.load()
	if err != nil {
		return false, err
	}
	found := false
	for i := range list {
		if list[i].ID == id {
			list[i].RunAt = next.UTC()
			found = true
			break
		}
	}
	if !found {
		return false, nil
	}
	return true, ss.save(list)
}

// remove drops one schedule by id and reports whether it was there.
func (ss *scheduleStore) remove(id string) (bool, error) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	list, err := ss.load()
	if err != nil {
		return false, err
	}
	kept := make([]scheduleRecord, 0, len(list))
	removed := false
	for _, rec := range list {
		if rec.ID == id {
			removed = true
			continue
		}
		kept = append(kept, rec)
	}
	if !removed {
		return false, nil
	}
	return true, ss.save(kept)
}

func (ss *scheduleStore) removeFor(id, requester string, admin bool) (scheduleRecord, bool, error) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	list, err := ss.load()
	if err != nil {
		return scheduleRecord{}, false, err
	}
	var found scheduleRecord
	kept := make([]scheduleRecord, 0, len(list))
	ok := false
	for _, rec := range list {
		if rec.ID == id && (admin || strings.EqualFold(rec.Owner, requester)) {
			found = rec
			ok = true
			continue
		}
		kept = append(kept, rec)
	}
	if !ok {
		return scheduleRecord{}, false, nil
	}
	return found, true, ss.save(kept)
}

// due lists the schedules whose time has come, oldest first.
func (ss *scheduleStore) due(now time.Time) []scheduleRecord {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	list, err := ss.load()
	if err != nil {
		return nil
	}
	var out []scheduleRecord
	for _, rec := range list {
		if !rec.RunAt.After(now) {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RunAt.Before(out[j].RunAt) })
	return out
}

func scheduleView(rec scheduleRecord) map[string]any {
	repeat := normalizeRepeat(rec.Repeat)
	if repeat == "" {
		repeat = repeatOnce
	}
	timezone := strings.TrimSpace(rec.Timezone)
	if timezone == "" {
		timezone = "UTC"
	}
	return map[string]any{
		"id":         rec.ID,
		"owner":      rec.Owner,
		"label":      rec.Label,
		"connection": rec.ConnectionName,
		"format":     rec.Format,
		"repeat":     repeat,
		"timezone":   timezone,
		"run_at":     rec.RunAt.UTC().Format(time.RFC3339),
		"created_at": rec.CreatedAt.UTC().Format(time.RFC3339),
	}
}

// handleSchedules lists the scheduled runs the viewer may see.
func (s *Server) handleSchedules(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		getOnly(w)
		return
	}
	me := viewerOf(r)
	views := []map[string]any{}
	for _, rec := range s.schedules.listFor(me) {
		views = append(views, scheduleView(rec))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "schedules": views})
}

// handleScheduleSave adds a run that starts by itself at the chosen time and
// then follows the same job queue and history as a manual run.
func (s *Server) handleScheduleSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body struct {
		ConnectionID string `json:"connection_id"`
		Code         string `json:"code"`
		Label        string `json:"label"`
		Format       string `json:"format"`
		RunAt        string `json:"run_at"`
		Repeat       string `json:"repeat"`
		Timezone     string `json:"timezone"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	code := strings.TrimSpace(body.Code)
	if code == "" {
		writeError(w, http.StatusBadRequest, "write or pick a script first")
		return
	}
	label := strings.TrimSpace(body.Label)
	if utf8.RuneCountInString(label) > 120 {
		writeError(w, http.StatusBadRequest, "the run label is at most 120 characters")
		return
	}
	me := viewerOf(r)
	conn, _, ok := s.connection(body.ConnectionID)
	if !ok || !canUseConnection(me, conn) {
		writeError(w, http.StatusNotFound, "pick a connection first")
		return
	}
	if _, err := conn.URI(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	runAt, err := time.Parse(time.RFC3339, strings.TrimSpace(body.RunAt))
	if err != nil {
		writeError(w, http.StatusBadRequest, "give the run time as a date and time, for example 2026-12-23T09:30:00Z")
		return
	}
	now := time.Now()
	if !runAt.After(now) {
		writeError(w, http.StatusBadRequest, "pick a time in the future")
		return
	}
	if runAt.After(now.AddDate(1, 0, 0)) {
		writeError(w, http.StatusBadRequest, "schedule a run at most one year ahead")
		return
	}
	repeat := normalizeRepeat(body.Repeat)
	if repeat == "" {
		writeError(w, http.StatusBadRequest, "pick Once, Hourly, Daily, Weekly or Monthly for the repeat")
		return
	}
	timezone := strings.TrimSpace(body.Timezone)
	if timezone == "" {
		timezone = "UTC"
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		writeError(w, http.StatusBadRequest, "pick a valid time zone, for example UTC or Europe/Berlin")
		return
	}
	dayOfMonth := 0
	if repeat == repeatMonthly {
		dayOfMonth = runAt.In(loc).Day()
	}
	if s.schedules.countOwner(me.Username) >= 50 {
		writeError(w, http.StatusBadRequest, "each account may schedule up to 50 runs. Cancel one first.")
		return
	}
	format := "xlsx"
	if strings.EqualFold(strings.TrimSpace(body.Format), "csv") {
		format = "csv"
	}
	if label == "" {
		label = conn.Name
	}
	rec := scheduleRecord{
		ID:             "sched-" + newJobID(),
		Owner:          me.Username,
		Label:          label,
		ConnectionID:   conn.ID,
		ConnectionName: conn.Name,
		Code:           code,
		Format:         format,
		Repeat:         repeat,
		Timezone:       timezone,
		DayOfMonth:     dayOfMonth,
		RunAt:          runAt.UTC(),
		CreatedAt:      now.UTC(),
	}
	if err := s.schedules.add(rec); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the scheduled run: "+err.Error())
		return
	}
	detail := "run \"" + label + "\" on " + conn.Name + " at " + rec.RunAt.Format(time.RFC3339)
	if repeat != repeatOnce {
		detail += " (" + repeat + ", " + timezone + ")"
	}
	logAuditFailure(s.audit.add(auditEntry{
		At: time.Now(), Username: me.Username, Action: "run scheduled",
		Detail: detail,
	}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "schedule": scheduleView(rec)})
}

// handleScheduleCancel removes a scheduled run that has not started yet.
func (s *Server) handleScheduleCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeError(w, http.StatusBadRequest, `say which scheduled run to cancel: {"id":"..."}`)
		return
	}
	me := viewerOf(r)
	rec, ok, err := s.schedules.removeFor(id, me.Username, me.isAdmin())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot cancel the scheduled run: "+err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "no such scheduled run; it may have started or been cancelled")
		return
	}
	logAuditFailure(s.audit.add(auditEntry{
		At: time.Now(), Username: me.Username, Action: "run schedule cancelled",
		Detail: "run \"" + rec.Label + "\" on " + rec.ConnectionName + " by " + rec.Owner,
	}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// RunScheduler starts due schedules on their time and returns when ctx ends.
func (s *Server) RunScheduler(ctx context.Context) {
	// Try once at start so a schedule that came due while the service was down
	// is picked up at once.
	s.runDueSchedules()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runDueSchedules()
		}
	}
}

// runDueSchedules puts each due schedule into the same job queue as a manual
// run. A schedule that cannot enter yet (the owner is busy or the queue is
// full) stays for the next try.
func (s *Server) runDueSchedules() {
	for _, rec := range s.schedules.due(time.Now()) {
		s.startScheduled(rec)
	}
}

// startScheduled queues one due schedule. It returns true when the schedule was
// handled (started or dropped), and false when it has to stay for a later try.
func (s *Server) startScheduled(rec scheduleRecord) bool {
	repeat := normalizeRepeat(rec.Repeat)
	if repeat == "" {
		repeat = repeatOnce
	}
	user, ok := s.findUser(rec.Owner)
	if !ok || user.Disabled {
		logAuditFailure(s.audit.add(auditEntry{
			At: time.Now(), Username: rec.Owner, Action: "scheduled run skipped",
			Detail: "run \"" + rec.Label + "\": the account is missing or not active",
		}))
		_, _ = s.schedules.remove(rec.ID)
		return true
	}
	me := viewer{Username: user.Username, Role: user.Role, Groups: user.Groups, CreatedAt: user.CreatedAt}
	conn, bin, ok := s.connection(rec.ConnectionID)
	if !ok || !canUseConnection(me, conn) {
		logAuditFailure(s.audit.add(auditEntry{
			At: time.Now(), Username: rec.Owner, Action: "scheduled run skipped",
			Detail: "run \"" + rec.Label + "\": the data source is missing or not allowed",
		}))
		_, _ = s.schedules.remove(rec.ID)
		return true
	}
	if _, err := conn.URI(); err != nil {
		logAuditFailure(s.audit.add(auditEntry{
			At: time.Now(), Username: rec.Owner, Action: "scheduled run skipped",
			Detail: "run \"" + rec.Label + "\": " + err.Error(),
		}))
		_, _ = s.schedules.remove(rec.ID)
		return true
	}
	lim := s.jobLimits()
	jb, submitErr := s.jobs.submit(me.Username, "run", rec.Label, conn.Name, lim)
	if submitErr != nil {
		if errors.Is(submitErr, errUserBusy) && repeat != repeatOnce {
			// A repeating schedule skips the occurrence when the previous run
			// is still active, and moves on to its next time.
			next := nextScheduledTime(rec, time.Now())
			if next.IsZero() {
				_, _ = s.schedules.remove(rec.ID)
				return true
			}
			if advanced, err := s.schedules.advance(rec.ID, next); err == nil && advanced {
				logAuditFailure(s.audit.add(auditEntry{
					At: time.Now(), Username: rec.Owner, Action: "skipped_overlap",
					Detail: "run \"" + rec.Label + "\" skipped because the previous run is still queued or running",
				}))
			}
			return true
		}
		if errors.Is(submitErr, errUserBusy) || errors.Is(submitErr, errQueueFull) {
			return false
		}
		return false
	}
	// If the schedule was cancelled while this tick was queuing it, stop the
	// job again so a cancel is never lost. No executeRun is running for this
	// job yet, so finish it here to free the worker slot.
	if repeat == repeatOnce {
		if removed, err := s.schedules.remove(rec.ID); err != nil || !removed {
			_, _, _ = s.jobs.cancel(jb.ID, me.Username, true)
			s.jobs.finish(jb, jobCancelled)
			return true
		}
	} else {
		next := nextScheduledTime(rec, time.Now())
		if next.IsZero() {
			if removed, err := s.schedules.remove(rec.ID); err != nil || !removed {
				_, _, _ = s.jobs.cancel(jb.ID, me.Username, true)
				s.jobs.finish(jb, jobCancelled)
			}
			return true
		}
		if advanced, err := s.schedules.advance(rec.ID, next); err != nil || !advanced {
			_, _, _ = s.jobs.cancel(jb.ID, me.Username, true)
			s.jobs.finish(jb, jobCancelled)
			return true
		}
	}
	p := runParams{
		me: me, conn: conn, bin: bin,
		code: rec.Code, label: rec.Label,
		csvFile:    strings.EqualFold(rec.Format, "csv"),
		textOption: mongosh.TextHeader,
		lim:        lim,
		retry:      !conn.RetryDisabled && !s.retriesDisabled(),
	}
	go s.executeRun(jb, p)
	logAuditFailure(s.audit.add(auditEntry{
		At: time.Now(), Username: me.Username, Action: "scheduled run started",
		Detail: "run \"" + rec.Label + "\" on " + conn.Name,
	}))
	return true
}
