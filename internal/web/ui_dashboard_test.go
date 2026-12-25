package web

import (
	"strings"
	"testing"
)

// The Dashboard and the scheduled runs are on the page for the administrator.
func TestDashboardAndSchedulingControls(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()
	for _, want := range []string{
		`id="nav-dashboard"`,
		`id="view-dashboard"`,
		`id="dashboard-stats"`,
		`id="dashboard-jobs"`,
		`id="dashboard-schedules"`,
		`id="run-schedule-row"`,
		`id="run-schedule"`,
		`id="run-schedule-at"`,
		`id="run-schedule-repeat"`,
		`id="run-schedule-hint"`,
		`id="schedules-card"`,
		`id="schedules"`,
		`id="schedule-status"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page is missing %s", want)
		}
	}
	for _, want := range []string{
		`api("/api/schedule", {`,
		`byId("run-schedule").disabled = busy;`,
		`byId("run-schedule-at").disabled = busy;`,
		`byId("run-schedule-repeat").disabled = busy;`,
		`byId("run-schedule-row").classList.toggle("hidden", !admin);`,
		`byId("run-schedule-hint").classList.toggle("hidden", !admin);`,
		`byId("schedules-card").classList.toggle("hidden", !admin);`,
		`api("/api/schedules")`,
		"function repeatTitle(",
		`api("/api/schedule/cancel", { id: item.id })`,
		"function renderScheduleTable(",
		"async function loadDashboard(",
		"function renderDashboard(",
		`statCard("Workers in use"`,
		`statCard("Waiting in queue"`,
		`statCard("Queue waits"`,
		`name === "dashboard"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
}
