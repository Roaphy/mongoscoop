package web

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// The page that is served holds every control the work added, and the site name
// box that was removed stays removed.
func TestPageServesTheNewControls(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)

	page := boss.get(t, "/").Body.String()
	for _, id := range []string{
		`id="settings-company"`,
		`id="settings-help"`,
		`id="user-form-status"`,
		`id="user-group-filter"`,
		`id="user-group-all"`,
		`id="user-group-none"`,
		`id="conn-group-filter"`,
		`id="conn-group-all"`,
		`id="conn-group-none"`,
		`id="group-user-filter"`,
		`id="group-user-all"`,
		`id="group-user-none"`,
		`id="group-form-card"`,
		`id="group-save"`,
		`id="group-status"`,
		`id="profile-save"`,
		`id="profile-current"`,
		`id="profile-new"`,
		`id="profile-created"`,
		`id="view-activity"`,
		`id="nav-activity"`,
		`data-view="activity"`,
	} {
		if !strings.Contains(page, id) {
			t.Errorf("the page is missing %s", id)
		}
	}
	if strings.Contains(page, `id="settings-site"`) {
		t.Error("the page still has the site name box")
	}
}

// The script that runs the page holds the behaviour a request test cannot reach:
// the default group of a new data source, the search and buttons of the tick
// lists, the unlock button and the company name in the top bar.
func TestScriptCarriesThePageBehaviour(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)

	script := boss.get(t, "/assets/app.js").Body.String()
	for _, want := range []string{
		`connection ? connection.groups || [] : ["public"]`,
		"function applyPickFilter(",
		"function visibleTicks(",
		`applyPickFilter("user-groups")`,
		`applyPickFilter("conn-groups")`,
		`applyPickFilter("group-users")`,
		"function unlockUser(",
		"function applyCompanyName(",
		`api("/api/group/delete"`,
		`api("/api/user/unlock"`,
		`byId("user-form-status")`,
		"async function loadAudit(",
		// The file tag comes before its two buttons, and stays that way.
		"fileBox.append(mark, buttons)",
		`byId("nav-activity")`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}

	style := boss.get(t, "/assets/style.css").Body.String()
	for _, want := range []string{"td.cell-file", ".file-cell", ".pick-tools", ".login-company"} {
		if !strings.Contains(style, want) {
			t.Errorf("the stylesheet does not hold %s", want)
		}
	}
}

// The Run card says how printed text becomes columns, the Script card answers
// next to its own button, and the search card offers an order that is optional.
func TestExportCardHoldsTheNewOptions(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)

	page := boss.get(t, "/").Body.String()
	// The Run card has one button and no boxes: every run is an Excel file, and
	// printed text always has a header line.
	for _, gone := range []string{`id="excel"`, `id="text-header"`, `id="settings-excel"`} {
		if strings.Contains(page, gone) {
			t.Errorf("the page still holds %s", gone)
		}
	}
	// The Run card holds one choice: the file type, Excel or CSV.
	for _, id := range []string{
		`id="run-format"`,
		`<option value="xlsx" selected>`,
		`<option value="csv">`,
	} {
		if !strings.Contains(page, id) {
			t.Errorf("the Run card is missing %s", id)
		}
	}
	for _, id := range []string{
		`id="script-status"`,
		`id="filter-sort-field"`,
		`id="filter-sort-dir"`,
		`<option value="">no order</option>`,
	} {
		if !strings.Contains(page, id) {
			t.Errorf("the page is missing %s", id)
		}
	}
	// A message about the script belongs under the button that made it, not at
	// the end of the page in the Run card.
	saveAt := strings.Index(page, `id="script-save"`)
	statusAt := strings.Index(page, `id="script-status"`)
	runStatusAt := strings.Index(page, `id="run-status"`)
	if saveAt < 0 || statusAt < 0 || runStatusAt < 0 {
		t.Fatal("a status line is missing")
	}
	if statusAt < saveAt || statusAt > runStatusAt {
		t.Error("the script status line is not in the Script card under its button")
	}

	script := boss.get(t, "/assets/app.js").Body.String()
	for _, want := range []string{
		// The first printed line always names the columns.
		`text_header: true`,
		// The generated query names its database.
		`db.getSiblingDB(`,
		`database.getCollection(`,
		// The optional order goes before the limit.
		"function renderSortChoices(",
		`shapeState.sort.path`,
		`.sort({ `,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
	orderAt := strings.Index(script, `.sort({ `)
	limitAt := strings.Index(script, `lines.push("  .limit(1000)")`)
	if orderAt < 0 || limitAt < 0 || orderAt > limitAt {
		t.Error("the order has to come before the limit in the generated query")
	}
}

// The activity log has its own page for the administrator, and it is no longer
// a card of Settings. A standard user never reaches it.
func TestTheActivityLogHasItsOwnPage(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()

	settingsAt := strings.Index(page, `id="view-settings"`)
	activityAt := strings.Index(page, `id="view-activity"`)
	tableAt := strings.Index(page, `id="audit-table"`)
	if settingsAt < 0 || activityAt < 0 || tableAt < 0 {
		t.Fatalf("a view is missing: settings %d, activity %d, table %d", settingsAt, activityAt, tableAt)
	}
	if tableAt < activityAt || tableAt > settingsAt {
		t.Error("the activity log is not inside the Activity page")
	}

	sara := savedUser(t, handler, "sara", "sales")
	if recorder := sara.get(t, "/api/audit"); recorder.Code != http.StatusForbidden {
		t.Errorf("a standard user reading the log: %d", recorder.Code)
	}
}

// The site name was removed: an old config key that arrives in a settings save
// is not stored and not sent back to the page.
func TestTheStateHasNoSiteName(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)

	body := `{"idle_minutes":5,"keep_days":30,"keep_runs":25,"preview_rows":200,` +
		`"signin_attempts":10,"audit_days":30,"max_rows":1000000,"site_name":"Old Name"}`
	if recorder := boss.post(t, "/api/settings", body); recorder.Code != http.StatusOK {
		t.Fatalf("saving: %d %s", recorder.Code, recorder.Body)
	}
	if state := boss.get(t, "/api/state").Body.String(); strings.Contains(state, "site_name") {
		t.Errorf("the state still carries the removed site name: %s", state)
	}
	if page := boss.get(t, "/login").Body.String(); strings.Contains(page, "Old Name") {
		t.Error("the removed site name is still on the sign-in page")
	}
}

// The page is told when the signed-in account was made, and when every account
// was made, so Users and Profile can both show the date.
func TestStateCarriesTheCreationDates(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	savedUser(t, handler, "sara", "sales")

	state := boss.get(t, "/api/state").Body.String()
	// One for the signed-in account and one for each account in the list.
	if strings.Count(state, `"created_at":"`) < 2 {
		t.Errorf("the creation dates are missing from the state: %s", state)
	}
	if script := boss.get(t, "/assets/app.js").Body.String(); !strings.Contains(script, "function formatStamp(") {
		t.Error("app.js has no date and time format for the creation dates")
	}
}

// An account from an older config has no date, and the page is told so instead
// of a year-1 date.
func TestAnUnknownCreationDateIsEmpty(t *testing.T) {
	if got := stamp(time.Time{}); got != "" {
		t.Errorf("a zero date = %q, want an empty string", got)
	}
	when := time.Date(2026, 12, 7, 23, 16, 30, 0, time.UTC)
	if got := stamp(when); got != "2026-12-07T23:16:30Z" {
		t.Errorf("a real date = %q", got)
	}
}

// The company name is the administrator's text, and it is escaped into the
// sign-in page instead of becoming markup.
func TestLoginPageEscapesTheCompanyName(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)

	body := `{"idle_minutes":5,"keep_days":30,"keep_runs":25,"preview_rows":200,` +
		`"signin_attempts":10,"audit_days":30,"max_rows":1000000,` +
		`"company_name":"<b>Acme</b> & Co"}`
	if recorder := boss.post(t, "/api/settings", body); recorder.Code != http.StatusOK {
		t.Fatalf("saving: %d %s", recorder.Code, recorder.Body)
	}
	page := signedOut(handler).get(t, "/login").Body.String()
	if strings.Contains(page, "<b>Acme</b>") {
		t.Error("the company name is written into the page as markup")
	}
	if !strings.Contains(page, "&lt;b&gt;Acme&lt;/b&gt; &amp; Co") {
		t.Error("the escaped company name is not on the sign-in page")
	}
}
