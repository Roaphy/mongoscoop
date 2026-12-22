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
	"unicode/utf8"

	"github.com/Roaphy/mongoscoop/internal/mongosh"
)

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
	return map[string]any{
		"id":         rec.ID,
		"owner":      rec.Owner,
		"label":      rec.Label,
		"connection": rec.ConnectionName,
		"format":     rec.Format,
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
		RunAt:          runAt.UTC(),
		CreatedAt:      now.UTC(),
	}
	if err := s.schedules.add(rec); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the scheduled run: "+err.Error())
		return
	}
	s.audit.add(auditEntry{
		At: time.Now(), Username: me.Username, Action: "run scheduled",
		Detail: "run \"" + label + "\" on " + conn.Name + " at " + rec.RunAt.Format(time.RFC3339),
	})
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
	s.audit.add(auditEntry{
		At: time.Now(), Username: me.Username, Action: "run schedule cancelled",
		Detail: "run \"" + rec.Label + "\" on " + rec.ConnectionName + " by " + rec.Owner,
	})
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
	user, ok := s.findUser(rec.Owner)
	if !ok || user.Disabled {
		s.audit.add(auditEntry{
			At: time.Now(), Username: rec.Owner, Action: "scheduled run skipped",
			Detail: "run \"" + rec.Label + "\": the account is missing or not active",
		})
		_, _ = s.schedules.remove(rec.ID)
		return true
	}
	me := viewer{Username: user.Username, Role: user.Role, Groups: user.Groups, CreatedAt: user.CreatedAt}
	conn, bin, ok := s.connection(rec.ConnectionID)
	if !ok || !canUseConnection(me, conn) {
		s.audit.add(auditEntry{
			At: time.Now(), Username: rec.Owner, Action: "scheduled run skipped",
			Detail: "run \"" + rec.Label + "\": the data source is missing or not allowed",
		})
		_, _ = s.schedules.remove(rec.ID)
		return true
	}
	uri, err := conn.URI()
	if err != nil {
		s.audit.add(auditEntry{
			At: time.Now(), Username: rec.Owner, Action: "scheduled run skipped",
			Detail: "run \"" + rec.Label + "\": " + err.Error(),
		})
		_, _ = s.schedules.remove(rec.ID)
		return true
	}
	lim := s.jobLimits()
	jb, err := s.jobs.submit(me.Username, "run", rec.Label, conn.Name, lim)
	if err != nil {
		if errors.Is(err, errUserBusy) || errors.Is(err, errQueueFull) {
			return false
		}
		return false
	}
	// If the schedule was cancelled while this tick was queuing it, stop the
	// job again so a cancel is never lost. No executeRun is running for this
	// job yet, so finish it here to free the worker slot.
	if removed, err := s.schedules.remove(rec.ID); err != nil || !removed {
		_, _, _ = s.jobs.cancel(jb.ID, me.Username, true)
		s.jobs.finish(jb, jobCancelled)
		return true
	}
	p := runParams{
		me: me, conn: conn, bin: bin, uri: uri,
		code: rec.Code, label: rec.Label,
		csvFile:    strings.EqualFold(rec.Format, "csv"),
		textOption: mongosh.TextHeader,
		lim:        lim,
	}
	go s.executeRun(jb, p)
	s.audit.add(auditEntry{
		At: time.Now(), Username: me.Username, Action: "scheduled run started",
		Detail: "run \"" + rec.Label + "\" on " + conn.Name,
	})
	return true
}
