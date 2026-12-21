package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Job states. A job is active while it is queued, running or cancelling; the
// finished states stay in memory for a short time so a cancel call can tell
// "already finished" from "no such job".
const (
	jobQueued     = "queued"
	jobRunning    = "running"
	jobCancelling = "cancelling"
	jobDone       = "done"
	jobFailed     = "failed"
	jobCancelled  = "cancelled"
	jobExpired    = "expired"
)

var (
	errQueueFull    = errors.New("the job queue is full")
	errUserBusy     = errors.New("you already have a job queued or running")
	errQueueWait    = errors.New("the job waited too long in the queue")
	errJobCancelled = errors.New("the run was cancelled")
	errJobNotFound  = errors.New("no such job")
	errJobForbidden = errors.New("you cannot cancel this job")
)

// jobLimits are the queue rules read from the settings for one submission.
type jobLimits struct {
	maxWorkers int
	queueLimit int
	maxWait    time.Duration
	perUser    int
}

// job is one queued or running run or Shape read. It holds no row data and no
// credentials: only what the page and the activity log show.
type job struct {
	ID         string
	Owner      string
	Kind       string
	Label      string
	Connection string
	State      string
	Phase      string
	Rows       int
	QueuedAt   time.Time
	StartedAt  time.Time
	FinishedAt time.Time

	started      chan struct{}
	startedOnce  bool
	finished     chan struct{}
	finishedOnce bool
	active       bool
	cancel       context.CancelFunc
	cancelAsked  bool

	resultStatus int
	result       map[string]any
}

// jobView is the JSON shape of a job in the API.
type jobView struct {
	ID         string `json:"id"`
	Owner      string `json:"owner"`
	Kind       string `json:"kind"`
	Label      string `json:"label"`
	Connection string `json:"connection"`
	State      string `json:"state"`
	Phase      string `json:"phase,omitempty"`
	Rows       int    `json:"rows,omitempty"`
	Position   int    `json:"queue_position"`
	WaitMS     int64  `json:"wait_ms"`
	ElapsedMS  int64  `json:"elapsed_ms"`
	QueuedAt   string `json:"queued_at"`
	StartedAt  string `json:"started_at,omitempty"`
}

// jobManager runs a bounded worker pool with a bounded FIFO queue. It keeps
// queue state in memory only, so a restart starts with an empty queue.
type jobManager struct {
	mu         sync.Mutex
	jobs       map[string]*job
	queue      []*job
	active     map[string]int
	running    int
	maxWorkers int
	now        func() time.Time
}

func newJobManager() *jobManager {
	return &jobManager{
		jobs:       map[string]*job{},
		active:     map[string]int{},
		maxWorkers: 1,
		now:        time.Now,
	}
}

func newJobID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return strings.ReplaceAll(time.Now().UTC().Format("20060102150405.000000"), ".", "")
	}
	return hex.EncodeToString(buf)
}

// submit admits a job as running when a worker is free, or puts it in the
// queue. It refuses with errUserBusy or errQueueFull instead of waiting
// forever, so the caller can answer with a clear retry message.
func (m *jobManager) submit(owner, kind, label, connection string, lim jobLimits) (*job, error) {
	if lim.maxWorkers <= 0 {
		lim.maxWorkers = 1
	}
	if lim.queueLimit < 0 {
		lim.queueLimit = 0
	}
	if lim.perUser <= 0 {
		lim.perUser = 1
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	m.pruneLocked(now)
	m.maxWorkers = lim.maxWorkers
	if m.active[owner] >= lim.perUser {
		return nil, errUserBusy
	}

	j := &job{
		ID:         newJobID(),
		Owner:      owner,
		Kind:       kind,
		Label:      label,
		Connection: connection,
		QueuedAt:   now,
		State:      jobQueued,
		started:    make(chan struct{}),
		finished:   make(chan struct{}),
		active:     true,
	}
	if m.running < lim.maxWorkers && len(m.queue) == 0 {
		m.jobs[j.ID] = j
		m.active[owner]++
		m.startLocked(j, now)
		return j, nil
	}
	if len(m.queue) >= lim.queueLimit {
		return nil, errQueueFull
	}
	m.jobs[j.ID] = j
	m.active[owner]++
	m.queue = append(m.queue, j)
	// A new submission may carry a higher worker limit than the last one.
	// Start waiting jobs at once so the free slots are not left idle.
	m.dispatchLocked(now)
	return j, nil
}

// startLocked moves a queued job to running and wakes its handler.
func (m *jobManager) startLocked(j *job, now time.Time) {
	j.State = jobRunning
	j.Phase = "running"
	j.StartedAt = now
	m.running++
	closeStarted(j)
}

// closeStarted wakes the handler waiting for a start exactly once.
func closeStarted(j *job) {
	if j.startedOnce {
		return
	}
	j.startedOnce = true
	close(j.started)
}

// closeFinished wakes a waiter for the final result exactly once.
func closeFinished(j *job) {
	if j.finishedOnce {
		return
	}
	j.finishedOnce = true
	close(j.finished)
}

// waitForStart waits until the job runs, is cancelled, or waits too long. The
// run timeout must start after this returns nil.
func (m *jobManager) waitForStart(j *job, maxWait time.Duration) error {
	var timer *time.Timer
	var timeout <-chan time.Time
	if maxWait > 0 {
		timer = time.NewTimer(maxWait)
		timeout = timer.C
		defer timer.Stop()
	}
	select {
	case <-j.started:
	case <-timeout:
		m.mu.Lock()
		if j.State == jobQueued {
			m.removeQueuedLocked(j)
			j.State = jobExpired
			j.FinishedAt = m.now()
			m.releaseActiveLocked(j)
			closeStarted(j)
			m.mu.Unlock()
			return errQueueWait
		}
		m.mu.Unlock()
	}

	m.mu.Lock()
	state := j.State
	m.mu.Unlock()
	switch state {
	case jobCancelled, jobExpired, jobCancelling:
		return errJobCancelled
	}
	return nil
}

// waitFinished waits until the job has a final state and result.
func (m *jobManager) waitFinished(j *job) {
	<-j.finished
}

// setCancel stores the cancel function of a running job. If a cancel request
// arrived in the small window before it was stored, the context is cancelled
// now so the process cannot run on.
func (m *jobManager) setCancel(j *job, cancel context.CancelFunc) {
	m.mu.Lock()
	if j.State == jobCancelling || j.cancelAsked || j.State != jobRunning {
		m.mu.Unlock()
		cancel()
		return
	}
	j.cancel = cancel
	m.mu.Unlock()
}

// setPhase records what a running job is doing, so the page can show progress.
func (m *jobManager) setPhase(j *job, phase string, rows int) {
	m.mu.Lock()
	if j.active {
		j.Phase = phase
		if rows > 0 {
			j.Rows = rows
		}
	}
	m.mu.Unlock()
}

// finish records the last state of a job and lets the next queued job start.
// It is safe to call after a cancelled or expired wait.
func (m *jobManager) finish(j *job, state string) {
	m.finishWithResult(j, state, 0, nil)
}

// finishWithResult is finish plus the answer the job produced, so an async run
// can be read later through /api/jobs/<id>.
func (m *jobManager) finishWithResult(j *job, state string, status int, payload map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	wasRunning := j.State == jobRunning || j.State == jobCancelling
	if j.State == jobQueued {
		m.removeQueuedLocked(j)
	}
	if j.active {
		m.releaseActiveLocked(j)
	}
	if wasRunning && m.running > 0 {
		m.running--
	}
	j.State = state
	j.Phase = ""
	j.FinishedAt = now
	j.cancel = nil
	j.cancelAsked = false
	if payload != nil {
		j.result = payload
		j.resultStatus = status
	}
	closeStarted(j)
	closeFinished(j)
	m.dispatchLocked(now)
}

// resultOf reads the answer a finished or running job has produced so far.
func (m *jobManager) resultOf(j *job) (int, map[string]any, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return j.resultStatus, j.result, j.State
}

// dispatchLocked starts queued jobs while a worker is free.
func (m *jobManager) dispatchLocked(now time.Time) {
	for m.running < m.maxWorkers && len(m.queue) > 0 {
		next := m.queue[0]
		m.queue = m.queue[1:]
		m.startLocked(next, now)
	}
}

func (m *jobManager) removeQueuedLocked(j *job) {
	for i, item := range m.queue {
		if item == j {
			m.queue = append(m.queue[:i], m.queue[i+1:]...)
			return
		}
	}
}

func (m *jobManager) releaseActiveLocked(j *job) {
	if !j.active {
		return
	}
	j.active = false
	if n := m.active[j.Owner]; n > 1 {
		m.active[j.Owner] = n - 1
	} else {
		delete(m.active, j.Owner)
	}
}

// cancel stops a queued job or asks a running job to stop. The owner or an
// administrator may cancel. A finished job says so instead of changing.
func (m *jobManager) cancel(id, requester string, admin bool) (string, *job, error) {
	m.mu.Lock()
	j, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return "", nil, errJobNotFound
	}
	if !admin && !strings.EqualFold(j.Owner, requester) {
		m.mu.Unlock()
		return "", j, errJobForbidden
	}
	switch j.State {
	case jobQueued:
		m.removeQueuedLocked(j)
		j.State = jobCancelled
		j.Phase = ""
		j.FinishedAt = m.now()
		m.releaseActiveLocked(j)
		closeStarted(j)
		m.mu.Unlock()
		return "cancelled", j, nil
	case jobRunning:
		j.State = jobCancelling
		j.cancelAsked = true
		cancel := j.cancel
		m.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return "cancelled", j, nil
	case jobCancelling:
		m.mu.Unlock()
		return "cancelled", j, nil
	default:
		m.mu.Unlock()
		return "already finished", j, nil
	}
}

// detail returns one job the viewer may see and, when it has finished, its
// saved result payload and HTTP status.
func (m *jobManager) detail(id, requester string, admin bool) (jobView, int, map[string]any, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return jobView{}, 0, nil, false, errJobNotFound
	}
	if !admin && !strings.EqualFold(j.Owner, requester) {
		return jobView{}, 0, nil, false, errJobForbidden
	}
	positions := map[string]int{}
	for i, q := range m.queue {
		positions[q.ID] = i + 1
	}
	now := m.now()
	view := m.viewLocked(j, now, positions)
	finished := !isActiveJobState(j.State)
	if !finished {
		return view, 0, nil, false, nil
	}
	return view, j.resultStatus, j.result, true, nil
}

// list returns the jobs the viewer may see: administrators see all, others
// see their own. Active jobs come first, then the newest finished ones.
func (m *jobManager) list(requester string, admin bool) []jobView {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	positions := map[string]int{}
	for i, j := range m.queue {
		positions[j.ID] = i + 1
	}
	views := make([]jobView, 0, len(m.jobs))
	for _, j := range m.jobs {
		if !admin && !strings.EqualFold(j.Owner, requester) {
			continue
		}
		views = append(views, m.viewLocked(j, now, positions))
	}
	sort.Slice(views, func(i, a int) bool {
		liveA := isActiveJobState(views[a].State)
		liveB := isActiveJobState(views[i].State)
		if liveA != liveB {
			return liveA
		}
		if liveA {
			if views[a].State == jobQueued && views[i].State == jobQueued {
				return views[a].Position < views[i].Position
			}
			if (views[a].State == jobQueued) != (views[i].State == jobQueued) {
				return views[i].State == jobQueued
			}
		}
		return views[a].QueuedAt > views[i].QueuedAt
	})
	return views
}

// viewLocked builds the API view of one job. The caller holds m.mu.
func (m *jobManager) viewLocked(j *job, now time.Time, positions map[string]int) jobView {
	view := jobView{
		ID:         j.ID,
		Owner:      j.Owner,
		Kind:       j.Kind,
		Label:      j.Label,
		Connection: j.Connection,
		State:      j.State,
		Phase:      j.Phase,
		Rows:       j.Rows,
		Position:   positions[j.ID],
		QueuedAt:   j.QueuedAt.UTC().Format(time.RFC3339),
	}
	if !j.StartedAt.IsZero() {
		view.StartedAt = j.StartedAt.UTC().Format(time.RFC3339)
		view.WaitMS = j.StartedAt.Sub(j.QueuedAt).Milliseconds()
	} else {
		view.WaitMS = now.Sub(j.QueuedAt).Milliseconds()
	}
	end := now
	if !j.FinishedAt.IsZero() {
		end = j.FinishedAt
	}
	if !j.StartedAt.IsZero() {
		view.ElapsedMS = end.Sub(j.StartedAt).Milliseconds()
	}
	return view
}

func isActiveJobState(state string) bool {
	return state == jobQueued || state == jobRunning || state == jobCancelling
}

// pruneLocked drops finished jobs after fifteen minutes so a long-running
// server does not keep old records in memory.
func (m *jobManager) pruneLocked(now time.Time) {
	for id, j := range m.jobs {
		if j.active {
			continue
		}
		if j.FinishedAt.IsZero() || now.Sub(j.FinishedAt) > 15*time.Minute {
			delete(m.jobs, id)
		}
	}
}
