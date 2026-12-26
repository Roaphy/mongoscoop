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
		`id="run-schedule"`,
		`id="run-schedule-at"`,
		`id="run-schedule-repeat"`,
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
