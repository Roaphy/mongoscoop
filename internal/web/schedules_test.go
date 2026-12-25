package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestScheduleCreateListAndCancel(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)

	when := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	rec := boss.post(t, "/api/schedule", `{"connection_id":"`+id+`","code":"// FAKE_ROWS","label":"nightly","format":"xlsx","run_at":"`+when+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("schedule: %d %s", rec.Code, rec.Body)
	}
	var created struct {
		OK       bool `json:"ok"`
		Schedule struct {
			ID    string `json:"id"`
			Label string `json:"label"`
			RunAt string `json:"run_at"`
		} `json:"schedule"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("schedule answer: %v: %s", err, rec.Body)
	}
	if !created.OK || created.Schedule.ID == "" || created.Schedule.Label != "nightly" || created.Schedule.RunAt == "" {
		t.Fatalf("schedule answer = %s", rec.Body)
	}

	list := boss.get(t, "/api/schedules").Body.String()
	if !strings.Contains(list, `"label":"nightly"`) || !strings.Contains(list, created.Schedule.ID) {
		t.Errorf("schedule list = %s", list)
	}
	state := boss.get(t, "/api/state").Body.String()
	if !strings.Contains(state, `"schedules":[`) || !strings.Contains(state, `"label":"nightly"`) {
		t.Errorf("state lacks the schedule: %s", state)
	}

	// A time in the past is refused.
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	if rec := boss.post(t, "/api/schedule", `{"connection_id":"`+id+`","code":"// FAKE_ROWS","run_at":"`+past+`"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("a past schedule was accepted: %d %s", rec.Code, rec.Body)
	}
	if rec := boss.post(t, "/api/schedule", `{"connection_id":"`+id+`","code":"","run_at":"`+when+`"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("an empty scheduled script was accepted: %d %s", rec.Code, rec.Body)
	}

	if rec := boss.post(t, "/api/schedule/cancel", `{"id":"`+created.Schedule.ID+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("cancel schedule: %d %s", rec.Code, rec.Body)
	}
	if list := boss.get(t, "/api/schedules").Body.String(); strings.Contains(list, created.Schedule.ID) {
		t.Errorf("the cancelled schedule is still listed: %s", list)
	}
	if audit := boss.get(t, "/api/audit").Body.String(); !strings.Contains(audit, "run scheduled") || !strings.Contains(audit, "run schedule cancelled") {
		t.Errorf("audit lacks the schedule entries: %s", audit)
	}
	_ = server
}

// Only administrators may create or cancel schedules.
func TestStandardUserCannotCreateOrCancelSchedule(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	sara := savedUser(t, handler, "sara", "sales")

	when := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if rec := sara.post(t, "/api/schedule", `{"connection_id":"`+id+`","code":"// FAKE_ROWS","run_at":"`+when+`"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("a standard user creating a schedule: %d %s", rec.Code, rec.Body)
	}

	rec := boss.post(t, "/api/schedule", `{"connection_id":"`+id+`","code":"// FAKE_ROWS","label":"nightly","run_at":"`+when+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("administrator schedule: %d %s", rec.Code, rec.Body)
	}
	var created struct {
		Schedule struct {
			ID string `json:"id"`
		} `json:"schedule"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if rec := sara.post(t, "/api/schedule/cancel", `{"id":"`+created.Schedule.ID+`"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("a standard user cancelling a schedule: %d %s", rec.Code, rec.Body)
	}
	if list := boss.get(t, "/api/schedules").Body.String(); !strings.Contains(list, created.Schedule.ID) {
		t.Errorf("the administrator's schedule disappeared: %s", list)
	}
}

// A due schedule enters the same job queue and saves the run in History.
func TestDueScheduleRunsAndLandsInHistory(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	conn, _, ok := server.connection(id)
	if !ok {
		t.Fatal("the saved connection is missing")
	}
	rec := scheduleRecord{
		ID: "sched-due", Owner: "admin", Label: "scheduled run",
		ConnectionID: id, ConnectionName: conn.Name,
		Code: "// FAKE_ROWS", Format: "xlsx",
		RunAt: time.Now().Add(-time.Minute), CreatedAt: time.Now(),
	}
	if err := server.schedules.add(rec); err != nil {
		t.Fatal(err)
	}

	server.runDueSchedules()

	deadline := time.Now().Add(5 * time.Second)
	var runs []runRecord
	for time.Now().Before(deadline) {
		var err error
		runs, err = server.runs.list()
		if err == nil && len(runs) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(runs) != 1 {
		t.Fatalf("the scheduled run left %d history records, want 1", len(runs))
	}
	run := runs[0]
	if run.Owner != "admin" || run.Label != "scheduled run" || run.Rows == 0 {
		t.Fatalf("scheduled run record = %+v", run)
	}
	if due := server.schedules.due(time.Now()); len(due) != 0 {
		t.Errorf("the finished schedule is still stored: %+v", due)
	}
	file := boss.get(t, "/api/runs/"+run.ID+"/csv")
	if file.Code != http.StatusOK {
		t.Fatalf("run download: %d %s", file.Code, file.Body)
	}

	jobs := boss.get(t, "/api/jobs").Body.String()
	for _, want := range []string{`"done":1`, `"total_submitted":1`, `"max_workers"`, `"queue_limit"`} {
		if !strings.Contains(jobs, want) {
			t.Errorf("jobs answer lacks %s: %s", want, jobs)
		}
	}
}

// Recurring schedules keep the local clock time across DST and clamp the
// monthly day to the last day of a shorter month.
func TestNextScheduledOccurrences(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 3, 7, 9, 30, 0, 0, loc).UTC()
	daily := scheduleRecord{Repeat: repeatDaily, Timezone: "America/New_York", RunAt: start}
	if got, want := nextScheduledTime(daily, start.Add(time.Minute)), time.Date(2026, 3, 8, 9, 30, 0, 0, loc); !got.Equal(want) {
		t.Errorf("daily next = %v, want %v", got.In(loc), want)
	}
	hourly := scheduleRecord{Repeat: repeatHourly, Timezone: "America/New_York", RunAt: start}
	if got, want := nextScheduledTime(hourly, start.Add(time.Minute)), start.Add(time.Hour); !got.Equal(want) {
		t.Errorf("hourly next = %v, want %v", got, want)
	}
	weekly := scheduleRecord{Repeat: repeatWeekly, Timezone: "America/New_York", RunAt: start}
	if got, want := nextScheduledTime(weekly, start.Add(time.Minute)), time.Date(2026, 3, 14, 9, 30, 0, 0, loc); !got.Equal(want) {
		t.Errorf("weekly next = %v, want %v", got.In(loc), want)
	}
	monthly := scheduleRecord{
		Repeat: repeatMonthly, Timezone: "America/New_York", DayOfMonth: 31,
		RunAt: time.Date(2026, 1, 31, 9, 30, 0, 0, loc).UTC(),
	}
	feb := nextScheduledTime(monthly, monthly.RunAt.Add(time.Minute))
	if want := time.Date(2026, 2, 28, 9, 30, 0, 0, loc); !feb.Equal(want) {
		t.Errorf("February monthly next = %v, want %v", feb.In(loc), want)
	}
	monthly.RunAt = feb
	mar := nextScheduledTime(monthly, feb.Add(time.Minute))
	if want := time.Date(2026, 3, 31, 9, 30, 0, 0, loc); !mar.Equal(want) {
		t.Errorf("March monthly next = %v, want %v", mar.In(loc), want)
	}
}

// The schedule API accepts repeat choices and rejects unknown repeat or zone.
func TestScheduleRepeatValidation(t *testing.T) {
	_, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	when := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	rec := boss.post(t, "/api/schedule", `{"connection_id":"`+id+`","code":"// FAKE_ROWS","label":"daily","format":"csv","run_at":"`+when+`","repeat":"daily","timezone":"Europe/Berlin"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("recurring schedule: %d %s", rec.Code, rec.Body)
	}
	var created struct {
		Schedule struct {
			Repeat   string `json:"repeat"`
			Timezone string `json:"timezone"`
		} `json:"schedule"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Schedule.Repeat != "daily" || created.Schedule.Timezone != "Europe/Berlin" {
		t.Errorf("recurring schedule answer = %s", rec.Body)
	}
	for _, body := range []string{
		`{"connection_id":"` + id + `","code":"// FAKE_ROWS","run_at":"` + when + `","repeat":"yearly"}`,
		`{"connection_id":"` + id + `","code":"// FAKE_ROWS","run_at":"` + when + `","repeat":"daily","timezone":"Not/AZone"}`,
	} {
		if rec := boss.post(t, "/api/schedule", body); rec.Code != http.StatusBadRequest {
			t.Errorf("bad repeat or timezone was accepted: %d %s", rec.Code, rec.Body)
		}
	}
}

// A repeating schedule keeps its next run after it starts a job.
func TestRecurringScheduleAdvancesAfterRun(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	conn, _, ok := server.connection(id)
	if !ok {
		t.Fatal("the saved connection is missing")
	}
	due := time.Now().Add(-time.Minute).UTC()
	rec := scheduleRecord{
		ID: "sched-repeat", Owner: "admin", Label: "daily run",
		ConnectionID: id, ConnectionName: conn.Name,
		Code: "// FAKE_ROWS", Format: "xlsx",
		Repeat: repeatDaily, Timezone: "UTC", DayOfMonth: due.Day(),
		RunAt: due, CreatedAt: time.Now().UTC(),
	}
	if err := server.schedules.add(rec); err != nil {
		t.Fatal(err)
	}
	server.runDueSchedules()

	deadline := time.Now().Add(5 * time.Second)
	var runs []runRecord
	for time.Now().Before(deadline) {
		var err error
		runs, err = server.runs.list()
		if err == nil && len(runs) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(runs) != 1 {
		t.Fatalf("the repeating schedule left %d history records, want 1", len(runs))
	}
	if due := server.schedules.due(time.Now()); len(due) != 0 {
		t.Errorf("the repeating schedule is still due: %+v", due)
	}
	list := boss.get(t, "/api/schedules").Body.String()
	if !strings.Contains(list, "sched-repeat") || !strings.Contains(list, `"repeat":"daily"`) {
		t.Errorf("the repeating schedule is gone after its run: %s", list)
	}
}

// A repeating schedule skips one occurrence while the owner is busy, audits
// skipped_overlap, and keeps its next run.
func TestRecurringScheduleSkipsOverlap(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	conn, _, _ := server.connection(id)
	server.cfg.MaxWorkers = 1
	server.cfg.MaxPerUser = 1

	jobID := startAsyncRun(t, boss, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"live","async":true}`)
	waitJobDetail(t, boss, jobID, func(d jobDetailAnswer) bool { return d.Job.State == jobRunning })

	due := time.Now().Add(-time.Minute).UTC()
	rec := scheduleRecord{
		ID: "sched-overlap", Owner: "admin", Label: "repeat busy",
		ConnectionID: id, ConnectionName: conn.Name,
		Code: "// FAKE_ROWS", Format: "csv",
		Repeat: repeatDaily, Timezone: "UTC", DayOfMonth: due.Day(),
		RunAt: due, CreatedAt: time.Now().UTC(),
	}
	if err := server.schedules.add(rec); err != nil {
		t.Fatal(err)
	}
	server.runDueSchedules()
	if dueList := server.schedules.due(time.Now()); len(dueList) != 0 {
		t.Fatalf("the skipped occurrence stayed due: %+v", dueList)
	}
	list := boss.get(t, "/api/schedules").Body.String()
	if !strings.Contains(list, "sched-overlap") || !strings.Contains(list, `"repeat":"daily"`) {
		t.Errorf("the repeating schedule disappeared: %s", list)
	}
	audit := boss.get(t, "/api/audit").Body.String()
	if !strings.Contains(audit, "skipped_overlap") {
		t.Errorf("audit lacks skipped_overlap: %s", audit)
	}
	if runs, _ := server.runs.list(); len(runs) != 0 {
		t.Fatalf("the overlapping occurrence ran anyway: %+v", runs)
	}
	cancelJob(t, boss, jobID)
	waitJobDetail(t, boss, jobID, func(d jobDetailAnswer) bool { return d.Finished })
}

// While the owner already has a live job, a due schedule stays stored and runs
// on a later tick after the live job ends.
func TestDueScheduleWaitsWhileOwnerBusy(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	conn, _, _ := server.connection(id)
	server.cfg.MaxWorkers = 1
	server.cfg.MaxPerUser = 1

	jobID := startAsyncRun(t, boss, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"live","async":true}`)
	waitJobDetail(t, boss, jobID, func(d jobDetailAnswer) bool { return d.Job.State == jobRunning })

	rec := scheduleRecord{
		ID: "sched-busy", Owner: "admin", Label: "later",
		ConnectionID: id, ConnectionName: conn.Name,
		Code: "// FAKE_ROWS", Format: "csv",
		RunAt: time.Now().Add(-time.Minute), CreatedAt: time.Now(),
	}
	if err := server.schedules.add(rec); err != nil {
		t.Fatal(err)
	}
	server.runDueSchedules()
	if due := server.schedules.due(time.Now()); len(due) != 1 {
		t.Fatalf("a due schedule was dropped while the owner was busy: %+v", due)
	}
	if runs, _ := server.runs.list(); len(runs) != 0 {
		t.Fatalf("a busy owner ran a scheduled job: %+v", runs)
	}

	cancelJob(t, boss, jobID)
	waitJobDetail(t, boss, jobID, func(d jobDetailAnswer) bool { return d.Finished })
	server.runDueSchedules()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if runs, _ := server.runs.list(); len(runs) == 1 {
			if due := server.schedules.due(time.Now()); len(due) == 0 {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	runs, _ := server.runs.list()
	t.Fatalf("the schedule after the busy job: runs=%+v due=%+v", runs, server.schedules.due(time.Now()))
}
