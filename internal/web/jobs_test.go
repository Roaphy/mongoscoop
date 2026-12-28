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
	"testing"
	"time"
)

func TestJobQueueRunsFIFOAndCapsOneUser(t *testing.T) {
	m := newJobManager()
	lim := jobLimits{maxWorkers: 1, queueLimit: 3, perUser: 1, maxWait: time.Second}

	a, err := m.submit("ana", "run", "one", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	if a.State != jobRunning {
		t.Fatalf("the first job is %s, want running", a.State)
	}
	if _, err2 := m.submit("ana", "run", "two", "Reporting", lim); !errors.Is(err2, errUserBusy) {
		t.Fatalf("a second job by the same account = %v, want errUserBusy", err2)
	}
	b, err := m.submit("bo", "run", "two", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	if b.State != jobQueued {
		t.Fatalf("the second account's job is %s, want queued", b.State)
	}
	c, err := m.submit("cid", "run", "three", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.list("bo", false); len(got) != 1 || got[0].Position != 1 || got[0].State != jobQueued {
		t.Fatalf("bo's queue view = %+v", got)
	}

	m.finish(a, jobDone)
	if err := m.waitForStart(b, time.Second); err != nil {
		t.Fatalf("the queued job did not start: %v", err)
	}
	if b.State != jobRunning {
		t.Fatalf("the next job is %s, want running", b.State)
	}
	if got := m.list("cid", false); len(got) != 1 || got[0].Position != 1 {
		t.Fatalf("cid's queue position = %+v", got)
	}

	m.finish(b, jobDone)
	if err := m.waitForStart(c, time.Second); err != nil {
		t.Fatalf("the last queued job did not start: %v", err)
	}
	m.finish(c, jobDone)
}

func TestQueueFullAndQueueWaitExpires(t *testing.T) {
	m := newJobManager()
	lim := jobLimits{maxWorkers: 1, queueLimit: 1, perUser: 5, maxWait: 30 * time.Millisecond}
	a, err := m.submit("ana", "run", "one", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.submit("ana", "run", "two", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	if _, err2 := m.submit("ana", "run", "three", "Reporting", lim); !errors.Is(err2, errQueueFull) {
		t.Fatalf("a job over the queue limit = %v, want errQueueFull", err2)
	}
	if err2 := m.waitForStart(b, 25*time.Millisecond); !errors.Is(err2, errQueueWait) {
		t.Fatalf("a job that waited too long = %v, want errQueueWait", err2)
	}
	// The queue place is free at once, but the job is not expired until finish
	// records the state with its status and result in one step.
	if b.State != jobQueued || len(m.queue) != 0 {
		t.Fatalf("after the wait expired: state %s, queue %d, want queued and empty", b.State, len(m.queue))
	}
	if _, _, _, finished, _ := m.detail(b.ID, "ana", false); finished {
		t.Fatal("the job was reported finished before its result was saved")
	}
	// finish after an expired wait must not free a worker twice.
	m.finishWithResult(b, jobExpired, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": errQueueWait.Error()})
	if m.running != 1 {
		t.Fatalf("running = %d, want 1", m.running)
	}
	if b.State != jobExpired {
		t.Fatalf("expired job state = %s", b.State)
	}
	view, status, result, finished, err := m.detail(b.ID, "ana", false)
	if err != nil || !finished || view.State != jobExpired || status != http.StatusServiceUnavailable || result == nil {
		t.Fatalf("finished expired job = %q, status %d, result %v, finished %v, err %v", view.State, status, result, finished, err)
	}
	if stats := m.stats(); stats.Expired != 1 {
		t.Fatalf("expired count = %d, want 1", stats.Expired)
	}
	d, err := m.submit("ana", "run", "four", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	m.finish(a, jobDone)
	if err := m.waitForStart(d, time.Second); err != nil {
		t.Fatalf("the job after the expiry did not start: %v", err)
	}
	m.finish(d, jobDone)
}

func TestCancelQueuedAndRunningJobs(t *testing.T) {
	m := newJobManager()
	lim := jobLimits{maxWorkers: 1, queueLimit: 2, perUser: 5, maxWait: time.Second}
	a, err := m.submit("ana", "run", "one", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.setCancel(a, cancel)
	b, err := m.submit("bo", "run", "two", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	if state, _, err := m.cancel(b.ID, "bo", false); err != nil || state != "cancelled" {
		t.Fatalf("cancel queued = %q, %v", state, err)
	}
	if err := m.waitForStart(b, time.Second); !errors.Is(err, errJobCancelled) {
		t.Fatalf("wait after cancel = %v, want errJobCancelled", err)
	}
	m.finish(b, jobCancelled)

	if _, _, err := m.cancel(a.ID, "bo", false); !errors.Is(err, errJobForbidden) {
		t.Fatalf("another user cancelling a job = %v, want errJobForbidden", err)
	}
	if state, _, err := m.cancel(a.ID, "admin", true); err != nil || state != "cancelled" {
		t.Fatalf("admin cancel = %q, %v", state, err)
	}
	if ctx.Err() == nil {
		t.Fatal("cancel did not stop the running context")
	}
	m.finish(a, jobCancelled)
	if state, _, err := m.cancel(a.ID, "ana", false); err != nil || state != "already finished" {
		t.Fatalf("cancel after finish = %q, %v", state, err)
	}
	if _, _, err := m.cancel("missing", "ana", false); !errors.Is(err, errJobNotFound) {
		t.Fatalf("cancel missing = %v, want errJobNotFound", err)
	}
}

func TestWorkerLimitRiseStartsWaitingJobs(t *testing.T) {
	m := newJobManager()
	lim := jobLimits{maxWorkers: 1, queueLimit: 4, perUser: 5, maxWait: time.Second}
	a, err := m.submit("ana", "run", "one", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.submit("bo", "run", "two", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	if b.State != jobQueued {
		t.Fatalf("the second job is %s, want queued", b.State)
	}

	// A new submission raises the limit. The oldest waiting job takes the new
	// slot, and the new job waits behind it.
	lim.maxWorkers = 2
	c, err := m.submit("cid", "run", "three", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.waitForStart(b, time.Second); err != nil {
		t.Fatalf("the waiting job did not start: %v", err)
	}
	if b.State != jobRunning {
		t.Fatalf("the waiting job is %s, want running", b.State)
	}
	if c.State != jobQueued {
		t.Fatalf("the new job is %s, want queued behind it", c.State)
	}

	m.finish(a, jobDone)
	if err := m.waitForStart(c, time.Second); err != nil {
		t.Fatalf("the last job did not start: %v", err)
	}
	if c.State != jobRunning {
		t.Fatalf("the last job is %s, want running", c.State)
	}
	m.finish(b, jobDone)
	m.finish(c, jobDone)
}

func TestCancelQueuedJobFreesUserSlot(t *testing.T) {
	m := newJobManager()
	lim := jobLimits{maxWorkers: 1, queueLimit: 2, perUser: 1, maxWait: time.Second}
	a, err := m.submit("ana", "run", "one", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.submit("bo", "run", "two", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	if _, err2 := m.submit("bo", "run", "three", "Reporting", lim); !errors.Is(err2, errUserBusy) {
		t.Fatalf("a second job by bo = %v, want errUserBusy", err2)
	}
	if state, _, err2 := m.cancel(b.ID, "bo", false); err2 != nil || state != "cancelled" {
		t.Fatalf("cancel queued = %q, %v", state, err2)
	}
	m.finish(b, jobCancelled)

	c, err := m.submit("bo", "run", "four", "Reporting", lim)
	if err != nil {
		t.Fatalf("bo could not submit after cancelling the queued job: %v", err)
	}
	if c.State != jobQueued {
		t.Fatalf("the new job is %s, want queued", c.State)
	}
	m.finish(a, jobDone)
	if err := m.waitForStart(c, time.Second); err != nil {
		t.Fatalf("the new job did not start: %v", err)
	}
	m.finish(c, jobDone)
}

func TestJobListActiveFirstAndQueuedByPosition(t *testing.T) {
	m := newJobManager()
	base := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	tick := 0
	m.now = func() time.Time {
		tick++
		return base.Add(time.Duration(tick) * time.Second)
	}
	lim := jobLimits{maxWorkers: 1, queueLimit: 4, perUser: 5, maxWait: time.Minute}

	oldDone, err := m.submit("ana", "run", "old done", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	m.finish(oldDone, jobDone)
	newDone, err := m.submit("bo", "run", "new done", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	m.finish(newDone, jobDone)

	running, err := m.submit("ana", "run", "running", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	q1, err := m.submit("bo", "run", "q1", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	q2, err := m.submit("cid", "run", "q2", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	q3, err := m.submit("dee", "run", "q3", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}

	got := m.list("admin", true)
	wantLabels := []string{"running", "q1", "q2", "q3", "new done", "old done"}
	if len(got) != len(wantLabels) {
		t.Fatalf("job list = %+v, want %d jobs", got, len(wantLabels))
	}
	for i, label := range wantLabels {
		if got[i].Label != label {
			gotLabels := make([]string, len(got))
			for n, view := range got {
				gotLabels[n] = view.Label
			}
			t.Fatalf("job list order = %v, want %v", gotLabels, wantLabels)
		}
	}
	if running.State != jobRunning {
		t.Fatalf("first job = %q, want running", running.State)
	}
	for i, queued := range []*job{q1, q2, q3} {
		wantPos := i + 1
		if got[1+i].ID != queued.ID || got[1+i].State != jobQueued || got[1+i].Position != wantPos {
			t.Fatalf("queued job %q = %+v, want state queued and position %d", got[1+i].Label, got[1+i], wantPos)
		}
	}
	if own := m.list("bo", false); len(own) != 2 || own[0].Label != "q1" || own[1].Label != "new done" {
		t.Fatalf("bo's job list = %+v, want q1 then new done", own)
	}
}

func TestSetCancelAfterCancelRequest(t *testing.T) {
	m := newJobManager()
	lim := jobLimits{maxWorkers: 1, queueLimit: 1, perUser: 1, maxWait: time.Second}
	a, err := m.submit("ana", "run", "one", "Reporting", lim)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.cancel(a.ID, "ana", false); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.setCancel(a, cancel)
	if ctx.Err() == nil {
		t.Fatal("a cancel that arrived before setCancel was lost")
	}
	m.finish(a, jobCancelled)
}
