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
		`id="settings-support"`,
		`id="user-form-status"`,
		`id="user-active"`,
		`class="checkbox active-check"`,
		`class="field active-field"`,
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
		`id="audit-export"`,
		`id="audit-clear"`,
		`id="settings-lock"`,
		`id="settings-timeout"`,
		"Run timeout seconds",
		`id="backup-last"`,
		`id="backup-last-relative"`,
		`id="backup-passphrase-generate"`,
		`id="settings-restore-card"`,
		`id="backup-restore-pick"`,
		`id="backup-restore-encrypted"`,
		`id="backup-restore-confirm"`,
		`id="settings-restore"`,
		"Current configuration snapshot",
		"Create backup",
		"Restore backup",
		"A pre-restore snapshot is saved automatically for rollback.",
		"everyone is signed out",
		"Lock minutes",
		`href="/api/audit.csv"`,
		`id="users-export"`,
		`href="/api/users.csv"`,
		"Export CSV",
		`data-view="activity"`,
	} {
		if !strings.Contains(page, id) {
			t.Errorf("the page is missing %s", id)
		}
	}
	if strings.Contains(page, `id="settings-site"`) {
		t.Error("the page still has the site name box")
	}
	// The page asks for the script and sheet by version, so a browser cannot
	// keep the old bytes under the same name after a deploy.
	for _, want := range []string{`src="/assets/app.js?v=`, `href="/assets/style.css?v=`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not ask for %s by version", want)
		}
	}
}

// A reload shows a loading state, not Export, and the view switches before the
// audit log is read.
func TestPageShowsLoadingInsteadOfExportOnReload(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()

	if !strings.Contains(page, `id="view-loading"`) {
		t.Error("the page has no loading state for a reload")
	}
	if !strings.Contains(page, `class="view hidden" id="view-export"`) {
		t.Error("the Export page is visible before the state is loaded")
	}
	for _, view := range []string{"sources", "history", "users", "activity", "settings", "profile"} {
		if !strings.Contains(page, `class="view hidden" id="view-`+view+`"`) {
			t.Errorf("the %s page is not hidden before the state is loaded", view)
		}
	}
	loadingAt := strings.Index(page, `id="view-loading"`)
	exportAt := strings.Index(page, `id="view-export"`)
	if loadingAt < 0 || exportAt < 0 || loadingAt > exportAt {
		t.Error("the loading state does not come before the Export page")
	}
	for _, want := range []string{
		`const loading = byId("view-loading");`,
		`loading.classList.add("hidden");`,
		`const auditReadOnShow = booted && state.view === "activity";`,
		`if (!auditReadOnShow) loadAudit();`,
		`showView("export");`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
	if strings.Contains(script, "await loadAudit();") {
		t.Error("loadState still waits for the audit log before switching views")
	}
	showAt := strings.Index(script, "showView(state.view);")
	auditAt := strings.Index(script, "if (!auditReadOnShow) loadAudit();")
	if showAt < 0 || auditAt < 0 || auditAt < showAt {
		t.Error("the audit log is still read before the view switches")
	}
}

// The script that runs the page holds the behaviour a request test cannot reach:
// the default group of a new data source, the search and buttons of the tick
// lists, the unlock button and the company name in the top bar.
func TestScriptCarriesThePageBehaviour(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)

	script := boss.get(t, "/assets/app.js").Body.String()
	// The row turn on or off click must check the refreshed row before it
	// shows the green Saved line, and the script must not be kept from an
	// older build by the browser cache.
	for _, want := range []string{
		"async function setUserActive(",
		"refreshed.active !== active",
		"Saved, but the list did not refresh. Reload the page.",
		// The row button words and the value it sends are one variable: an
		// account that is off (inactive) gets Activate and sends
		// nextActive=true; an account that is on gets Deactivate and sends
		// nextActive=false. The old form sent the opposite value while the
		// words read the other way, so Deactivate turned the account on and
		// said Activated. That flipped form must stay gone.
		"const nextActive = inactive;",
		"addItem(nextActive ? \"Activate\" : \"Deactivate\", {",
		"setUserActive(user, nextActive, null)",
		"function renderLastBackup(",
		"function renderBackupPicks(",
		"function relativeFromNow(",
		"function updateRestoreSelection(",
		"function backupPassphraseStrength(",
		"function updateBackupPassphraseStrength(",
		"function generateBackupPassphrase(",
		`api("/api/backup/restore"`,
		"state.backups",
		"function armLockRefresh(",
		"async function refreshLockRows(",
		"Date.parse(user.locked_until",
		`line.textContent = "Last backup: " + when;`,
		"line.title = relative ?",
		"relativeLine.textContent = relative",
		"No backup saved yet.",
		"state.lastBackup",
		"backup-restore-confirm",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("the script is missing the row turn on or off check: %s", want)
		}
	}
	if recorder := boss.get(t, "/assets/app.js"); recorder.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("page script cache header = %q, want no-store", recorder.Header().Get("Cache-Control"))
	}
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
		// The File column has one download control per row, with the format
		// icon and word beside the download arrow. Delete stays separate.
		"function fileDownloadControl(run)",
		"fileDownloadControl(run)",
		"fileBox.append(link)",
		`link.setAttribute("aria-label", "Download " + format + " file")`,
		"file-download--excel",
		"file-download--csv",
		"file-type-icon",
		"download-icon",
		`link.classList.add("is-loading")`,
		`link.setAttribute("aria-busy", "true")`,
		`link.removeAttribute("aria-busy")`, `byId("nav-activity")`,
		// The page watches its own session and says a person is here, so the
		// idle rule does not sign out a browser that is in use.
		`new EventSource("/api/session/watch")`,
		`api("/api/session/touch", {})`,
		// A click, a key, a wheel and a move of the mouse are all use.
		`for (const kind of ["pointerdown", "keydown", "input", "wheel", "pointermove"])`,
		// A scroll does not bubble, so it is caught on the way down: the page
		// scrolls its own column, and a touch screen never sends a wheel.
		`window.addEventListener("scroll", touchSession, { passive: true, capture: true })`,
		// The wait between two touches is a quarter of the idle setting, with no
		// fixed number that could be longer than the setting itself.
		"function touchEvery() {",
		`const idle = Number(state.settings.idleMinutes) || 0;`,
		`return Math.max(1000, (idle * 60000) / 4);`,
		`if (idle <= 0) return Infinity;`,
		`if (now - lastTouch < touchEvery()) return;`,
		"loadState().then(() => {",
		"watchSession();",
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
	// The Users table uses a fixed layout inside its card, so actions are never
	// clipped and the page does not scroll sideways. The old wide-table rule
	// with min-width 1120px must stay gone.
	for _, want := range []string{
		"#users { table-layout: fixed; width: 100%; min-width: 0; }",
		"#users th, #users td { white-space: nowrap; vertical-align: middle; padding: 6px 8px; }",
		"#users td.cell-ellipsis {",
		"overflow: hidden;",
		"text-overflow: ellipsis;",
		"td.cell-status { vertical-align: middle; }",
		"flex-wrap: wrap;",
		"td.cell-actions { white-space: nowrap; vertical-align: middle; padding-left: 6px; padding-right: 6px; }",
	} {
		if !strings.Contains(style, want) {
			t.Errorf("the stylesheet does not hold the fitted Users row rule: %s", want)
		}
	}
	for _, gone := range []string{
		"#users { table-layout: auto; min-width: 1120px; }",
		"#users th:nth-child(6), #users td.cell-status { width: 190px; }",
	} {
		if strings.Contains(style, gone) {
			t.Errorf("the stylesheet still holds the squeezed Users rule: %s", gone)
		}
	}
	// The lock tag itself stays short: no date and time inside it, and no
	// long Wait words. The time lives only in the hover text.
	for _, gone := range []string{"Locked (timed) · opens ", "Wait from this computer"} {
		if strings.Contains(script, gone) {
			t.Errorf("the lock tag still carries the long text: %s", gone)
		}
	}
	if strings.Contains(script, "setUserActive(user, !inactive") {
		t.Error("the row button still sends the flipped value")
	}
	for _, want := range []string{`"Locked (timed)"`, `"Computer wait"`, `"cell-status"`, `"cell-actions"`, `"cell-ellipsis"`, `name.title = user.username`, `group.title = group.textContent`} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
}

// The page picks up the signed-in account's active job after a reload or a
// new sign-in, and attaches to that job when a new run is refused as busy.
func TestScriptResumesMyActiveJob(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()

	if !strings.Contains(page, `id="run-cancel"`) || !strings.Contains(page, "Cancel run") {
		t.Error("the Run card has no Cancel run button")
	}
	for _, want := range []string{
		`error.status = response.status;`,
		`api("/api/jobs")`,
		`String(job.owner || "").toLowerCase() === me`,
		`ACTIVE_JOB_STATES.includes(job.state)`,
		"function attachActiveJob(job)",
		"async function watchAttachedJob(",
		"async function finishAttachedJob(",
		"async function resumeActiveJob(",
		"resumeActiveJob();",
		"function isAlreadyBusy(error)",
		`return data.reason === "user_busy";`,
		"if (isAlreadyBusy(error)) {",
		"const job = await findMyActiveJob().catch(() => null);",
		"attached = true;",
		"attachActiveJob(job);",
		"if (!attached) {",
		`api("/api/jobs/" + encodeURIComponent(jobId))`,
		`api("/api/run/cancel", { id })`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
	// The page asks /api/jobs after /api/state is loaded, so sign-in and a
	// reload both find the account's active job.
	stateAt := strings.Index(script, "loadState().then(() => {")
	resumeAt := strings.Index(script, "resumeActiveJob();")
	if stateAt < 0 || resumeAt < 0 || resumeAt < stateAt {
		t.Error("the page does not resume an active job when it loads")
	}
	if strings.Contains(script, "/already have a job/i") {
		t.Error("the page still decides that the account is busy from the error text")
	}
	// A busy run attaches before the catch block shows the busy error.
	runAt := strings.Index(script, `byId("run").addEventListener("click"`)
	if runAt < 0 {
		t.Fatal("app.js has no run click handler")
	}
	runHandler := script[runAt:]
	busyAt := strings.Index(runHandler, "if (isAlreadyBusy(error)) {")
	errorAt := strings.Index(runHandler, "data.error ? data : { error: error.message }")
	if busyAt < 0 || errorAt < 0 || busyAt > errorAt {
		t.Error("the busy check does not run before the run error is shown")
	}
}

// Settings has a field for the run timeout, sends it in the save, and keeps
// the Save settings button in the Jobs and queue card after its fields.
func TestSettingsOfferRunTimeoutAndSavePlacement(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()

	for _, want := range []string{
		`<label>Run timeout seconds<input id="settings-timeout" type="number" min="1" max="3600" inputmode="numeric" /></label>`,
		`<label class="checkbox field"><input id="settings-retry" type="checkbox" checked /> Retry transient failures</label>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the Settings page is missing %s", want)
		}
	}
	jobsAt := strings.Index(page, `<h3>Jobs and queue</h3>`)
	timeoutAt := strings.Index(page, `id="settings-timeout"`)
	perUserAt := strings.Index(page, `id="settings-peruser"`)
	retryAt := strings.Index(page, `id="settings-retry"`)
	saveAt := strings.Index(page, `id="settings-save"`)
	backupAt := strings.Index(page, `<h3>Backup</h3>`)
	if jobsAt < 0 || timeoutAt < 0 || perUserAt < 0 || retryAt < 0 || saveAt < 0 || backupAt < 0 {
		t.Fatal("the Settings page is missing the Jobs and queue card or its controls")
	}
	if jobsAt > timeoutAt || timeoutAt > perUserAt || perUserAt > retryAt || retryAt > saveAt || saveAt > backupAt {
		t.Error("Save settings is not after the Jobs and queue fields and before Backup")
	}

	for _, want := range []string{
		"timeoutSeconds: 300,",
		"data.timeout_seconds",
		`byId("settings-timeout").value = String(settings.timeoutSeconds || 300);`,
		`wholeNumber("settings-timeout", 1, 3600, "The run timeout")`,
		"timeout_seconds: timeout,",
		"retryDisabled: Boolean(data.retry_disabled),",
		`byId("settings-retry").checked = !settings.retryDisabled;`,
		`retry_disabled: !byId("settings-retry").checked,`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
}

// Settings has a Support URL field that loads from state and saves through the
// settings endpoint, while leaving the default URL to the server.
func TestSettingsOffersSupportURL(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()

	for _, want := range []string{
		`<label>Support URL<input id="settings-support" maxlength="300" placeholder="https://github.com/Roaphy/mongoscoop#support"`,
		`Leave empty to use the default README Support link.`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the Settings page is missing %s", want)
		}
	}
	for _, want := range []string{
		`supportUrl: data.support_url || "",`,
		`"settings-support"`,
		`byId("settings-support").value = settings.supportUrl;`,
		`support_url: byId("settings-support").value.trim(),`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
}

// Settings keeps optional audit forwarding behind a disclosure, masks secrets,
// marks unsaved edits, guards restore as a danger zone and reports diagnostics
// check state in the page.
func TestSettingsDisclosureSecretHygieneAndDiagnosticsFeedback(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()
	style := boss.get(t, "/assets/style.css").Body.String()

	for _, want := range []string{
		`id="settings-audit-pill" class="status-pill neutral">Optional · Off<`,
		`id="settings-audit-forward" type="checkbox" role="switch"`,
		`id="settings-audit-toggle" class="mini ghost hidden"`,
		`<div id="settings-audit-body" class="audit-forward-body hidden">`,
		`id="settings-audit-webhook-secret-configured" class="secret-configured hidden"`,
		`id="settings-audit-webhook-secret-state" class="status-pill good">Configured<`,
		`id="settings-audit-webhook-secret-replace" class="mini ghost" type="button">Replace<`,
		`id="settings-audit-webhook-secret-cancel" class="mini ghost secret-cancel hidden" type="button">Keep current secret<`,
		`id="settings-audit-webhook-secret" type="password" name="mongoscoop-webhook-hmac-secret" placeholder="Optional" autocomplete="new-password"`,
		`data-reveal="settings-audit-webhook-secret"`,
		`<label class="checkbox field warning-field">`,
		`Allow plain HTTP webhook`,
		`Warning: URL and events travel unencrypted. Use only on a trusted network.`,
		`id="settings-audit-test" class="ghost" type="button" disabled>Send test event<`,
		`id="backup-passphrase" type="password" name="mongoscoop-backup-passphrase" autocomplete="new-password"`,
		`data-reveal="backup-passphrase"`,
		`id="settings-dirty" class="status-pill warn settings-dirty hidden"`,
		`id="settings-dirty-inline" class="status-pill warn hidden"`,
		`<h3>Backup</h3>`,
		`Current configuration snapshot`,
		`id="backup-last" class="backup-last">No backup saved yet.<`,
		`id="backup-last-relative" class="hint backup-last-relative"`,
		`id="backup-passphrase-generate" class="ghost" type="button" aria-label="Generate backup passphrase">Generate<`,
		`id="backup-passphrase-strength" class="field-hint backup-strength warn" role="status" aria-live="polite">Empty passphrase — the backup will be unencrypted.<`,
		`AES-256-GCM encryption with a PBKDF2-HMAC-SHA256 key`,
		`a copy of <code>secret.key</code> sits beside the backup`,
		`It does not replace the backup passphrase.`,
		`id="settings-backup" class="primary" type="button">Create backup<`,
		`id="settings-restore-card"`,
		`id="backup-restore-encrypted" class="status-pill neutral">No backup selected<`,
		`id="backup-restore-warning" class="restore-callout" role="note">`,
		`A pre-restore snapshot is saved automatically for rollback.`,
		`id="backup-restore-confirm" type="checkbox" disabled`,
		`id="settings-restore" class="ghost danger" type="button" disabled>Restore backup<`,
		`id="backup-restore-status" class="status"`,
		`placeholder="e.g. it@example.com"`,
		`Example placeholder only`,
		`<strong>Locked (timed)</strong>`,
		`<strong>Computer wait</strong>`,
		`<summary>How sign-in limits and lock tags work</summary>`,
		`<summary>How history cleanup works</summary>`,
		`<summary>How workers, queue waits and retries work</summary>`,
		`<span class="field-hint">0 = forever</span>`,
		`id="diagnostics-feedback"`,
		`id="diagnostics-checked" class="field-hint diagnostics-checked">Last checked: —<`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the Settings page is missing %s", want)
		}
	}
	if got := strings.Count(page, "0 = forever"); got < 3 {
		t.Errorf("retention copy marks 0 = forever %d times, want at least 3", got)
	}
	for _, order := range [][2]string{
		{`id="audit-forward-card"`, `id="settings-jobs-card"`},
		{`id="settings-jobs-card"`, `id="settings-backup-card"`},
		{`id="settings-backup-card"`, `id="settings-restore-card"`},
		{`id="settings-restore-card"`, `id="diagnostics-card"`},
	} {
		before := strings.Index(page, order[0])
		after := strings.Index(page, order[1])
		if before < 0 || after < 0 || before > after {
			t.Errorf("the Settings cards are out of order: %s then %s", order[0], order[1])
		}
	}

	for _, want := range []string{
		`function settingsFormSnapshot() {`,
		`function settingsDirty() {`,
		`function updateSettingsDirty() {`,
		`function setSecretVisibility(inputId, visible) {`,
		`function savedAuditForwardValid() {`,
		`function renderWebhookSecretState() {`,
		`function updateAuditForwardUI() {`,
		`auditFieldsOpen = settings.auditForwardEnabled;`,
		`settingsBaseline = settingsFormSnapshot();`,
		`byId("settings-audit-webhook-secret-replace").addEventListener("click"`,
		`byId("settings-audit-webhook-secret-cancel").addEventListener("click"`,
		`byId("settings-audit-toggle").addEventListener("click"`,
		`reason = "Save settings first. The test event uses the saved configuration.";`,
		`testButton.disabled = reason !== "";`,
		`state.diagnosticsCheckedAt = new Date().toISOString();`,
		`checked.textContent = when ? "Last checked: " + when : "Last checked: —";`,
		`button.textContent = "Checking…";`,
		`feedback.textContent = report.ok ? "Checks updated: all passed." : "Checks updated: attention needed.";`,
		`feedback.textContent = "Check failed: " + error.message;`,
		`function relativeFromNow(value) {`,
		`line.title = relative ? when + " (" + relative + ")" : when;`,
		`function updateRestoreSelection() {`,
		`pill.textContent = "Encrypted · AES-256-GCM";`,
		`pill.textContent = "Unencrypted";`,
		`if (item.version) bits.push("version " + item.version);`,
		`if (item.size) bits.push(String(item.size));`,
		`pass.disabled = !encrypted;`,
		`Not needed: this backup is not encrypted.`,
		`confirm.checked = false;`,
		`const ready = Boolean(item && confirm && confirm.checked && (!encrypted || (pass && pass.value.trim() !== "")));`,
		`Tick the confirmation box before restoring.`,
		`function generateBackupPassphrase() {`,
		`window.crypto.getRandomValues(bytes);`,
		`hint.textContent = "Strong passphrase generated. Copy it now — it cannot be recovered.";`,
		`byId("backup-passphrase-generate").addEventListener("click"`,
		`byId("backup-restore-confirm").addEventListener("change", updateRestoreSelection);`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js is missing the Settings UX behaviour %s", want)
		}
	}
	for _, gone := range []string{"the config file, as it is now", "Save a config backup", `class="backup-restore-zone"`, "Danger zone"} {
		if strings.Contains(page, gone) {
			t.Errorf("the Settings page still holds the old backup copy: %s", gone)
		}
	}
	for _, gone := range []string{`const ask = "Restore the backup from "`, "window.confirm(ask)", "danger-zone-title", ".backup-restore-zone"} {
		if strings.Contains(script, gone) || strings.Contains(style, gone) {
			t.Errorf("the Settings scripts or styles still hold the old restore behaviour: %s", gone)
		}
	}

	for _, want := range []string{
		`.audit-forward-master {`,
		`.audit-forward-body {`,
		`.warning-field {`,
		`.secret-input {`,
		`.reveal-toggle {`,
		`.settings-actionbar {`,
		`.backup-meta-row {`,
		`.backup-strength.warn {`,
		`.backup-crypto {`,
		`.restore-panel {`,
		`.restore-meta {`,
		`.restore-callout {`,
		`.restore-confirm {`,
		`.restore-confirm:has(input:focus-visible) {`,
		`.field-hint {`,
		`.diagnostics-checked {`,
		`.settings-dirty {`,
	} {
		if !strings.Contains(style, want) {
			t.Errorf("style.css is missing the Settings UX style %s", want)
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
	for _, gone := range []string{`id="excel"`, `id="text-header"`, `id="settings-excel"`, `id="run-timeout"`, `id="run-retry"`} {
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
		`id="filter-limit"`,
		`<option value="">all rows</option>`,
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
		// The optional order goes before the optional limit.
		"function renderSortChoices(",
		`shapeState.sort.path`,
		`.sort({ `,
		// The limit is a choice, and all rows is the default.
		`shapeState.limit = event.target.value`,
		`lines.push("  .limit(" + Number(shapeState.limit) + ")")`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
	if strings.Contains(script, `lines.push("  .limit(1000)")`) {
		t.Error("the generated query still hardcodes a limit of 1000")
	}
	// Timeout and retries are administrator settings, not controls on the Run card.
	for _, gone := range []string{`byId("run-timeout")`, `byId("run-retry")`, "runBody.timeout_seconds"} {
		if strings.Contains(script, gone) {
			t.Errorf("app.js still holds %s", gone)
		}
	}
	orderAt := strings.Index(script, `.sort({ `)
	limitAt := strings.Index(script, `lines.push("  .limit(" + Number(shapeState.limit) + ")")`)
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
	exportAt := strings.Index(page, `id="audit-export"`)
	if exportAt < activityAt || exportAt > settingsAt || !strings.Contains(page[activityAt:settingsAt], `href="/api/audit.csv"`) {
		t.Error("the CSV export button is not inside the Activity page")
	}
	for _, gone := range []string{`id="audit-export" type="button"`, `getElementById("audit-export")`} {
		if strings.Contains(page, gone) {
			t.Errorf("the export control has the wrong shape: %s", gone)
		}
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

// The group called public is every account, so a share to it says the same as
// Public. Each share menu names it once, and it reads Private, the groups, then
// Public.
func TestTheShareMenusShowPublicOnce(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	script := boss.get(t, "/assets/app.js").Body.String()

	for _, want := range []string{
		// The filter drops the public group, and a share to it reads as Public.
		"function shareGroups(groups) {",
		`String(group).toLowerCase() !== "public"`,
		"function shareValue(visibility, group) {",
		`return String(group).toLowerCase() === "public" ? "public" : "group:" + group;`,
		// Both menus take their lines from the filter: the Script card and
		// the History table.
		"for (const group of shareGroups(state.me.groups)) {",
		"for (const group of shareGroups(groupsOf(run))) {",
		// The History menu finds the current line with the same helper.
		"const current = shareValue(run.visibility, run.group);",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}

	// Both group menus read the filtered list, and no third menu does. The
	// chips at the side of the page are not a menu, and they keep every group.
	if got := strings.Count(script, "for (const group of shareGroups("); got != 2 {
		t.Errorf("%d group menus use the filter, want 2", got)
	}
	if got := strings.Count(script, `"Group — " + group`); got != 2 {
		t.Errorf("%d group lines are written, want 2", got)
	}

	// Private comes first, the groups next, and Public last.
	privateAt := strings.Index(script, `option("private", "Private")`)
	groupAt := strings.Index(script, `"Group — " + group`)
	publicAt := strings.Index(script, `option("public", "Public")`)
	if privateAt < 0 || groupAt < 0 || publicAt < 0 {
		t.Fatal("a share menu is missing one of its lines")
	}
	if privateAt > groupAt || groupAt > publicAt {
		t.Error("a share menu does not go Private, then the groups, then Public")
	}
}

// Both New buttons stand outside the card of their table, in a head above it,
// and both wear the same green button: New user at the top right of the Users
// page, and New group at the top right of the Groups section.
func TestEachNewButtonSitsWithItsTable(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()

	if got := strings.Count(page, `id="group-new"`); got != 1 {
		t.Errorf("%d New group buttons, want 1", got)
	}
	usersAt := strings.Index(page, `id="view-users"`)
	userButtonAt := strings.Index(page, `id="user-new"`)
	usersTableAt := strings.Index(page, `<table id="users">`)
	if usersAt < 0 || userButtonAt < 0 || usersTableAt < 0 {
		t.Fatal("the Users page is missing a part")
	}
	if userButtonAt < usersAt || userButtonAt > usersTableAt {
		t.Error("New user is not at the top right of the Users page, above its table")
	}

	// New group stands in a head above the group table, outside the card that
	// holds the table, the same way New user stands above its card.
	groupButtonAt := strings.Index(page, `id="group-new"`)
	groupsTableAt := strings.Index(page, `<table id="groups">`)
	if groupButtonAt < 0 || groupsTableAt < 0 || groupsTableAt < groupButtonAt {
		t.Fatal("the Groups section is missing a part, or the button comes after its table")
	}
	headAt := strings.LastIndex(page[:groupButtonAt], `<header class="view-head`)
	if headAt < usersAt {
		t.Fatal("New group is not in a head of its own")
	}
	head := page[headAt:groupButtonAt]
	if strings.Contains(head, "</header>") {
		t.Error("New group is not inside the head of the Groups section")
	}
	for _, want := range []string{`<h2>Groups</h2>`, "what “share with my group” means"} {
		if !strings.Contains(head, want) {
			t.Errorf("the head of the Groups section does not hold %s", want)
		}
	}
	// The button wears the same green look as New user.
	buttonEnd := groupButtonAt + 80
	if buttonEnd > len(page) {
		buttonEnd = len(page)
	}
	if !strings.Contains(page[groupButtonAt:buttonEnd], `class="primary"`) {
		t.Error("New group does not use the same green button as New user")
	}
	// The card that holds the table opens after the head, so the table sits in
	// its own box below the title and the button.
	cardAt := strings.LastIndex(page[:groupsTableAt], `<section class="card">`)
	if cardAt < groupButtonAt {
		t.Error("the group table is not in its own card below the head")
	}

	style := boss.get(t, "/assets/style.css").Body.String()
	if !strings.Contains(style, ".head-actions { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }") {
		t.Error("the stylesheet does not keep the two buttons on one line")
	}
	if !strings.Contains(style, ".group-head { margin-top: 2px; }") {
		t.Error("the stylesheet has no line for the head of the Groups section")
	}
	for _, gone := range []string{".card-title", ".card-head > .primary"} {
		if strings.Contains(style, gone) {
			t.Errorf("the stylesheet still holds %s", gone)
		}
	}
}

// The Password card keeps its Save button under the fields. No rule stands
// between them, and every other card keeps its rule.
func TestThePasswordCardHasNoRule(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)

	page := boss.get(t, "/").Body.String()
	if got := strings.Count(page, "form-actions no-rule"); got != 1 {
		t.Errorf("%d rows ask for no rule, want 1", got)
	}
	rowAt := strings.Index(page, "form-actions no-rule")
	buttonAt := strings.Index(page, `id="profile-save"`)
	if rowAt < 0 || buttonAt < 0 || buttonAt < rowAt {
		t.Error("the Save password button is not in the row with no rule")
	}

	style := boss.get(t, "/assets/style.css").Body.String()
	if !strings.Contains(style, ".form-actions.no-rule { margin-top: 14px; padding-top: 0; border-top: 0; }") {
		t.Error("the stylesheet has no line-free row for the Password card")
	}
	if !strings.Contains(style, ".form-actions { margin-top: 18px; padding-top: 14px; border-top: 1px solid var(--line); }") {
		t.Error("the stylesheet lost the rule of the other cards")
	}
}

// Activity has the new status pills and hash copy, the footer Support dialog is
// present, and the air-gap flag and mailto sanitizer are wired in the page.
func TestActivitySupportAndAirGapUI(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()
	style := boss.get(t, "/assets/style.css").Body.String()
	login := signedOut(handler).get(t, "/login").Body.String()

	for _, want := range []string{
		`id="audit-status"`,
		`id="audit-chain-pill"`,
		`id="audit-forward-pill"`,
		`<button class="ghost danger" type="button" id="audit-clear">Clear the log</button>`,
		`id="support-entry"`,
		`id="support-open"`,
		`id="support-dialog"`,
		`id="support-preview"`,
		`id="support-mailto"`,
		`id="support-copy"`,
		`Copy support email &amp; template`,
		`Community bug reports and feature requests:`,
		`Paid installation, upgrade, Kubernetes, TLS hardening, custom integration, or SLA/consulting:`,
		`Security vulnerabilities:`,
		`href="/assets/style.css?v=3.2.2n"`,
		`src="/assets/app.js?v=3.2.2n"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page is missing %s", want)
		}
	}
	if strings.Contains(page, `<a class="button ghost danger" href="#" id="audit-clear">`) {
		t.Error("Clear the log is still a link instead of a ghost-danger button")
	}
	if strings.Contains(page, "mailto:") {
		t.Error("the page has a mailto link before the state and air-gap flag are loaded")
	}
	if !strings.Contains(login, `href="/assets/style.css?v=3.2.2n"`) {
		t.Error("the sign-in page did not bump its stylesheet cache tag")
	}

	for _, want := range []string{
		`const SUPPORT_EMAIL = "ahmedhabeeb556@gmail.com";`,
		`const SUPPORT_SUBJECT = "[MongoScoop Support]";`,
		`function supportOneLine(value, max) {`,
		`.replace(/[\r\n\u0000-\u001f\u007f]+/g, " ")`,
		`encodeURIComponent(supportOneLine(SUPPORT_SUBJECT, 120))`,
		`encodeURIComponent(`,
		`return "mailto:" + SUPPORT_EMAIL + "?subject=" + subject + "&body=" + body;`,
		`state.platform = data.platform || "";`,
		`disableExternalLinks: Boolean(data.disable_external_links),`,
		`state.settings.disableExternalLinks`,
		`link.removeAttribute("href")`,
		`link.hidden = true;`,
		`link.hidden = false;`,
		`const entry = byId("support-entry");`,
		`entry.classList.toggle("hidden", disabled);`,
		`byId("support-copy").addEventListener("click", () =>`,
		`copyText(supportCopyText(), byId("support-copy"), byId("support-preview"))`,
		`byId("audit-chain-pill").textContent = chain.ok ? "Chain verified" : "Chain failed";`,
		`copy.title = "Copy full hash";`,
		`copy.addEventListener("click", () => copyText(entry.hash, copy, full));`,
		`const status = byId("audit-status");`,
		`setStatus(status, "Clearing…");`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js is missing %s", want)
		}
	}

	start := strings.Index(script, "function supportDiagnosticBody() {")
	end := strings.Index(script[start:], "function supportCopyText() {")
	if start < 0 || end < 0 {
		t.Fatal("app.js has no support diagnostic template")
	}
	template := script[start : start+end]
	for _, forbidden := range []string{
		"state.me.username", "companyName", "helpEmail", "connection",
		"chain.problem", "last_error", "auditForwarding",
	} {
		if strings.Contains(template, forbidden) {
			t.Errorf("the support template includes non-allowed data: %s", forbidden)
		}
	}
	supportStart := strings.Index(script, "const SUPPORT_EMAIL")
	supportEnd := strings.Index(script[supportStart:], "let lockTimer")
	if supportStart < 0 || supportEnd < 0 {
		t.Fatal("app.js has no support helper block")
	}
	supportCode := script[supportStart : supportStart+supportEnd]
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML"} {
		if strings.Contains(supportCode, forbidden) {
			t.Errorf("the support code uses %s", forbidden)
		}
	}

	for _, want := range []string{
		`--radius: 12px;`,
		`--radius-sm: 8px;`,
		`--control-height: 38px;`,
		`--control-height-sm: 36px;`,
		`button.ghost.danger`,
		`.status-pill.good`,
		`.footer-link`,
		`#audit-table td.cell-hash`,
		`font-variant-numeric: tabular-nums;`,
		`.hash-copy`,
		`.support-dialog`,
	} {
		if !strings.Contains(style, want) {
			t.Errorf("style.css is missing %s", want)
		}
	}
}

// The Support dialog has a fixed header and footer, an internal scroll body,
// keyboard dismissal, focus restore, and the air-gap visibility flag. The
// message template keeps its fixed recipient and sanitized diagnostics.
func TestSupportModalUXAndAirGapUI(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()
	style := boss.get(t, "/assets/style.css").Body.String()
	login := signedOut(handler).get(t, "/login").Body.String()

	for _, want := range []string{
		`id="support-entry"`,
		`id="support-open"`,
		`id="support-dialog"`,
		`class="support-dialog-header"`,
		`<h2 id="support-title">Support</h2>`,
		`id="support-close"`,
		`aria-label="Close support dialog"`,
		`&times;`,
		`id="support-dialog-body"`,
		`id="support-preview" class="support-preview"`,
		`readonly`,
		`class="support-dialog-footer"`,
		`id="support-mailto" class="button primary"`,
		`id="support-copy" class="ghost"`,
		`Copy support email &amp; template`,
		`Open email app`,
		`Community bug reports and feature requests:`,
		`Security vulnerabilities:`,
		`href="/assets/style.css?v=3.2.2n"`,
		`src="/assets/app.js?v=3.2.2n"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page is missing %s", want)
		}
	}
	if strings.Contains(page, `class="support-dialog-head"`) {
		t.Error("the old Support dialog header is still on the page")
	}
	if strings.Contains(page, `class="mini ghost" type="button" aria-label="Close support dialog"`) {
		t.Error("the floating Close box is still in the Support dialog")
	}
	if strings.Contains(page, `<pre id="support-preview"`) {
		t.Error("the Support template is still a pre block instead of a textarea")
	}
	if strings.Contains(page, "mailto:") {
		t.Error("the page has a mailto link before the state and air-gap flag are loaded")
	}
	if !strings.Contains(login, `href="/assets/style.css?v=3.2.2n"`) {
		t.Error("the sign-in page did not bump its stylesheet cache tag")
	}

	for _, want := range []string{
		`const SUPPORT_EMAIL = "ahmedhabeeb556@gmail.com";`,
		`const SUPPORT_SUBJECT = "[MongoScoop Support]";`,
		`function supportOneLine(value, max) {`,
		`.replace(/[\r\n\u0000-\u001f\u007f]+/g, " ")`,
		`encodeURIComponent(supportOneLine(SUPPORT_SUBJECT, 120))`,
		`encodeURIComponent(`,
		`return "mailto:" + SUPPORT_EMAIL + "?subject=" + subject + "&body=" + body;`,
		`state.platform = data.platform || "";`,
		`disableExternalLinks: Boolean(data.disable_external_links),`,
		`state.settings.disableExternalLinks`,
		`link.removeAttribute("href")`,
		`link.hidden = true;`,
		`link.hidden = false;`,
		`const entry = byId("support-entry");`,
		`entry.classList.toggle("hidden", disabled);`,
		`preview.value = supportCopyText();`,
		`byId("support-copy").addEventListener("click", () =>`,
		`copyText(supportCopyText(), byId("support-copy"), byId("support-preview"))`,
		`dialog.showModal()`,
		`supportFocusableItems(supportDialog)`,
		`if (event.key === "Escape") {`,
		`if (downTarget && downTarget !== supportDialog) return;`,
		`supportDialog.addEventListener("pointerdown", (event) => {`,
		`supportDialog.addEventListener("cancel", (event) => {`,
		`supportDialog.addEventListener("close", restoreSupportFocus);`,
		`restoreSupportFocus`,
		`last.focus();`,
		`first.focus();`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js is missing %s", want)
		}
	}

	start := strings.Index(script, "function supportDiagnosticBody() {")
	end := strings.Index(script[start:], "function supportCopyText() {")
	if start < 0 || end < 0 {
		t.Fatal("app.js has no support diagnostic template")
	}
	template := script[start : start+end]
	for _, forbidden := range []string{
		"state.me.username", "companyName", "helpEmail", "connection",
		"chain.problem", "last_error", "auditForwarding",
	} {
		if strings.Contains(template, forbidden) {
			t.Errorf("the support template includes non-allowed data: %s", forbidden)
		}
	}
	supportStart := strings.Index(script, "const SUPPORT_EMAIL")
	supportEnd := strings.Index(script[supportStart:], "let lockTimer")
	if supportStart < 0 || supportEnd < 0 {
		t.Fatal("app.js has no support helper block")
	}
	supportCode := script[supportStart : supportStart+supportEnd]
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML"} {
		if strings.Contains(supportCode, forbidden) {
			t.Errorf("the support code uses %s", forbidden)
		}
	}

	for _, want := range []string{
		`.support-dialog {`,
		`max-height: calc(100vh - 48px);`,
		`max-height: calc(100dvh - 48px);`,
		`display: flex;`,
		`flex-direction: column;`,
		`overflow: hidden;`,
		`.support-dialog[open]`,
		`.support-dialog-header`,
		`.support-close`,
		`.support-dialog-body`,
		`flex: 1 1 auto;`,
		`min-height: 0;`,
		`overflow-y: auto;`,
		`.support-dialog-footer`,
		`.support-dialog :where(button, a, textarea, [tabindex]):focus-visible`,
		`outline: 2px solid var(--focus-ring);`,
		`.support-note`,
		`.support-preview`,
		`.footer-link`,
	} {
		if !strings.Contains(style, want) {
			t.Errorf("style.css is missing %s", want)
		}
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
