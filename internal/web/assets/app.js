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

"use strict";

const EXAMPLE = [
  "// Collect the rows you want and hand them to emit().",
  "const rows = db.getCollection(\"orders\")",
  "  .find({ status: \"paid\" }, { _id: 0, customer: 1, total: 1, created_at: 1 })",
  "  .limit(1000)",
  "  .toArray();",
  "",
  "emit(rows);",
  "",
  "// Nested fields become columns like customer.name,",
  "// and emitRow(doc) works inside a forEach() loop."
].join("\n");

const VIEWS = ["export", "dashboard", "sources", "history", "users", "activity", "settings", "profile"];

// booted turns true once the first state has been drawn, so a visit to the
// Activity page does not read the log a second time on the way in.
let booted = false;
// A reload or a pasted link keeps the section that was open.
const WANTED_VIEW = window.location.hash.replace("#", "");

const state = {
  connections: [],
  scripts: [],
  runs: [],
  schedules: [],
  dashboardJobs: [],
  dashboardStats: null,
  dashboardSchedules: [],
  users: [],
  groups: [],
  version: "",
  platform: "",
  settings: {
    idleMinutes: 5, keepDays: 30, keepRuns: 25, previewRows: 200,
    signinAttempts: 10, signinLockMinutes: 15, auditDays: 30, maxRows: 1000000,
    timeoutSeconds: 300,
    maxWorkers: 1, queueLimit: 4, maxQueueWaitSeconds: 60, maxPerUser: 1,
    companyName: "", helpEmail: "", disableExternalLinks: false
  },
  audit: [],
  diagnosticsCheckedAt: "",
  view: VIEWS.includes(WANTED_VIEW) ? WANTED_VIEW : "export",
  me: { username: "", role: "user", groups: [], isAdmin: false, createdAt: "" },
  mustChange: false
};
const editing = { connectionId: "", scriptId: "", username: "", group: "" };

const byId = (id) => document.getElementById(id);

const SUPPORT_EMAIL = "ahmedhabeeb556@gmail.com";
const SUPPORT_SUBJECT = "[MongoScoop Support]";
let supportReturnFocus = null;
let supportPointerDownTarget = null;

function supportOneLine(value, max) {
  return String(value || "")
    .replace(/[\r\n\u0000-\u001f\u007f]+/g, " ")
    .trim()
    .slice(0, max) || "unknown";
}

function supportChainStatus() {
  if (!state.me.isAdmin) return "not available (administrator only)";
  if (!state.auditChain) return "not checked";
  return state.auditChain.ok ? "verified" : "failed";
}

function supportDiagnosticBody() {
  const version = state.version ? "v" + supportOneLine(state.version, 32) : "unknown";
  return [
    "Hello Mongo Scoop support,",
    "",
    "I need help with Mongo Scoop.",
    "",
    "App version: " + version,
    "Server OS/arch: " + supportOneLine(state.platform, 40),
    "Audit chain status: " + supportOneLine(supportChainStatus(), 64),
    "",
    "What I tried:",
    "",
    "What happened:",
    ""
  ].join("\n");
}

function supportCopyText() {
  return [
    "To: " + SUPPORT_EMAIL,
    "Subject: " + SUPPORT_SUBJECT,
    "",
    supportDiagnosticBody()
  ].join("\n");
}

function supportMailtoHref() {
  const subject = encodeURIComponent(supportOneLine(SUPPORT_SUBJECT, 120));
  const body = encodeURIComponent(
    supportDiagnosticBody()
      .replace(/\r\n?/g, "\n")
      .replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g, "")
  );
  return "mailto:" + SUPPORT_EMAIL + "?subject=" + subject + "&body=" + body;
}

function renderSupport() {
  const disabled = Boolean(state.settings.disableExternalLinks);
  const entry = byId("support-entry");
  if (entry) entry.classList.toggle("hidden", disabled);
  const link = byId("support-mailto");
  const preview = byId("support-preview");
  if (disabled) {
    if (link) {
      link.removeAttribute("href");
      link.hidden = true;
      link.classList.add("hidden");
    }
    const dialog = byId("support-dialog");
    if (dialog && dialog.hasAttribute("open")) closeSupport();
    return;
  }
  if (preview) preview.value = supportCopyText();
  if (link) {
    link.href = supportMailtoHref();
    link.hidden = false;
    link.classList.remove("hidden");
  }
}

function supportFocusableItems(dialog) {
  const selector = 'a[href], button:not([disabled]), textarea:not([disabled]), input:not([disabled]), select:not([disabled]), [tabindex]:not([tabindex="-1"])';
  return Array.from(dialog.querySelectorAll(selector)).filter((item) =>
    !item.hidden && !item.classList.contains("hidden") && item.getClientRects().length > 0
  );
}

function restoreSupportFocus() {
  const target = supportReturnFocus;
  supportReturnFocus = null;
  if (target && target.isConnected && typeof target.focus === "function") target.focus();
}

function closeSupport() {
  const dialog = byId("support-dialog");
  if (!dialog || !dialog.hasAttribute("open")) return;
  if (typeof dialog.close === "function") dialog.close();
  else {
    dialog.removeAttribute("open");
    restoreSupportFocus();
  }
}

function openSupport() {
  renderSupport();
  if (state.settings.disableExternalLinks) return;
  const dialog = byId("support-dialog");
  if (!dialog || dialog.hasAttribute("open")) return;
  const active = document.activeElement;
  supportReturnFocus = active && typeof active.focus === "function" ? active : null;
  supportPointerDownTarget = null;
  const body = byId("support-dialog-body");
  if (body) body.scrollTop = 0;
  const status = byId("support-status");
  if (status) status.textContent = "";
  if (typeof dialog.showModal === "function") dialog.showModal();
  else dialog.setAttribute("open", "");
  const close = byId("support-close");
  if (close) close.focus();
}

// A timed lock opens by itself on the server. The page must learn of it
// without a reload: the tag and the Unlock now button would otherwise stay
// until the page is reloaded. armLockRefresh takes the exact lock times
// from the page data, waits a breath past the soonest one, then reads the
// state again and redraws the user rows only. Only the rows are redrawn, so
// a form being filled in or a script being typed is never lost. With no lock
// on the page it does nothing.
let lockTimer = null;

function armLockRefresh() {
  if (lockTimer) {
    clearTimeout(lockTimer);
    lockTimer = null;
  }
  if (!state.me.isAdmin || state.view !== "users") return;
  const now = Date.now();
  let soonest = Infinity;
  for (const user of state.users || []) {
    if (!user.locked) continue;
    const at = Date.parse(user.locked_until || "");
    if (Number.isFinite(at) && at < soonest) soonest = at;
  }
  if (!Number.isFinite(soonest)) return;
  const wait = Math.max(1000, soonest - now + 1000);
  lockTimer = setTimeout(() => {
    lockTimer = null;
    refreshLockRows();
  }, wait);
}

async function refreshLockRows() {
  try {
    const data = await api("/api/state");
    if (Array.isArray(data.users)) state.users = data.users;
    renderUsers();
    armLockRefresh();
  } catch (error) {
    // A failed read changes nothing on the page; the next lock time arms
    // again from the rows that are still there.
    armLockRefresh();
  }
}

function setStatus(node, text, kind) {
  node.textContent = text || "";
  node.className = "status" + (kind ? " " + kind : "");
}

// Show a friendly title and remedy in the status line, and keep the raw
// error in the collapsed Technical details block.
function showHelpAnswer(statusNode, detailsNode, errorNode, answer, fallback) {
  const raw = answer && answer.error ? String(answer.error) : "";
  const title = answer && answer.error_title ? String(answer.error_title) : "";
  const remedy = answer && answer.remedy ? String(answer.remedy) : "";
  if (title || remedy) {
    setStatus(statusNode, [title, remedy].filter(Boolean).join(" — "), "bad");
  } else {
    setStatus(statusNode, raw || fallback || "The request failed.", "bad");
  }
  if (raw) {
    errorNode.textContent = raw;
    detailsNode.classList.remove("hidden");
  } else {
    errorNode.textContent = "";
    detailsNode.classList.add("hidden");
  }
}

function clearHelpDetails(detailsNode, errorNode) {
  errorNode.textContent = "";
  detailsNode.classList.add("hidden");
}

const connectionFields = {
  name: "conn-name", host: "conn-host", port: "conn-port",
  database: "conn-db", auth_database: "conn-authdb", username: "conn-user",
  password: "conn-pass", options: "conn-options", uri: "conn-uri",
  ssh_host: "conn-ssh-host", ssh_port: "conn-ssh-port", ssh_user: "conn-ssh-user",
  ssh_auth: "conn-ssh-auth", ssh_password: "conn-ssh-password",
  ssh_key_path: "conn-ssh-key-path", ssh_passphrase: "conn-ssh-passphrase",
  ssh_known_hosts: "conn-ssh-known-hosts", ssh_fingerprint: "conn-ssh-fingerprint"
};

function focusConnectionField(field) {
  const id = connectionFields[field];
  if (!id) return;
  const node = byId(id);
  if (!node || node.offsetParent === null) return;
  node.focus();
  if (typeof node.scrollIntoView === "function") {
    node.scrollIntoView({ block: "center", behavior: "smooth" });
  }
}

function setBusy(busy) {
  byId("busy").classList.toggle("hidden", !busy);
  byId("run").disabled = busy;
  // The file type is fixed for the run in flight, so lock it until the run
  // ends or is cancelled.
  byId("run-format").disabled = busy;
  // A run in flight locks the whole schedule row too, so a run and a schedule
  // cannot start at the same time.
  byId("run-schedule").disabled = busy;
  byId("run-schedule-at").disabled = busy;
  byId("run-schedule-repeat").disabled = busy;
}

function option(value, label) {
  const node = document.createElement("option");
  node.value = value;
  node.textContent = label;
  return node;
}

// --- searchable dropdowns ----------------------------------------------
// A native select cannot be filtered by typing anywhere in a name. The helper
// below keeps the select (so the old code keeps reading .value and listening
// for change), hides it, and puts a search box over it. Typing filters the
// options by any part of the name (contains), not only the first letter.

function refreshSearchable(select) {
  if (!select || select.dataset.searchable !== "1") return;
  const wrap = select.closest(".searchable");
  if (!wrap) return;
  const input = wrap.querySelector(".searchable-input");
  if (!input) return;
  const chosen = select.options[select.selectedIndex];
  const label = chosen ? (chosen.textContent || chosen.value) : "";
  input.disabled = select.disabled;
  input.placeholder = select.disabled ? label : (select.dataset.placeholder || "Search…");
  if (document.activeElement !== input) input.value = label;
}

function upgradeSearchable(select, placeholder) {
  if (!select || select.dataset.searchable === "1" || !select.parentNode) return;
  select.dataset.searchable = "1";
  if (placeholder) select.dataset.placeholder = placeholder;
  const wrap = document.createElement("div");
  wrap.className = "searchable" + (select.classList.contains("grow") ? " grow" : "");
  select.parentNode.insertBefore(wrap, select);
  select.classList.add("searchable-native");

  const input = document.createElement("input");
  input.type = "search";
  input.className = "searchable-input";
  input.autocomplete = "off";
  input.spellcheck = false;
  const aria = select.getAttribute("aria-label");
  if (aria) input.setAttribute("aria-label", aria);

  const list = document.createElement("div");
  list.className = "searchable-list hidden";
  list.setAttribute("role", "listbox");
  wrap.append(select, input, list);

  let active = -1;
  const labelNow = () => {
    const chosen = select.options[select.selectedIndex];
    return chosen ? (chosen.textContent || chosen.value) : "";
  };
  const close = () => {
    list.classList.add("hidden");
    list.replaceChildren();
    active = -1;
  };
  const choose = (value) => {
    select.value = value;
    input.value = labelNow();
    close();
    select.dispatchEvent(new Event("change", { bubbles: true }));
  };
  const paint = (needle) => {
    const all = [...select.options].map((opt, index) => ({
      index,
      value: opt.value,
      label: opt.textContent || opt.value
    }));
    const text = needle.trim().toLowerCase();
    const shown = text === "" ? all : all.filter((item) => item.label.toLowerCase().includes(text));
    list.replaceChildren();
    if (!shown.length) {
      const empty = document.createElement("div");
      empty.className = "searchable-empty";
      empty.textContent = "No match";
      list.append(empty);
    }
    for (const item of shown) {
      const row = document.createElement("button");
      row.type = "button";
      row.className = "searchable-option" + (item.index === select.selectedIndex ? " selected" : "");
      row.textContent = item.label;
      row.dataset.value = item.value;
      row.addEventListener("mousedown", (event) => event.preventDefault());
      row.addEventListener("click", () => choose(item.value));
      list.append(row);
    }
    active = -1;
    list.classList.remove("hidden");
  };
  const move = (step) => {
    const items = [...list.querySelectorAll(".searchable-option")];
    if (!items.length) return;
    active = (active + step + items.length) % items.length;
    items.forEach((item, index) => item.classList.toggle("active", index === active));
    items[active].scrollIntoView({ block: "nearest" });
  };

  input.addEventListener("focus", () => {
    if (select.disabled) return;
    input.value = "";
    paint("");
  });
  input.addEventListener("input", () => paint(input.value));
  input.addEventListener("keydown", (event) => {
    if (event.key === "ArrowDown") {
      event.preventDefault();
      if (list.classList.contains("hidden")) paint(input.value);
      move(1);
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      move(-1);
    } else if (event.key === "Enter") {
      event.preventDefault();
      const items = [...list.querySelectorAll(".searchable-option")];
      const pick = items[active >= 0 ? active : 0];
      if (pick) choose(pick.dataset.value);
    } else if (event.key === "Escape") {
      event.preventDefault();
      close();
      input.blur();
    }
  });
  input.addEventListener("blur", () => {
    setTimeout(() => {
      if (!wrap.contains(document.activeElement)) {
        close();
        input.value = labelNow();
      }
    }, 120);
  });
  select.addEventListener("change", () => {
    if (document.activeElement !== input) input.value = labelNow();
  });
  refreshSearchable(select);
}

function formatMs(ms) {
  if (typeof ms !== "number") return "";
  if (ms < 1000) return ms + " ms";
  return (ms / 1000).toFixed(1) + " s";
}

function formatDate(value) {
  const date = new Date(value);
  if (isNaN(date.getTime())) return "";
  return date.toLocaleString();
}

// formatStamp is a date with its time to the minute, for a column that must
// stay one line wide, e.g. 12/9/2026 01:58.
function formatStamp(value) {
  const date = new Date(value);
  if (isNaN(date.getTime())) return "";
  const day = date.toLocaleDateString();
  const time = date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  return day + " " + time;
}

// A short relative time for backup metadata: "2 hours ago", "3 days ago".
function relativeFromNow(value) {
  const date = new Date(value);
  if (isNaN(date.getTime())) return "";
  const seconds = Math.round((Date.now() - date.getTime()) / 1000);
  if (seconds < 45) return "just now";
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return minutes === 1 ? "1 minute ago" : minutes + " minutes ago";
  const hours = Math.round(minutes / 60);
  if (hours < 24) return hours === 1 ? "1 hour ago" : hours + " hours ago";
  const days = Math.round(hours / 24);
  if (days < 30) return days === 1 ? "1 day ago" : days + " days ago";
  const months = Math.round(days / 30);
  if (months < 12) return months === 1 ? "1 month ago" : months + " months ago";
  const years = Math.round(months / 12);
  return years === 1 ? "1 year ago" : years + " years ago";
}

async function api(path, body) {
  const options = body === undefined
    ? { method: "GET" }
    : { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) };
  const response = await fetch(path, options);
  let data = null;
  try {
    data = await response.json();
  } catch (error) {
    data = null;
  }
  if (response.status === 401) {
    window.location.href = "/login";
    throw new Error("sign in first");
  }
  if (!response.ok) {
    const error = new Error((data && data.error) || "request failed: " + response.status);
    error.status = response.status;
    error.data = data || {};
    throw error;
  }
  return data || {};
}

// The page watches its own session, so it leaves for the sign-in page at once
// when another sign-in takes the account over, or when it sat idle too long.
let sessionWatch = null;
let sessionEnded = false;

function watchSession() {
  if (sessionWatch || sessionEnded || !window.EventSource) return;
  const stream = new EventSource("/api/session/watch");
  sessionWatch = stream;
  stream.addEventListener("ended", () => {
    sessionEnded = true;
    stream.close();
    sessionWatch = null;
    window.location.href = "/login";
  });
  stream.addEventListener("again", () => {
    stream.close();
    sessionWatch = null;
    watchSession();
  });
  stream.addEventListener("error", () => {
    stream.close();
    sessionWatch = null;
    if (sessionEnded) return;
    // A dropped channel is not a sign-out: wait, then open it again.
    setTimeout(watchSession, 10000);
  });
}

// The page sends nothing while a person types or reads, so the server cannot
// tell that apart from an idle browser. A person who touched the page tells the
// server so, at most once a minute, and the sign-out waits for a quiet page.
let lastTouch = 0;

// How long to wait between two touches. It is a quarter of the idle setting, so
// four touches fit in one idle window: 1 minute gives a touch every 15 seconds,
// and 10 minutes gives one every 2.5 minutes. No fixed number, so the wait always
// follows the setting. One second is the floor, for the smallest setting.
function touchEvery() {
  const idle = Number(state.settings.idleMinutes) || 0;
  // 0 turns the automatic sign-out off, so there is nothing to keep open.
  if (idle <= 0) return Infinity;
  return Math.max(1000, (idle * 60000) / 4);
}

function touchSession() {
  if (sessionEnded) return;
  const now = Date.now();
  if (now - lastTouch < touchEvery()) return;
  lastTouch = now;
  // A failed touch is not a sign-out; the watch and the next call decide.
  api("/api/session/touch", {}).catch(() => {});
}

for (const kind of ["pointerdown", "keydown", "input", "wheel", "pointermove"]) {
  window.addEventListener(kind, touchSession, { passive: true });
}
// A scroll event does not bubble, so it is caught on the way down. That covers
// the scrolling column of the page, a dragged scroll bar and a touch screen,
// which never sends a wheel event.
window.addEventListener("scroll", touchSession, { passive: true, capture: true });

// The same card asks for the first password and for a later change; only the
// "current password" box differs.
function setPasswordGate(show, forced) {
  byId("password-gate").classList.toggle("hidden", !show);
  if (!show) return;
  byId("password-current-row").classList.toggle("hidden", Boolean(forced));
  byId("password-cancel").classList.toggle("hidden", Boolean(forced));
  byId("password-gate-title").textContent = forced ? "Set a new password" : "Change your password";
  byId("password-gate-hint").textContent = forced
    ? "This account was given a password by an administrator. Choose your own before using the tool."
    : "Pick a new password for " + (state.me.username || "this account") + ".";
  if (forced) {
    byId("password-new").focus();
  } else {
    byId("password-current").focus();
  }
}

// --- views -------------------------------------------------------------

function showView(name) {
  if (!VIEWS.includes(name)) name = "export";
    // Data sources, Users, Activity and Settings are the administrator's: a
  // standard user never sees them, even through a pasted link.
  if ((name === "users" || name === "sources" || name === "settings" || name === "activity" || name === "dashboard") && !state.me.isAdmin) name = "export";
  state.view = name;
  // The log changes while the page is open, so it is read again on a visit.
  if (booted && name === "activity") loadAudit();
  if (booted && name === "dashboard") loadDashboard();
  if (booted) armLockRefresh();

  for (const view of VIEWS) {
    byId("view-" + view).classList.toggle("hidden", view !== name);
  }
  const loading = byId("view-loading");
  if (loading) loading.classList.add("hidden");
  for (const button of document.querySelectorAll(".nav-item")) {
    button.classList.toggle("active", button.dataset.view === name);
  }
  if (window.location.hash !== "#" + name) {
    history.replaceState(null, "", "#" + name);
  }
}

for (const button of document.querySelectorAll(".nav-item")) {
  button.addEventListener("click", () => showView(button.dataset.view));
}

window.addEventListener("hashchange", () => showView(window.location.hash.replace("#", "")));

// --- state -------------------------------------------------------------

async function loadState(connectionId, scriptId) {
  const data = await api("/api/state");
  state.connections = data.connections || [];
  state.scripts = data.scripts || [];
  state.runs = data.runs || [];
  state.schedules = data.schedules || [];
  state.users = data.users || [];
  state.groups = data.groups || [];
  state.version = data.version || "";
  state.platform = data.platform || "";
  state.lastBackup = data.last_backup || "";
  state.backups = Array.isArray(data.backups) ? data.backups : [];
  state.diagnostics = data.diagnostics || null;
  state.diagnosticsCheckedAt = state.diagnostics ? new Date().toISOString() : "";
  state.mustChange = Boolean(data.must_change_password);
  state.settings = {
    idleMinutes: Number.isFinite(data.idle_minutes) ? data.idle_minutes : 5,
    keepDays: Number.isFinite(data.keep_days) ? data.keep_days : 30,
    keepRuns: Number.isFinite(data.keep_runs) ? data.keep_runs : 25,
    previewRows: Number.isFinite(data.preview_rows) ? data.preview_rows : 200,
    signinAttempts: Number.isFinite(data.signin_attempts) ? data.signin_attempts : 10,
    signinLockMinutes: Number.isFinite(data.signin_lock_minutes) && data.signin_lock_minutes > 0 ? data.signin_lock_minutes : 15,
    auditDays: Number.isFinite(data.audit_days) ? data.audit_days : 30,
    maxRows: Number.isFinite(data.max_rows) ? data.max_rows : 1000000,
    auditForwardEnabled: Boolean(data.audit_forward_enabled),
    auditSyslogAddr: data.audit_syslog_addr || "",
    auditSyslogTLS: Boolean(data.audit_syslog_tls),
    auditSyslogCAFile: data.audit_syslog_ca_file || "",
    auditSyslogCertFile: data.audit_syslog_cert_file || "",
    auditSyslogKeyFile: data.audit_syslog_key_file || "",
    auditWebhookURL: data.audit_webhook_url || "",
    auditWebhookSecretSet: Boolean(data.audit_webhook_secret_set),
    auditWebhookAllowHTTP: Boolean(data.audit_webhook_allow_http),
    timeoutSeconds: Number.isFinite(data.timeout_seconds) && data.timeout_seconds > 0 ? data.timeout_seconds : 300,
    maxTimeoutSeconds: Number.isFinite(data.max_timeout_seconds) && data.max_timeout_seconds > 0 ? data.max_timeout_seconds : 3600,
    retryDisabled: Boolean(data.retry_disabled),
    maxWorkers: Number.isFinite(data.max_workers) && data.max_workers > 0 ? data.max_workers : 1,
    queueLimit: Number.isFinite(data.queue_limit) && data.queue_limit > 0 ? data.queue_limit : 4,
    maxQueueWaitSeconds: Number.isFinite(data.max_queue_wait_seconds) ? data.max_queue_wait_seconds : 60,
    maxPerUser: Number.isFinite(data.max_per_user) && data.max_per_user > 0 ? data.max_per_user : 1,
    companyName: data.company_name || "",
    helpEmail: data.help_email || "",
    supportUrl: data.support_url || "",
    disableExternalLinks: Boolean(data.disable_external_links),
    weekStart: ["monday", "sunday", "saturday"].includes(data.week_start) ? data.week_start : "monday"
  };
  applyCompanyName();
  state.me = {
    username: data.username || "",
    role: data.role || "user",
    groups: Array.isArray(data.my_groups) ? data.my_groups : [],
    isAdmin: Boolean(data.is_admin),
    createdAt: data.created_at || ""
  };
  renderSupport();

  byId("version").textContent = state.version ? "v" + state.version : "";

  byId("side-name").textContent = state.me.username;
  byId("side-role").textContent = state.me.isAdmin ? "Administrator" : "Standard user";
  byId("side-role").className = "badge" + (state.me.isAdmin ? " admin" : "");
  // The groups of the account as small tags: they decide what it may reach, and
  // a list of tags stays readable when there is more than one.
  const sideGroups = byId("side-group");
  sideGroups.replaceChildren();
  sideGroups.classList.toggle("hidden", state.me.groups.length === 0);
  for (const group of state.me.groups) {
    const chip = document.createElement("span");
    chip.className = "chip";
    chip.textContent = group;
    chip.title = "group " + group;
    sideGroups.append(chip);
  }

  applyRole();
  fillConnectionSelect(connectionId);
  fillScriptSelect(scriptId);
  renderConnectionGroups(pickedConnectionGroups());
  renderSources();
  renderHistory();
  renderSchedules();
  renderUsers();
  renderGroups();
  renderProfile();
  renderSettings();
  renderLastBackup();
  renderAudit();
  updateTarget();
  const auditReadOnShow = booted && state.view === "activity";
  showView(state.view);
  booted = true;
  if (state.view === "dashboard") loadDashboard();
  armLockRefresh();
  setPasswordGate(state.mustChange, state.mustChange);
  // The audit log is not needed to switch views. Read it in the background,
  // except when showView starts its own read for the Activity page.
  if (!auditReadOnShow) loadAudit();
}

// What the signed-in kind of account may do, applied once to the shell.
function applyRole() {
  const admin = state.me.isAdmin;
  byId("nav-users").classList.toggle("hidden", !admin);
  byId("nav-activity").classList.toggle("hidden", !admin);
  byId("nav-sources").classList.toggle("hidden", !admin);
  byId("nav-dashboard").classList.toggle("hidden", !admin);
  byId("nav-settings").classList.toggle("hidden", !admin);
  byId("source-new").classList.toggle("hidden", !admin);
  byId("sources-hint").textContent = admin
    ? "Every MongoDB the tool may read. Add one, then say who it is for."
    : "The data sources an administrator gave you.";
  if (!admin) closeSourceForm();
}

// --- data sources ------------------------------------------------------

function fillConnectionSelect(wantedId) {
  const select = byId("conn-select");
  select.replaceChildren();
  const admin = state.me.isAdmin;

  if (!state.connections.length) {
    select.append(option("", admin ? "No data source yet — add one" : "No data source yet — ask an administrator"));
    select.disabled = true;
  } else {
    select.disabled = false;
    for (const connection of state.connections) {
      const where = connection.where || connection.host + ":" + connection.port;
      select.append(option(connection.id, connection.name + "  ·  " + where));
    }
  }

  const wanted = wantedId !== undefined
    ? wantedId
    : editing.connectionId || (state.connections[0] ? state.connections[0].id : "");
  editing.connectionId = state.connections.some((c) => c.id === wanted) ? wanted : "";
  select.value = editing.connectionId;
  renderConnectionSummary();
}

function currentConnection() {
  return state.connections.find((c) => c.id === editing.connectionId);
}

function renderConnectionSummary() {
  const connection = currentConnection();
  const node = byId("conn-summary");
  node.replaceChildren();
  if (!connection) {
    node.textContent = state.me.isAdmin
      ? "Nothing to run on yet. Add one under Data sources."
      : "No data source has been given to you yet.";
    byId("conn-note").textContent = "";
    return;
  }
  // Only the connection itself: the database and the login are already in the
  // string, and repeating them here only made the line noisy.
  const code = document.createElement("code");
  code.textContent = connection.display || connection.where || connection.name;
  node.append(code);

  // Nothing to say for a source the administrators keep; naming the group it
  // was given to is the only thing worth a note.
  // A read-only source says so first, then the groups it was given to.
  const note = [];
  if (connection.read_only) note.push("read only");
  if (connection.ssh_enabled && connection.ssh_where) note.push("SSH " + connection.ssh_where);
  note.push(...(connection.groups || []));
  byId("conn-note").textContent = note.join(", ");
}

function sourcesSearchText(connection) {
  const groups = connection.groups || [];
  const access = groups.length ? "shared " + groups.join(" ") : "admin administrators only";
  const mode = connection.read_only ? "read only readonly" : "read write";
  const ssh = connection.ssh_enabled ? "ssh " + (connection.ssh_where || "") : "";
  return [
    connection.name,
    connection.where,
    connection.host,
    connection.port,
    connection.database,
    connection.username,
    access,
    mode,
    ssh
  ].join(" ").toLowerCase();
}

function sourceMatchesFilter(connection, query, filter) {
  const groups = connection.groups || [];
  if (filter === "shared" && !groups.length) return false;
  if (filter === "admin" && groups.length) return false;
  if (filter === "readonly" && !connection.read_only) return false;
  if (filter === "ssh" && !connection.ssh_enabled) return false;
  const terms = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (!terms.length) return true;
  const text = sourcesSearchText(connection);
  return terms.every((term) => text.includes(term));
}

function openSourceActionsMenu(toggle, connection) {
  openRowActionsMenu(toggle, "Actions for " + connection.name, (addItem, addSeparator) => {
    addItem("Edit", {
      title: "Edit " + connection.name,
      run: () => openSourceForm(connection.id)
    });
    addSeparator();
    addItem("Delete", {
      danger: true,
      title: "Delete " + connection.name,
      run: () => deleteConnection(connection)
    });
  });
}

function renderSources() {
  // The tab, the table and the form are the administrator's; a standard user
  // finds the data sources given to them under Profile.
  if (!state.me.isAdmin) return;
  closeRowMenu(false);
  const table = byId("sources-table");
  table.replaceChildren();
  const search = byId("sources-search");
  const filterSelect = byId("sources-filter");
  const query = search ? search.value : "";
  const filter = filterSelect ? filterSelect.value : "all";
  const connections = state.connections.filter((connection) =>
    sourceMatchesFilter(connection, query, filter)
  );
  table.classList.toggle("empty", connections.length === 0);
  const count = byId("sources-count");
  if (count) {
    const total = state.connections.length;
    const noun = total === 1 ? " data source" : " data sources";
    count.textContent = connections.length === total
      ? total + noun
      : connections.length + " of " + total + noun;
  }

  const labels = [
    { label: "Data source", className: "col-source" },
    { label: "Server", className: "col-server" },
    { label: "Database", className: "col-database" },
    { label: "Login", className: "col-login" },
    { label: "Groups", className: "col-groups" },
    { label: "Actions", className: "cell-actions-head" }
  ];
  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const item of labels) {
    const cell = document.createElement("th");
    cell.setAttribute("scope", "col");
    cell.className = item.className;
    cell.textContent = item.label;
    headRow.append(cell);
  }
  head.append(headRow);
  table.append(head);

  const body = document.createElement("tbody");
  if (!connections.length) {
    const row = document.createElement("tr");
    const cell = document.createElement("td");
    cell.colSpan = labels.length;
    cell.textContent = state.connections.length
      ? "No data sources match this search or filter."
      : "No data source yet. Press “New data source”.";
    row.append(cell);
    body.append(row);
  }

  for (const connection of connections) {
    const row = document.createElement("tr");

    const name = document.createElement("td");
    name.className = "cell-ellipsis";
    name.textContent = connection.name;
    name.title = connection.name;
    if (connection.read_only) {
      const badge = document.createElement("span");
      badge.className = "badge";
      badge.textContent = "Read only";
      name.append(" ", badge);
    }
    row.append(name);

    const server = document.createElement("td");
    server.className = "cell-ellipsis";
    const where = connection.where || "—";
    server.textContent = where;
    if (connection.ssh_enabled && connection.ssh_where) {
      const badge = document.createElement("span");
      badge.className = "badge";
      badge.textContent = "SSH " + connection.ssh_where;
      server.append(" ", badge);
      server.title = where + " · SSH " + connection.ssh_where;
    } else {
      server.title = where;
    }
    row.append(server);

    const database = document.createElement("td");
    database.className = "cell-ellipsis";
    database.textContent = connection.database || "—";
    database.title = database.textContent;
    row.append(database);

    const login = document.createElement("td");
    login.className = "cell-ellipsis";
    login.textContent = connection.username || "—";
    login.title = login.textContent;
    row.append(login);

    // The groups of a source are changed in its form, where several can be
    // ticked; the row just says who has it.
    const groups = document.createElement("td");
    const names = connection.groups || [];
    groups.className = "cell-ellipsis cell-groups";
    groups.textContent = names.length ? names.join(", ") : "admin";
    groups.title = groups.textContent;
    row.append(groups);

    const action = document.createElement("td");
    action.className = "cell-actions";
    const toggle = rowMenuToggle("Actions for " + connection.name, (button) =>
      openSourceActionsMenu(button, connection)
    );
    action.append(toggle);
    row.append(action);

    body.append(row);
  }
  table.append(body);
}

// One tick box per group, so a data source can be given to more than one.
function renderConnectionGroups(selected) {
  const box = byId("conn-groups");
  const chosen = new Set((selected || []).map((name) => String(name).trim().toLowerCase()));
  const known = new Map();
  for (const name of ["public", ...state.groups, ...(selected || [])]) {
    const clean = (name || "").trim();
    if (clean && !known.has(clean.toLowerCase())) known.set(clean.toLowerCase(), clean);
  }
  box.replaceChildren();
  for (const name of [...known.values()].sort((a, b) => a.localeCompare(b))) {
    const label = document.createElement("label");
    label.className = "checkbox";
    const input = document.createElement("input");
    input.type = "checkbox";
    input.value = name;
    input.checked = chosen.has(name.toLowerCase());
    label.append(input, document.createTextNode(name));
    box.append(label);
  }
  applyPickFilter("conn-groups");
}

// The groups the form will save: every box that is ticked.
function pickedConnectionGroups() {
  return [...byId("conn-groups").querySelectorAll("input:checked")].map((input) => input.value);
}

// Connection mode: the field grid, or one pasted connection string.
function connectionMode() {
  const checked = document.querySelector('input[name="conn-mode"]:checked');
  return checked && checked.value === "uri" ? "uri" : "fields";
}

function setConnectionMode(mode) {
  const isURI = mode === "uri";
  for (const radio of document.querySelectorAll('input[name="conn-mode"]')) {
    radio.checked = radio.value === (isURI ? "uri" : "fields");
  }
  byId("conn-fields").classList.toggle("hidden", isURI);
  byId("conn-uri-fields").classList.toggle("hidden", !isURI);
}

// The switch only changes which view of the same source is on screen; the
// saved values stay put, so going back and forth never empties the form.
function changeConnectionMode(mode) {
  setConnectionMode(mode);
  const saved = currentConnection();
  const hint = byId("conn-mode-hint");
  if (!saved) {
    hint.classList.add("hidden");
    hint.textContent = "";
    return;
  }
  const savedMode = saved.uri_set ? "uri" : "fields";
  const kind = saved.uri_set ? "a connection string" : "host, port and login";
  hint.textContent = mode === savedMode
    ? ""
    : "This data source is saved as " + kind + ". Saving keeps that; press New data source for another kind.";
  hint.classList.toggle("hidden", mode === savedMode);
}

// The saved string comes back with its password masked, so it is parsed to
// show the same server, database and login in the field view.
function parseConnectionString(text) {
  if (!text) return null;
  const match = /^mongodb(?:\+srv)?:\/\/(?:([^:@/]+)(?::[^@/]*)?@)?([^/?]+)(?:\/([^?]*))?(?:\?(.*))?$/i.exec(text.trim());
  if (!match) return null;
  const username = match[1] || "";
  const hostPort = match[2] || "";
  const database = match[3] || "";
  const options = match[4] || "";

  let host = hostPort;
  let port = "";
  const colon = hostPort.lastIndexOf(":");
  if (colon > 0 && !hostPort.slice(colon + 1).includes(",")) {
    host = hostPort.slice(0, colon);
    port = hostPort.slice(colon + 1);
  }

  let authDatabase = "";
  for (const part of options.split("&")) {
    const pair = part.split("=");
    if (/^authsource$/i.test((pair[0] || "").trim())) {
      authDatabase = decodeURIComponent(pair[1] || "");
    }
  }
  return {
    host,
    port,
    database: decodeURIComponent(database),
    username: decodeURIComponent(username),
    auth_database: authDatabase,
    options
  };
}

function openSourceForm(id) {
  if (!state.me.isAdmin) return;
  const connection = state.connections.find((c) => c.id === id);
  editing.connectionId = connection ? connection.id : "";

  // A source saved as one connection string has no separate host fields, so
  // the masked string is parsed to fill the field view with what it holds.
  const parsed = connection && connection.uri_set ? parseConnectionString(connection.display) : null;
  const values = parsed || connection;

  byId("source-form-title").textContent = connection ? "Edit “" + connection.name + "”" : "New data source";
  byId("conn-name").value = connection ? connection.name : "";
  byId("conn-host").value = values && values.host ? values.host : (connection ? "" : "localhost");
  byId("conn-port").value = values && values.port ? values.port : (connection ? "" : "27017");
  byId("conn-db").value = values ? values.database || "" : "";
  byId("conn-authdb").value = values ? values.auth_database || "" : "admin";
  byId("conn-user").value = values ? values.username || "" : "";
  byId("conn-pass").value = "";
  byId("conn-pass").placeholder = connection && connection.has_password
    ? "saved — leave empty to keep it"
    : "password";
  byId("conn-options").value = values ? values.options || "" : "";
  // Read only is enforced by policy: the form shows a status flag, not a
  // checkbox. The server also forces it on a save.
  byId("conn-retry-disabled").checked = Boolean(connection && connection.retry_disabled);

  // The saved connection string comes back with its password masked, so both
  // views show what is stored instead of an empty box.
  const uriSaved = Boolean(connection && connection.uri_set);
  const display = connection && connection.display ? connection.display : "";
  byId("conn-uri").value = display;
  byId("conn-uri").placeholder = connection
    ? "saved — edit the line to replace it"
    : "mongodb://user:pass@host:27017/sales?authSource=admin";

  // The SSH jump host is optional. Saved secrets never come back; an empty
  // password or passphrase box keeps what the server has.
  byId("conn-ssh-host").value = connection ? connection.ssh_host || "" : "";
  byId("conn-ssh-port").value = connection && connection.ssh_port ? connection.ssh_port : "22";
  byId("conn-ssh-user").value = connection ? connection.ssh_user || "" : "";
  byId("conn-ssh-auth").value = connection && connection.ssh_auth ? connection.ssh_auth : "key";
  byId("conn-ssh-key-path").value = connection ? connection.ssh_key_path || "" : "";
  byId("conn-ssh-known-hosts").value = connection ? connection.ssh_known_hosts || "" : "";
  byId("conn-ssh-fingerprint").value = connection ? connection.ssh_fingerprint || "" : "";
  byId("conn-ssh-password").value = "";
  byId("conn-ssh-password").placeholder = connection && connection.ssh_password_set
    ? "saved — leave empty to keep it"
    : "SSH password";
  byId("conn-ssh-passphrase").value = "";
  byId("conn-ssh-passphrase").placeholder = connection && connection.ssh_passphrase_set
    ? "saved — leave empty to keep it"
    : "optional";
  byId("conn-ssh").open = Boolean(connection && connection.ssh_enabled);

  // A group with no account left in it is still shown, so saving an edit cannot
  // silently unassign a data source. A new source starts with public ticked, the
  // same way a new account starts in public.
  renderConnectionGroups(connection ? connection.groups || [] : ["public"]);

  setConnectionMode(uriSaved ? "uri" : "fields");
  byId("conn-mode-hint").classList.add("hidden");
  byId("conn-mode-hint").textContent = "";
  byId("db-list").classList.add("hidden");
  byId("db-list").replaceChildren();
  setStatus(byId("source-status"), "");
  clearHelpDetails(byId("source-error-details"), byId("source-error"));
  byId("source-form-card").classList.remove("hidden");
  byId("conn-name").focus();
  byId("source-form-card").scrollIntoView({ behavior: "smooth", block: "nearest" });
}

function closeSourceForm() {
  byId("source-form-card").classList.add("hidden");
  clearHelpDetails(byId("source-error-details"), byId("source-error"));
  editing.connectionId = "";
}

function sourcePayload() {
  const saved = currentConnection();
  const uriField = byId("conn-uri").value.trim();
  // A masked string that was not edited is not a connection string: send
  // nothing and let the server keep the saved one.
  const unchanged = saved && saved.display && uriField === saved.display;
  // The two views are one source, so Save keeps the kind it was saved as.
  const mode = saved ? (saved.uri_set ? "uri" : "fields") : connectionMode();
  return {
    id: editing.connectionId,
    name: byId("conn-name").value.trim(),
    host: byId("conn-host").value.trim(),
    port: byId("conn-port").value.trim(),
    database: byId("conn-db").value.trim(),
    auth_database: byId("conn-authdb").value.trim(),
    username: byId("conn-user").value.trim(),
    password: byId("conn-pass").value,
    options: byId("conn-options").value.trim(),
    uri: unchanged || mode === "fields" ? "" : uriField,
    mode,
    groups: pickedConnectionGroups(),
    read_only: true,
    retry_disabled: byId("conn-retry-disabled").checked,
    ssh_host: byId("conn-ssh-host").value.trim(),
    ssh_port: byId("conn-ssh-port").value.trim(),
    ssh_user: byId("conn-ssh-user").value.trim(),
    ssh_auth: byId("conn-ssh-auth").value,
    ssh_password: byId("conn-ssh-password").value,
    ssh_key_path: byId("conn-ssh-key-path").value.trim(),
    ssh_passphrase: byId("conn-ssh-passphrase").value,
    ssh_known_hosts: byId("conn-ssh-known-hosts").value.trim(),
    ssh_fingerprint: byId("conn-ssh-fingerprint").value.trim(),
  };
}

// --- scripts and the run target ---------------------------------------

function fillScriptSelect(wantedId) {
  const select = byId("script-select");
  select.replaceChildren();
  select.append(option("", "— new script —"));
  for (const script of state.scripts) {
    select.append(option(script.id, script.name + (script.editable ? "" : "  ·  read only")));
  }
  const wanted = wantedId !== undefined ? wantedId : editing.scriptId;
  if (wanted && state.scripts.some((s) => s.id === wanted)) {
    editing.scriptId = wanted;
    select.value = wanted;
    fillScript(wanted);
  } else {
    editing.scriptId = "";
    select.value = "";
    if (wantedId !== undefined) {
      fillScript("");
    }
  }
  syncScriptShare();
}

function currentScript() {
  return state.scripts.find((s) => s.id === editing.scriptId);
}

// The built-in public group is every account, so a share to it says the same as
// Public. It gets no line of its own in a share menu.
function shareGroups(groups) {
  return (groups || []).filter((group) => String(group).toLowerCase() !== "public");
}

// A share to the public group is a plain Public share.
function shareValue(visibility, group) {
  if (visibility === "group" && group) {
    return String(group).toLowerCase() === "public" ? "public" : "group:" + group;
  }
  return visibility || "private";
}

// A script is private until its owner opens it to their group or to everyone.
function syncScriptShare() {
  const script = currentScript();
  const select = byId("script-share");
  select.replaceChildren();
  // Private, one choice per group the account is in, then public. An account
  // can be in several groups, so the menu names the one the share goes to.
  select.append(option("private", "Private"));
  for (const group of shareGroups(state.me.groups)) {
    select.append(option("group:" + group, "Group — " + group));
  }
  select.append(option("public", "Public"));

  const editable = Boolean(script && script.editable);
  const current = !script ? "private" : shareValue(script.visibility, script.group);
  if (![...select.options].some((opt) => opt.value === current)) {
    select.append(option(current, "Shared with " + (script.group || "a group you are not in")));
  }
  select.value = current;
  select.disabled = !editable;
  byId("script-save").disabled = Boolean(script) && !editable;
  byId("script-delete").disabled = Boolean(script) && !editable;
  byId("script-code").readOnly = Boolean(script) && !editable;
  byId("script-note").textContent = !script
    ? "Save the script first, then choose who can use it."
    : editable
      ? scriptNote(script)
      : "saved by " + (script.owner || "another account") + " — you can run it, not change it";
}

// What the three choices mean for this script, spelled out under the menu.
function scriptNote(script) {
  const group = script.group || state.me.groups[0] || "";
  const who = script.visibility === "group"
    ? "your group " + (group || "(none set)")
    : script.visibility === "public"
      ? "anyone signed in"
      : "only you";
  const saved = script.owner ? "saved by " + script.owner : "from an earlier version";
  return saved + " · can be used by " + who;
}

function fillScript(id) {
  const script = state.scripts.find((s) => s.id === id);
  byId("script-name").value = script ? script.name : "";
  byId("script-code").value = script ? script.code : (state.scripts.length ? "" : EXAMPLE);
}

function updateTarget() {
  const connection = currentConnection();
  const node = byId("run-target");
  const name = byId("script-name").value.trim();
  node.replaceChildren();

  const script = document.createElement("span");
  script.className = "script-name";
  script.textContent = name || "unsaved script";
  node.append(script);
  if (!connection) return;

  const target = document.createElement("span");
  target.className = "target";

  const dot = document.createElement("span");
  dot.className = "live-dot";
  dot.setAttribute("aria-hidden", "true");
  dot.title = "live connection";
  target.append(dot);

  const label = document.createElement("span");
  label.textContent = connection.name + (connection.read_only ? " (read only)" : "");
  target.append(label);

  node.append(target);
}

// --- history -----------------------------------------------------------

function canManage(run) {
  return state.me.isAdmin || (run.owner && run.owner === state.me.username);
}

// The groups the run's owner is in: mine, or the owner's when I am an
// administrator looking at someone else's run.
function groupsOf(run) {
  if (!run.owner || run.owner === state.me.username) return state.me.groups;
  const owner = state.users.find((u) => u.username === run.owner);
  return owner && owner.groups ? owner.groups : [];
}

let columnsEditor = null;
let runResult = null;

function columnLayoutOf(run) {
  return run && Array.isArray(run.column_layout) ? run.column_layout : [];
}

const DOWNLOAD_ARROW_SVG =
  '<svg class="download-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
  '<path d="M12 3v12" />' +
  '<path d="m7 10 5 5 5-5" />' +
  '<path d="M5 21h14" />' +
  '</svg>';
const FILE_SPREADSHEET_SVG =
  '<svg class="file-type-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
  '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z" />' +
  '<path d="M14 2v4a2 2 0 0 0 2 2h4" />' +
  '<path d="M8 13h2" />' +
  '<path d="M14 13h2" />' +
  '<path d="M8 17h2" />' +
  '<path d="M14 17h2" />' +
  '</svg>';
const FILE_TEXT_SVG =
  '<svg class="file-type-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
  '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z" />' +
  '<path d="M14 2v4a2 2 0 0 0 2 2h4" />' +
  '<path d="M10 9H8" />' +
  '<path d="M16 13H8" />' +
  '<path d="M16 17H8" />' +
  '</svg>';

// fileDownloadControl combines the file type and the download action in one
// quiet control. The whole pill is the link, so there are no nested buttons.
function fileDownloadControl(run) {
  const excel = Boolean(run.excel);
  const format = excel ? "Excel" : "CSV";
  const link = document.createElement("a");
  link.href = "/api/runs/" + encodeURIComponent(run.id) + "/csv";
  link.className = "file-download " + (excel ? "file-download--excel" : "file-download--csv");
  link.setAttribute("download", "");
  link.setAttribute("aria-label", "Download " + format + " file");
  link.title = excel
    ? "Download Excel file — every value keeps its type"
    : "Download CSV file — from an older run";

  const typeIcon = document.createElement("span");
  typeIcon.className = "file-type-icon-wrap";
  typeIcon.setAttribute("aria-hidden", "true");
  typeIcon.innerHTML = excel ? FILE_SPREADSHEET_SVG : FILE_TEXT_SVG;

  const label = document.createElement("span");
  label.className = "file-download-label";
  label.textContent = format;

  const arrow = document.createElement("span");
  arrow.className = "file-download-action";
  arrow.setAttribute("aria-hidden", "true");
  arrow.innerHTML = DOWNLOAD_ARROW_SVG;

  const spinner = document.createElement("span");
  spinner.className = "file-download-spinner";
  spinner.setAttribute("aria-hidden", "true");

  link.append(typeIcon, label, arrow, spinner);
  link.addEventListener("click", () => {
    if (link.classList.contains("is-loading")) return;
    link.classList.add("is-loading");
    link.setAttribute("aria-busy", "true");
    window.setTimeout(() => {
      link.classList.remove("is-loading");
      link.removeAttribute("aria-busy");
    }, 1200);
  });
  return link;
}

function openColumnsEditor(run, result) {
  const layout = columnLayoutOf(run);
  if (!layout.length) return;
  const available = Array.isArray(run.available_columns) && run.available_columns.length
    ? run.available_columns
    : layout.map((column) => column.source);
  const included = new Set(layout.map((column) => column.source));
  const columns = layout.map((column) => ({ source: column.source, name: column.name, include: true }));
  for (const source of available) {
    if (!included.has(source)) columns.push({ source, name: source, include: false });
  }
  columnsEditor = { run, result, columns };
  setStatus(byId("columns-status"), "");
  byId("columns-save").disabled = false;
  renderColumnsEditor();
  const dialog = byId("columns-dialog");
  if (typeof dialog.showModal === "function") {
    if (!dialog.open) dialog.showModal();
  } else {
    dialog.setAttribute("open", "");
  }
}

function closeColumnsEditor() {
  const dialog = byId("columns-dialog");
  if (dialog.open && typeof dialog.close === "function") dialog.close();
  else dialog.removeAttribute("open");
  columnsEditor = null;
  byId("columns-table").replaceChildren();
  setStatus(byId("columns-status"), "");
}

function renderColumnsEditor(focus) {
  const editor = columnsEditor;
  if (!editor) return;
  const table = byId("columns-table");
  table.replaceChildren();
  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const label of ["Use", "Header name", "Source column", "Order"]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    headRow.append(cell);
  }
  head.append(headRow);
  table.append(head);

  const body = document.createElement("tbody");
  editor.columns.forEach((column, index) => {
    const row = document.createElement("tr");
    if (!column.include) row.className = "column-off";

    const useCell = document.createElement("td");
    const check = document.createElement("input");
    check.type = "checkbox";
    check.checked = column.include;
    check.setAttribute("aria-label", "Include " + column.source);
    check.addEventListener("change", () => {
      column.include = check.checked;
      row.classList.toggle("column-off", !column.include);
    });
    useCell.append(check);
    row.append(useCell);

    const nameCell = document.createElement("td");
    const name = document.createElement("input");
    name.type = "text";
    name.maxLength = 120;
    name.value = column.name;
    name.placeholder = column.source;
    name.setAttribute("aria-label", "Header name for " + column.source);
    name.addEventListener("input", () => { column.name = name.value; });
    nameCell.append(name);
    row.append(nameCell);

    const sourceCell = document.createElement("td");
    const source = document.createElement("span");
    source.className = "column-source";
    source.textContent = column.source;
    source.title = column.source;
    sourceCell.append(source);
    row.append(sourceCell);

    const orderCell = document.createElement("td");
    const move = document.createElement("div");
    move.className = "column-move";
    const up = document.createElement("button");
    up.type = "button";
    up.className = "mini ghost";
    up.textContent = "↑";
    up.setAttribute("aria-label", "Move " + column.source + " up");
    up.dataset.move = "up";
    up.disabled = index === 0;
    up.addEventListener("click", () => {
      if (index === 0) return;
      [editor.columns[index - 1], editor.columns[index]] = [editor.columns[index], editor.columns[index - 1]];
      renderColumnsEditor({ dir: "up", index: index - 1 });
    });
    const down = document.createElement("button");
    down.type = "button";
    down.className = "mini ghost";
    down.textContent = "↓";
    down.setAttribute("aria-label", "Move " + column.source + " down");
    down.dataset.move = "down";
    down.disabled = index === editor.columns.length - 1;
    down.addEventListener("click", () => {
      if (index === editor.columns.length - 1) return;
      [editor.columns[index + 1], editor.columns[index]] = [editor.columns[index], editor.columns[index + 1]];
      renderColumnsEditor({ dir: "down", index: index + 1 });
    });
    move.append(up, down);
    orderCell.append(move);
    row.append(orderCell);
    body.append(row);
  });
  table.append(body);

  if (focus) {
    const buttons = table.querySelectorAll('button[data-move="' + focus.dir + '"]');
    const target = buttons[focus.index];
    if (target && !target.disabled) target.focus();
  }
}

async function saveColumnsEditor() {
  if (!columnsEditor) return;
  const editor = columnsEditor;
  const status = byId("columns-status");
  const included = editor.columns.filter((column) => column.include);
  if (!included.length) {
    setStatus(status, "Keep at least one column.", "bad");
    return;
  }
  const seen = new Set();
  for (const column of included) {
    const name = column.name.trim();
    if (!name) {
      setStatus(status, "Column names cannot be empty.", "bad");
      return;
    }
    if (name.length > 120) {
      setStatus(status, "Column names are at most 120 characters.", "bad");
      return;
    }
    const key = name.toLowerCase();
    if (seen.has(key)) {
      setStatus(status, 'Column names must be unique: "' + name + '" is used more than once.', "bad");
      return;
    }
    seen.add(key);
  }
  const save = byId("columns-save");
  save.disabled = true;
  setStatus(status, "Saving columns…");
  try {
    const answer = await api("/api/runs/columns", {
      id: editor.run.id,
      columns: included.map((column) => ({ source: column.source, name: column.name.trim() }))
    });
    if (answer.run) Object.assign(editor.run, answer.run);
    if (editor.result && editor.result.run) Object.assign(editor.result.run, answer.run || {});
    const result = editor.result;
    closeColumnsEditor();
    try {
      await loadState(editing.connectionId, editing.scriptId);
    } catch (error) {
      // The layout is saved; the next state refresh reads it.
    }
    if (result) {
      renderResult(result);
      setStatus(byId("run-status"), "Columns updated. The download uses the new layout.", "good");
    } else {
      setStatus(byId("history-status"), "Columns updated. The download uses the new layout.", "good");
    }
  } catch (error) {
    setStatus(status, error.message, "bad");
    save.disabled = false;
  }
}

function historySearchText(run) {
  const format = run.excel ? "excel xlsx" : "csv";
  const status = run.status === "failed"
    ? "failed"
    : (run.status === "running" ? "running" : "done finished");
  const visibility = run.visibility === "group"
    ? "group shared " + (run.group || "")
    : (run.visibility === "public" ? "public shared" : "private");
  return [
    run.label,
    run.connection,
    run.owner,
    format,
    status,
    run.failure_reason,
    visibility,
    formatDate(run.started_at)
  ].join(" ").toLowerCase();
}

function historyMatchesFilter(run, query, filter) {
  if (filter === "excel" && !run.excel) return false;
  if (filter === "csv" && run.excel) return false;
  if (filter === "failed" && run.status !== "failed") return false;
  if (filter === "empty" && run.rows) return false;
  if (filter === "shared" && !(run.visibility === "group" || run.visibility === "public")) {
    return false;
  }
  const terms = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (!terms.length) return true;
  const text = historySearchText(run);
  return terms.every((term) => text.includes(term));
}

function openHistoryActionsMenu(toggle, run) {
  const name = run.label || run.connection || "query";
  openRowActionsMenu(toggle, "Actions for " + name, (addItem, addSeparator) => {
    const hasColumns = columnLayoutOf(run).length;
    if (hasColumns) {
      addItem("Choose columns", {
        title: "Choose columns for " + name + " — choose, reorder, or rename the columns of this run",
        run: () => openColumnsEditor(run, null)
      });
    }
    if (canManage(run)) {
      if (hasColumns) addSeparator();
      addItem("Delete", {
        danger: true,
        title: "Delete this run and its file",
        run: () => deleteHistoryRun(run)
      });
    }
  });
}

function renderHistory() {
  closeRowMenu(false);
  const table = byId("history");
  const admin = state.me.isAdmin;
  table.replaceChildren();
  const search = byId("history-search");
  const filterSelect = byId("history-filter");
  const query = search ? search.value : "";
  const filter = filterSelect ? filterSelect.value : "all";
  const runs = state.runs.filter((run) => historyMatchesFilter(run, query, filter));
  table.classList.toggle("empty", runs.length === 0);
  const count = byId("history-count");
  if (count) {
    const total = state.runs.length;
    const noun = total === 1 ? " run" : " runs";
    count.textContent = runs.length === total
      ? total + noun
      : runs.length + " of " + total + noun;
  }
  byId("history-empty").disabled = !state.runs.some((run) => !run.rows && canManage(run));
  byId("history-clear").disabled = !state.runs.some(canManage);

  const labels = [
    { label: "Script", className: "col-script" },
    ...(admin ? [{ label: "Who", className: "col-who" }] : []),
    { label: "When", className: "col-when" },
    { label: "Rows", className: "col-rows" },
    { label: "Columns", className: "col-columns" },
    { label: "Duration", className: "col-duration" },
    { label: "Shared", className: "col-shared" },
    { label: "File", className: "col-file" },
    { label: "Actions", className: "cell-actions-head" }
  ];

  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const item of labels) {
    const cell = document.createElement("th");
    cell.setAttribute("scope", "col");
    cell.className = item.className;
    cell.textContent = item.label;
    headRow.append(cell);
  }
  head.append(headRow);
  table.append(head);

  const body = document.createElement("tbody");
  if (!runs.length) {
    const row = document.createElement("tr");
    const cell = document.createElement("td");
    cell.colSpan = labels.length;
    cell.textContent = state.runs.length
      ? "No runs match this search or filter."
      : "Nothing run yet.";
    row.append(cell);
    body.append(row);
  }
  for (const run of runs) {
    const row = document.createElement("tr");
    const runName = run.label || run.connection || "query";

    const name = document.createElement("td");
    name.className = "cell-ellipsis";
    const nameLine = document.createElement("div");
    nameLine.className = "history-name";
    const nameText = document.createElement("span");
    nameText.className = "history-name-text";
    nameText.textContent = runName;
    nameLine.append(nameText);
    name.title = runName;
    if (run.status === "failed") {
      const badge = document.createElement("span");
      badge.className = "badge warn";
      badge.textContent = "Failed";
      badge.title = "Failed: " + (run.failure_reason || "the run did not finish");
      nameLine.append(badge);
      name.title = runName + " — Failed: " + (run.failure_reason || "the run did not finish");
    }
    name.append(nameLine);
    row.append(name);

    if (admin) {
      const who = document.createElement("td");
      who.className = "cell-ellipsis";
      who.textContent = run.owner || "—";
      who.title = who.textContent;
      row.append(who);
    }

    const when = document.createElement("td");
    when.className = "cell-created nowrap";
    when.textContent = formatDate(run.started_at);
    row.append(when);

    const rows = document.createElement("td");
    rows.className = "cell-count";
    rows.textContent = String(run.rows);
    row.append(rows);

    const cols = document.createElement("td");
    cols.className = "cell-count";
    cols.textContent = Number.isFinite(run.columns) ? String(run.columns) : "—";
    row.append(cols);

    const took = document.createElement("td");
    took.className = "cell-count nowrap";
    took.textContent = Number.isFinite(run.duration_ms) ? formatMs(run.duration_ms) : "—";
    row.append(took);

    row.append(shareCell(run));

    const linkCell = document.createElement("td");
    linkCell.className = "cell-file";
    const fileBox = document.createElement("div");
    fileBox.className = "file-cell";

    // The format and the download action are one compact control. Column and
    // row actions live in the actions menu at the end of the row.
    const link = fileDownloadControl(run);
    fileBox.append(link);
    linkCell.append(fileBox);
    row.append(linkCell);

    const action = document.createElement("td");
    action.className = "cell-actions";
    if (canManage(run)) {
      const toggle = rowMenuToggle("Actions for " + runName, (button) =>
        openHistoryActionsMenu(button, run)
      );
      action.append(toggle);
    }
    row.append(action);

    body.append(row);
  }
  table.append(body);
}

function shareCell(run) {
  const cell = document.createElement("td");
  cell.className = "cell-share";
  if (!canManage(run)) {
    const badge = document.createElement("span");
    badge.className = "badge";
    badge.textContent = run.visibility === "group" ? "group " + (run.group || "") : "public";
    cell.append(badge);
    return cell;
  }

  const select = document.createElement("select");
  select.className = "share-select";
  select.append(option("private", "Private"));
  for (const group of shareGroups(groupsOf(run))) {
    select.append(option("group:" + group, "Group — " + group));
  }
  select.append(option("public", "Public"));
  const current = shareValue(run.visibility, run.group);
  if (![...select.options].some((opt) => opt.value === current)) {
    select.append(option(current, "Shared with " + (run.group || "a group you are not in")));
  }
  select.value = current;
  select.addEventListener("change", () => setShare(run, select.value, select));
  cell.append(select);
  return cell;
}

async function setShare(run, value, select) {
  const status = byId("history-status");
  const share = splitShare(value);
  select.disabled = true;
  try {
    await api("/api/runs/share", { id: run.id, visibility: share.visibility, group: share.group });
    await loadState(editing.connectionId, editing.scriptId);
    const message = share.visibility === "private"
      ? "Only you can see this run now."
      : share.visibility === "group"
        ? "Now for group " + share.group + "."
        : "Now public — anyone signed in can download it.";
    setStatus(status, message, "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
    select.value = shareValue(run.visibility, run.group);
    select.disabled = false;
  }
}

// --- users and groups --------------------------------------------------

// --- row actions menus -------------------------------------------------

// The Users and Groups row actions live in one menu per row. The menu is
// fixed to the page body so the table box cannot clip it, and it closes on
// Escape, a click outside, or a scroll.
let rowMenu = null;
let rowMenuSeq = 0;

function closeRowMenu(restoreFocus) {
  if (!rowMenu) return;
  const { menu, toggle } = rowMenu;
  rowMenu = null;
  menu.remove();
  if (toggle) {
    toggle.setAttribute("aria-expanded", "false");
    toggle.removeAttribute("aria-controls");
    if (restoreFocus && toggle.isConnected) toggle.focus();
  }
}

function positionRowMenu(menu, toggle) {
  const anchor = toggle.getBoundingClientRect();
  const box = menu.getBoundingClientRect();
  const gap = 6;
  const margin = 8;
  let left = anchor.right - box.width;
  left = Math.max(margin, Math.min(left, window.innerWidth - box.width - margin));
  let top = anchor.bottom + gap;
  if (top + box.height > window.innerHeight - margin) top = anchor.top - box.height - gap;
  top = Math.max(margin, Math.min(top, window.innerHeight - box.height - margin));
  menu.style.left = Math.round(left) + "px";
  menu.style.top = Math.round(top) + "px";
}

// rowMenuToggle builds the quiet dots button at the end of a row and wires
// its click and arrow keys to open the row menu.
function rowMenuToggle(label, open) {
  const toggle = document.createElement("button");
  toggle.type = "button";
  toggle.className = "row-menu-toggle";
  toggle.setAttribute("aria-label", label);
  toggle.setAttribute("aria-haspopup", "menu");
  toggle.setAttribute("aria-expanded", "false");
  toggle.title = label;
  const dots = document.createElement("span");
  dots.className = "row-menu-dots";
  dots.setAttribute("aria-hidden", "true");
  dots.innerHTML =
    '<svg viewBox="0 0 24 24" width="16" height="16" fill="currentColor" aria-hidden="true">' +
    '<circle cx="5" cy="12" r="1.7" />' +
    '<circle cx="12" cy="12" r="1.7" />' +
    '<circle cx="19" cy="12" r="1.7" />' +
    "</svg>";
  toggle.append(dots);
  toggle.addEventListener("click", (event) => {
    event.stopPropagation();
    if (rowMenu && rowMenu.toggle === toggle) {
      closeRowMenu(false);
      return;
    }
    open(toggle);
  });
  toggle.addEventListener("keydown", (event) => {
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      open(toggle);
    }
  });
  return toggle;
}

// openRowActionsMenu builds the fixed popover menu and runs build(addItem,
// addSeparator) to fill it, so Users and Groups share the same keyboard and
// close behavior.
function openRowActionsMenu(toggle, label, build) {
  closeRowMenu(false);
  const menu = document.createElement("div");
  menu.className = "row-menu";
  menu.id = "row-menu-" + (++rowMenuSeq);
  menu.setAttribute("role", "menu");
  menu.setAttribute("aria-label", label);

  const addItem = (text, options = {}) => {
    const item = document.createElement("button");
    item.type = "button";
    item.className = "row-menu-item" + (options.danger ? " danger" : "");
    item.setAttribute("role", "menuitem");
    item.textContent = text;
    if (options.title) item.title = options.title;
    if (options.disabled) {
      item.disabled = true;
      item.setAttribute("aria-disabled", "true");
    } else {
      item.addEventListener("click", () => {
        closeRowMenu(true);
        options.run();
      });
    }
    menu.append(item);
  };
  const addSeparator = () => {
    const sep = document.createElement("div");
    sep.className = "row-menu-sep";
    sep.setAttribute("role", "separator");
    menu.append(sep);
  };

  build(addItem, addSeparator);

  document.body.append(menu);
  toggle.setAttribute("aria-controls", menu.id);
  toggle.setAttribute("aria-expanded", "true");
  rowMenu = { menu, toggle };
  positionRowMenu(menu, toggle);
  const items = [...menu.querySelectorAll(".row-menu-item:not(:disabled)")];
  if (items.length) items[0].focus();

  menu.addEventListener("keydown", (event) => {
    const enabled = [...menu.querySelectorAll(".row-menu-item:not(:disabled)")];
    if (!enabled.length) return;
    const index = enabled.indexOf(document.activeElement);
    if (event.key === "ArrowDown") {
      event.preventDefault();
      enabled[(index + 1 + enabled.length) % enabled.length].focus();
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      enabled[(index - 1 + enabled.length) % enabled.length].focus();
    } else if (event.key === "Home") {
      event.preventDefault();
      enabled[0].focus();
    } else if (event.key === "End") {
      event.preventDefault();
      enabled[enabled.length - 1].focus();
    } else if (event.key === "Tab") {
      event.preventDefault();
      closeRowMenu(true);
    }
  });
}

function openUserActionsMenu(toggle, user) {
  const isMe = user.username.toLowerCase() === state.me.username.toLowerCase();
  const inactive = user.active === false;
  const admins = state.users.filter((u) => u.role === "admin");
  const activeAdmins = admins.filter((u) => u.active !== false);
  const lastAdmin = user.role === "admin" && admins.length <= 1;
  const lastActiveAdmin = user.role === "admin" && !inactive && activeAdmins.length <= 1;

  openRowActionsMenu(toggle, "Actions for " + user.username, (addItem, addSeparator) => {
    // The account you are signed in with has no Deactivate or Delete action.
    // The server refuses both; the menu does not offer them.
    if (!isMe) {
      const nextActive = inactive;
      let title = nextActive
        ? "Let " + user.username + " sign in again"
        : "Stop " + user.username + " from signing in, even with the right password";
      let disabled = false;
      if (!nextActive && lastActiveAdmin) {
        disabled = true;
        title = "This is the last administrator who can sign in; make another account an administrator first.";
      }
      addItem(nextActive ? "Activate" : "Deactivate", {
        danger: !nextActive,
        disabled,
        title,
        run: () => setUserActive(user, nextActive, null)
      });
    }

    if (user.locked || user.waits_from) {
      const until = formatStamp(user.locked_until);
      addItem("Unlock now", {
        title: until
          ? "Release this timed lock now, before " + until + ". This also clears this account's tries from the computer wait, so the person can sign in."
          : "Release this lock now. This also clears this account's tries from the computer wait, so the person can sign in.",
        run: () => unlockUser(user)
      });
    }

    addItem("Edit", {
      title: "Edit " + user.username,
      run: () => openUserForm(user)
    });

    if (!isMe) {
      addSeparator();
      let disabled = false;
      let title = "Delete " + user.username;
      if (lastAdmin) {
        disabled = true;
        title = "This is the last administrator account; make another account an administrator first.";
      }
      addItem("Delete", {
        danger: true,
        disabled,
        title,
        run: () => deleteUser(user)
      });
    }
  });
}

document.addEventListener("click", (event) => {
  if (!rowMenu) return;
  if (rowMenu.menu.contains(event.target) || rowMenu.toggle.contains(event.target)) return;
  closeRowMenu(false);
});
document.addEventListener("keydown", (event) => {
  if (event.key === "Escape" && rowMenu) {
    event.preventDefault();
    closeRowMenu(true);
  }
});
window.addEventListener("resize", () => closeRowMenu(false));
document.addEventListener("scroll", (event) => {
  if (rowMenu && !rowMenu.menu.contains(event.target)) closeRowMenu(false);
}, true);

function usersSearchText(user) {
  const role = user.role === "admin" ? "administrator admin" : "standard user";
  const status = user.active === false ? "not active inactive" : "active";
  const lock = user.locked ? "locked timed" : (user.waits_from ? "computer wait" : "");
  const password = user.must_change_password ? "must be changed must change" : "set";
  return [user.username, role, (user.groups || []).join(" "), status, lock, password]
    .join(" ")
    .toLowerCase();
}

function userMatchesFilter(user, query, filter) {
  if (filter === "admins" && user.role !== "admin") return false;
  if (filter === "standard" && user.role === "admin") return false;
  if (filter === "inactive" && user.active !== false) return false;
  if (filter === "locked" && !(user.locked || user.waits_from)) return false;
  if (filter === "must_change" && !user.must_change_password) return false;
  const terms = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (!terms.length) return true;
  const text = usersSearchText(user);
  return terms.every((term) => text.includes(term));
}

function renderUsers() {
  if (!state.me.isAdmin) return;
  closeRowMenu(false);
  const table = byId("users");
  table.replaceChildren();
  const search = byId("users-search");
  const filterSelect = byId("users-filter");
  const query = search ? search.value : "";
  const filter = filterSelect ? filterSelect.value : "all";
  const users = state.users.filter((user) => userMatchesFilter(user, query, filter));
  table.classList.toggle("empty", users.length === 0);
  const count = byId("users-count");
  if (count) {
    const total = state.users.length;
    count.textContent = users.length === total
      ? total + (total === 1 ? " user" : " users")
      : users.length + " of " + total + " users";
  }

  const labels = ["User", "Type", "Group", "Created", "Password", "Status", "Actions"];
  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const label of labels) {
    const cell = document.createElement("th");
    cell.setAttribute("scope", "col");
    cell.textContent = label;
    if (label === "Actions") cell.className = "cell-actions-head";
    headRow.append(cell);
  }
  head.append(headRow);
  table.append(head);

  const body = document.createElement("tbody");
  if (!users.length) {
    const row = document.createElement("tr");
    const cell = document.createElement("td");
    cell.colSpan = labels.length;
    cell.textContent = state.users.length
      ? "No users match this search or filter."
      : "No users yet.";
    row.append(cell);
    body.append(row);
  }
  for (const user of users) {
    const row = document.createElement("tr");

    const name = document.createElement("td");
    name.className = "cell-ellipsis";
    name.textContent = user.username;
    name.title = user.username;
    row.append(name);

    const role = document.createElement("td");
    const roleLabel = document.createElement("span");
    roleLabel.className = "role-label" + (user.role === "admin" ? " admin" : "");
    roleLabel.textContent = user.role === "admin" ? "Administrator" : "Standard user";
    role.append(roleLabel);
    row.append(role);

    const group = document.createElement("td");
    group.className = "cell-ellipsis";
    group.textContent = (user.groups || []).join(", ") || "—";
    group.title = group.textContent;
    row.append(group);

    // When the account was made, so an old account is told from a new one.
    const created = document.createElement("td");
    created.className = "cell-created nowrap";
    created.textContent = formatStamp(user.created_at) || "—";
    row.append(created);

    const password = document.createElement("td");
    password.className = "cell-password";
    if (user.must_change_password) {
      const warning = document.createElement("span");
      warning.className = "badge warn password-warning";
      warning.textContent = "must be changed";
      warning.title = "The user has a temporary password and must choose a new one at the next sign-in.";
      password.append(warning);
    } else {
      const value = document.createElement("span");
      value.className = "plain-value";
      value.textContent = "set";
      password.append(value);
    }
    row.append(password);

    // Two different stops, with two different locks under them:
    // - Not active: an administrator turned the account off.
    // - Locked (timed): too many wrong passwords for the account. It
    //   opens by itself when the tries leave the lock window;
    //   the tag shows the time.
    // - Computer wait: the same tries from one address also put
    //   that computer in its wait. Sign-in asks the computer first, so
    //   Unlock now must clear both locks or the person still cannot sign
    //   in. The tag says so, for an administrator only.
    const inactive = user.active === false;
    const statusCell = document.createElement("td");
    statusCell.className = "cell-status";
    const badges = document.createElement("span");
    badges.className = "status-badges";
    const stateBadge = document.createElement("span");
    stateBadge.className = "badge " + (inactive ? "inactive" : "active");
    // Only a missing active key is treated as active, which is also what the
    // server sends for old rows. Tags stay short and one line high (see
    // style.css): the full time is in the hover text.
    stateBadge.textContent = inactive ? "Not active" : "Active";
    badges.append(stateBadge);
    if (user.locked || user.waits_from) {
      const lockBadge = document.createElement("span");
      lockBadge.className = "badge locked";
      const until = formatStamp(user.locked_until);
      const waits = Boolean(user.waits_from);
      lockBadge.textContent = user.locked ? "Locked (timed)" : "Computer wait";
      lockBadge.title = until
        ? "Too many wrong passwords. This opens by itself at " + until + "; Unlock now releases it at once" +
          (waits ? " and clears this account's tries from the computer wait too" : "") +
          ". Only an administrator can unlock."
        : "Too many wrong passwords. This opens by itself in about " + lockMinutes() + " minutes; Unlock now releases it at once.";
      badges.append(lockBadge);
    }
    statusCell.append(badges);
    row.append(statusCell);

    const action = document.createElement("td");
    action.className = "cell-actions";
    const toggle = rowMenuToggle("Actions for " + user.username, (button) => openUserActionsMenu(button, user));
    action.append(toggle);
    row.append(action);

    body.append(row);
  }
  table.append(body);
}

function groupsSearchText(group) {
  return [group.name, group.members.join(" ")].join(" ").toLowerCase();
}

function openGroupActionsMenu(toggle, group) {
  const isPublic = group.name.toLowerCase() === "public";
  openRowActionsMenu(toggle, "Actions for group " + group.name, (addItem, addSeparator) => {
    addItem("Edit", {
      title: "Rename the group, or change who is in it",
      run: () => openGroupForm(group)
    });
    addSeparator();
    // public is the default group: every account has to be in one, so it stays.
    addItem("Delete", {
      danger: true,
      disabled: isPublic,
      title: isPublic
        ? "public is the default group; every account has to be in one, so it stays."
        : "Delete the group; its accounts join public",
      run: () => deleteGroup(group)
    });
  });
}

function renderGroups() {
  if (!state.me.isAdmin) return;
  closeRowMenu(false);
  const table = byId("groups");
  table.replaceChildren();
  const search = byId("groups-search");
  const filterSelect = byId("groups-filter");
  const query = search ? search.value : "";
  const filter = filterSelect ? filterSelect.value : "all";

  // Every group the server knows: the ones its accounts are in, and the ones a
  // data source was given, so both can be filled or deleted from here.
  const all = new Map();
  for (const known of state.groups) {
    const clean = (known || "").trim();
    if (clean) all.set(clean.toLowerCase(), { name: clean, members: [] });
  }
  for (const user of state.users) {
    for (const name of user.groups || []) {
      const clean = (name || "").trim();
      if (!clean) continue;
      const key = clean.toLowerCase();
      if (!all.has(key)) all.set(key, { name: clean, members: [] });
      all.get(key).members.push(user.username);
    }
  }
  const everyGroup = [...all.values()].sort((a, b) => a.name.localeCompare(b.name));
  const terms = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const groups = everyGroup.filter((group) => {
    if (filter === "used" && !group.members.length) return false;
    if (filter === "empty" && group.members.length) return false;
    if (!terms.length) return true;
    const text = groupsSearchText(group);
    return terms.every((term) => text.includes(term));
  });
  table.classList.toggle("empty", groups.length === 0);
  const count = byId("groups-count");
  if (count) {
    const total = everyGroup.length;
    count.textContent = groups.length === total
      ? total + (total === 1 ? " group" : " groups")
      : groups.length + " of " + total + " groups";
  }

  const labels = ["Group", "Users", "Who", "Actions"];
  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const label of labels) {
    const cell = document.createElement("th");
    cell.setAttribute("scope", "col");
    cell.textContent = label;
    if (label === "Actions") cell.className = "cell-actions-head";
    headRow.append(cell);
  }
  head.append(headRow);
  table.append(head);

  const body = document.createElement("tbody");
  if (!groups.length) {
    const row = document.createElement("tr");
    const cell = document.createElement("td");
    cell.colSpan = labels.length;
    cell.textContent = everyGroup.length
      ? "No groups match this search or filter."
      : "No group yet. Press “New group” and tick the accounts that belong to it.";
    row.append(cell);
    body.append(row);
  }
  for (const group of groups) {
    const row = document.createElement("tr");

    const name = document.createElement("td");
    name.className = "cell-ellipsis";
    name.textContent = group.name;
    name.title = group.name;
    row.append(name);

    const countCell = document.createElement("td");
    countCell.className = "cell-count";
    countCell.textContent = String(group.members.length);
    row.append(countCell);

    const who = document.createElement("td");
    who.className = "cell-ellipsis";
    who.textContent = group.members.join(", ") || "no account";
    who.title = who.textContent;
    row.append(who);

    const action = document.createElement("td");
    action.className = "cell-actions";
    const toggle = rowMenuToggle("Actions for " + group.name, (button) => openGroupActionsMenu(button, group));
    action.append(toggle);
    row.append(action);

    body.append(row);
  }
  table.append(body);

  // The form lists the groups that exist, so a typo cannot make a second group
  // that looks the same.
  renderGroupPicks(pickedGroups().length ? pickedGroups() : ["public"]);
}

// One tick box per account, so the group form says who is in it.
function renderGroupUserPicks(members) {
  const box = byId("group-users");
  const chosen = new Set((members || []).map((name) => String(name).trim().toLowerCase()));
  box.replaceChildren();
  const names = state.users.map((user) => user.username).sort((a, b) => a.localeCompare(b));
  if (!names.length) {
    box.textContent = "There is no account yet.";
    return;
  }
  for (const name of names) {
    const label = document.createElement("label");
    label.className = "checkbox";
    const input = document.createElement("input");
    input.type = "checkbox";
    input.value = name;
    input.checked = chosen.has(name.toLowerCase());
    label.append(input, document.createTextNode(name));
    box.append(label);
  }
  applyPickFilter("group-users");
}

// The accounts the group form will save: every box that is ticked.
function pickedGroupUsers() {
  return [...byId("group-users").querySelectorAll("input:checked")].map((input) => input.value);
}

function openGroupForm(group) {
  byId("group-form-card").classList.remove("hidden");
  byId("group-form-title").textContent = group ? "Edit “" + group.name + "”" : "New group";
  editing.group = group ? group.name : "";
  byId("group-name").value = group ? group.name : "";
  renderGroupUserPicks(group ? group.members : []);
  setStatus(byId("group-form-status"), "");
  byId("group-name").focus();
  byId("group-form-card").scrollIntoView({ behavior: "smooth", block: "nearest" });
}

async function deleteGroup(group) {
  const question = "Delete the group " + group.name + "?\n\n" +
    "Its accounts join public. Data sources given to it stop using it, and runs or scripts shared with it become private.";
  if (!window.confirm(question)) return;
  const status = byId("group-status");
  try {
    await api("/api/group/delete", { name: group.name });
    if (editing.group.toLowerCase() === group.name.toLowerCase()) {
      byId("group-form-card").classList.add("hidden");
      editing.group = "";
    }
    await loadState(editing.connectionId, editing.scriptId);
    setStatus(status, "Deleted the group " + group.name + ".", "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
  }
}

// One tick box per group, so an account can be put in more than one without a
// keyboard. Every group that exists is offered, and "public" always is.
function renderGroupPicks(selected) {
  const box = byId("user-groups");
  const chosen = new Set((selected || []).map((name) => String(name).trim().toLowerCase()));
  const known = new Map();
  for (const name of ["public", ...state.groups, ...(selected || [])]) {
    const clean = (name || "").trim();
    if (clean && !known.has(clean.toLowerCase())) known.set(clean.toLowerCase(), clean);
  }
  box.replaceChildren();
  for (const name of [...known.values()].sort((a, b) => a.localeCompare(b))) {
    const label = document.createElement("label");
    label.className = "checkbox";
    const input = document.createElement("input");
    input.type = "checkbox";
    input.value = name;
    input.checked = chosen.has(name.toLowerCase());
    label.append(input, document.createTextNode(name));
    box.append(label);
  }
  applyPickFilter("user-groups");
}

// The groups the form will save: every box that is ticked.
function pickedGroups() {
  return [...byId("user-groups").querySelectorAll("input:checked")].map((input) => input.value);
}

// --- tick lists ---------------------------------------------------------
// Each list of tick boxes has a search box and two buttons above it, so picking
// from a few names is one click, and picking from many is still quick.

const PICK_LISTS = [
  { box: "user-groups", filter: "user-group-filter", all: "user-group-all", none: "user-group-none" },
  { box: "conn-groups", filter: "conn-group-filter", all: "conn-group-all", none: "conn-group-none" },
  { box: "group-users", filter: "group-user-filter", all: "group-user-all", none: "group-user-none" }
];
const PICK_BY_BOX = new Map(PICK_LISTS.map((list) => [list.box, list]));

// applyPickFilter hides the boxes that do not hold the typed text. It is called
// again after every render, so the filter survives a new list.
function applyPickFilter(boxId) {
  const list = PICK_BY_BOX.get(boxId);
  const box = byId(boxId);
  const filter = list ? byId(list.filter) : null;
  if (!box || !filter) return;
  const needle = filter.value.trim().toLowerCase();
  for (const label of box.querySelectorAll("label")) {
    const name = (label.textContent || "").trim().toLowerCase();
    label.classList.toggle("hidden", needle !== "" && !name.includes(needle));
  }
}

// visibleTicks are the boxes a button acts on: the ones the filter leaves in
// view, so "All" does not tick a name that was searched away.
function visibleTicks(box) {
  return [...box.querySelectorAll("input")].filter((input) => {
    const label = input.closest("label");
    return !label || !label.classList.contains("hidden");
  });
}

function wirePickLists() {
  for (const list of PICK_LISTS) {
    const box = byId(list.box);
    const filter = byId(list.filter);
    if (!box || !filter) continue;
    filter.addEventListener("input", () => applyPickFilter(list.box));
    byId(list.all).addEventListener("click", () => {
      for (const input of visibleTicks(box)) input.checked = true;
    });
    byId(list.none).addEventListener("click", () => {
      for (const input of visibleTicks(box)) input.checked = false;
    });
  }
}

wirePickLists();

// A share menu value is "private", "public", or "group:<name>".
function splitShare(value) {
  const [kind, ...rest] = String(value).split(":");
  return { visibility: kind, group: rest.join(":") };
}

function openUserForm(user) {
  byId("user-form-card").classList.remove("hidden");
  byId("user-form-title").textContent = user ? "Edit “" + user.username + "”" : "New user";
  editing.username = user ? user.username : "";
  byId("user-name").value = user ? user.username : "";
  byId("user-name").readOnly = Boolean(user);
  byId("user-pass").value = "";
  byId("user-role").value = user && user.role === "admin" ? "admin" : "user";
  // Active is ticked by default: a new account starts switched on, and an
  // account from an older version has no such key, so it counts as on.
  byId("user-active").checked = !user || user.active !== false;
  // A new account joins the public group unless another one is ticked.
  renderGroupPicks(user ? user.groups || [] : ["public"]);
  setStatus(byId("user-form-status"), "");
  byId("user-name").focus();
  byId("user-form-card").scrollIntoView({ behavior: "smooth", block: "nearest" });
}

// Turn an account on or off from its row. The whole account goes back
// unchanged except for Active, so the saved password, role, and groups stay
// as they are. The server may still refuse (your own account, the last
// working administrator); its answer is shown under the table.
async function setUserActive(user, active, button) {
  const status = byId("user-status");
  if (button) button.disabled = true;
  try {
    await api("/api/user", {
      username: user.username,
      original: user.username,
      role: user.role,
      groups: user.groups || [],
      active
    });
    // The table must agree with the message at once. The reload replaces the
    // row from the server; this check proves Active or Not active came back
    // before the green line is shown. A failed reload is shown as a failure
    // in that same line.
    await loadState(editing.connectionId, editing.scriptId);
    const refreshed = (state.users || []).find((u) => u.username === user.username);
    if (!refreshed || refreshed.active !== active) {
      setStatus(status, "Saved, but the list did not refresh. Reload the page.", "bad");
      return;
    }
    setStatus(status,
      active
        ? "Activated " + user.username + "."
        : user.username + " is now not active and cannot sign in.",
      "good");
  } catch (error) {
    if (button) button.disabled = false;
    setStatus(status, error.message, "bad");
  }
}

// lockMinutes is the lock window the administrator set, so the words on the
// page say the same number as the server. Fifteen is the default for a state
// from an older server that does not send it yet.
function lockMinutes() {
  const minutes = Number(state.settings.signinLockMinutes);
  return Number.isFinite(minutes) && minutes > 0 ? minutes : 15;
}

// Unlock now releases the timed locks at once: the account lock and this
// account's tries in the per-computer wait. It does not change the password.
// The server allows only an administrator; this button is shown to one desk.
async function unlockUser(user) {
  const status = byId("user-status");
  const question = "Unlock " + user.username + " now?" +
    " This also clears this account's tries from the computer wait." +
    " The timed locks will open by themselves in about " + lockMinutes() + " minutes.";
  if (!window.confirm(question)) return;
  try {
    await api("/api/user/unlock", { username: user.username });
    await loadState(editing.connectionId, editing.scriptId);
    setStatus(status, "Unlocked " + user.username + " now. They can sign in with their own password.", "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
  }
}

// Delete lives beside Edit in the table, so it works on a whole row.
async function deleteUser(user) {
  const question = "Delete the account " + user.username +
    "? Their history stays, but they can no longer sign in.";
  if (!window.confirm(question)) return;
  const status = byId("user-status");
  try {
    await api("/api/user/delete", { username: user.username });
    if (editing.username.toLowerCase() === user.username.toLowerCase()) {
      byId("user-form-card").classList.add("hidden");
      editing.username = "";
    }
    await loadState(editing.connectionId, editing.scriptId);
    setStatus(status, "Deleted the account " + user.username + ".", "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
  }
}

// --- settings ----------------------------------------------------------

// The company name goes beside the product name, in the top bar and the tab.
function applyCompanyName() {
  const company = (state.settings.companyName || "").trim();
  const chip = byId("brand-company");
  if (chip) {
    chip.textContent = company;
    chip.classList.toggle("hidden", company === "");
  }
  document.title = company ? "Mongo Scoop · " + company : "Mongo Scoop";
}

function renderLastBackup() {
  const line = byId("backup-last");
  if (!line) return;
  const when = formatStamp(state.lastBackup || "");
  const relative = relativeFromNow(state.lastBackup || "");
  const relativeLine = byId("backup-last-relative");
  if (when) {
    line.textContent = "Last backup: " + when;
    line.title = relative ? when + " (" + relative + ")" : when;
    if (relativeLine) relativeLine.textContent = relative;
  } else {
    line.textContent = "No backup saved yet.";
    line.title = "";
    if (relativeLine) relativeLine.textContent = "";
  }
  updateBackupPassphraseStrength();
  renderBackupPicks();
}

// The selected restore backup drives the encryption status, passphrase field,
// confirmation box and Restore button. A new pick clears the old answers.
let lastRestorePick = null;

function restoreBackupItem(name) {
  return (state.backups || []).find((item) => item && item.name === name) || null;
}

function isEncryptedBackup(item) {
  return Boolean(item && (item.encrypted || String(item.name || "").endsWith(".enc")));
}

function updateRestoreSelection() {
  const pick = byId("backup-restore-pick");
  if (!pick) return;
  const name = pick.value || "";
  const pass = byId("backup-restore-passphrase");
  const confirm = byId("backup-restore-confirm");
  const reveal = document.querySelector('[data-reveal="backup-restore-passphrase"]');
  const pill = byId("backup-restore-encrypted");
  const meta = byId("backup-restore-when");
  const hint = byId("backup-restore-passphrase-hint");
  const button = byId("settings-restore");

  if (lastRestorePick !== null && lastRestorePick !== name) {
    if (pass) pass.value = "";
    if (confirm) confirm.checked = false;
    setSecretVisibility("backup-restore-passphrase", false);
  }
  lastRestorePick = name;

  const item = name ? restoreBackupItem(name) : null;
  const encrypted = isEncryptedBackup(item);

  if (pill) {
    if (!item) {
      pill.textContent = "No backup selected";
      pill.className = "status-pill neutral";
    } else if (encrypted) {
      pill.textContent = "Encrypted · AES-256-GCM";
      pill.className = "status-pill good";
    } else {
      pill.textContent = "Unencrypted";
      pill.className = "status-pill warn";
    }
  }
  if (meta) {
    if (!item) {
      meta.textContent = "";
    } else {
      const bits = [];
      const when = formatStamp(item.at || "");
      if (when) bits.push("Saved " + when);
      const relative = relativeFromNow(item.at || "");
      if (relative) bits.push(relative);
      if (item.version) bits.push("version " + item.version);
      if (item.size) bits.push(String(item.size));
      meta.textContent = bits.join(" · ");
    }
  }
  if (pass) {
    pass.disabled = !encrypted;
    pass.placeholder = encrypted ? "Enter restore passphrase" : (item ? "Not needed" : "Select a backup first");
  }
  if (hint) {
    hint.textContent = !item
      ? "Select an encrypted backup to enter its passphrase."
      : encrypted
        ? "Enter the passphrase for this encrypted backup."
        : "Not needed: this backup is not encrypted.";
  }
  if (reveal) reveal.disabled = !encrypted;
  if (confirm) confirm.disabled = !item;
  const ready = Boolean(item && confirm && confirm.checked && (!encrypted || (pass && pass.value.trim() !== "")));
  if (button) button.disabled = !ready;
}

// The Restore pick list holds the saved backups, newest first. With none saved
// the list is empty and Restore has nothing to do.
function renderBackupPicks() {
  const pick = byId("backup-restore-pick");
  if (!pick) return;
  const keep = pick.value;
  pick.replaceChildren();
  const list = state.backups || [];
  if (list.length === 0) {
    const empty = document.createElement("option");
    empty.value = "";
    empty.textContent = "No backup to restore";
    pick.append(empty);
  } else {
    for (const item of list) {
      if (!item || !item.name) continue;
      const option = document.createElement("option");
      option.value = item.name;
      const when = formatStamp(item.at || "");
      const lock = item.encrypted ? " (encrypted)" : " (unencrypted)";
      option.textContent = (when ? when + " — " : "") + item.name + lock;
      pick.append(option);
    }
  }
  if (keep && [...pick.options].some((o) => o.value === keep)) pick.value = keep;
  if (!pick.value && pick.options.length > 0) pick.value = pick.options[0].value;
  updateRestoreSelection();
}

function backupPassphraseStrength(value) {
  const text = String(value || "");
  if (text.trim() === "") {
    return { label: "Empty passphrase — the backup will be unencrypted.", tone: "warn" };
  }
  const kinds = [/[a-z]/, /[A-Z]/, /[0-9]/, /[^A-Za-z0-9]/].filter((re) => re.test(text)).length;
  if (text.length < 12 || (text.length < 16 && kinds < 3)) {
    return { label: "Weak passphrase — use 12 or more characters, or Generate.", tone: "warn" };
  }
  if (text.length >= 20 || (text.length >= 16 && kinds >= 3)) {
    return { label: "Strong passphrase.", tone: "good" };
  }
  return { label: "Fair passphrase — 16 or more characters is stronger.", tone: "neutral" };
}

function updateBackupPassphraseStrength() {
  const input = byId("backup-passphrase");
  const hint = byId("backup-passphrase-strength");
  if (!input || !hint) return;
  const strength = backupPassphraseStrength(input.value);
  hint.textContent = strength.label;
  hint.className = "field-hint backup-strength " + strength.tone;
}

function generateBackupPassphrase() {
  const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789";
  const bytes = new Uint8Array(24);
  if (window.crypto && typeof window.crypto.getRandomValues === "function") {
    window.crypto.getRandomValues(bytes);
  } else {
    for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
  }
  let out = "";
  for (let i = 0; i < bytes.length; i++) {
    if (i > 0 && i % 4 === 0) out += "-";
    out += alphabet[bytes[i] % alphabet.length];
  }
  return out;
}

function renderDiagnostics() {
  if (!state.me.isAdmin) return;
  const report = state.diagnostics;
  const status = byId("diagnostics-status");
  if (!status) return;
  const checked = byId("diagnostics-checked");
  if (checked) {
    const when = formatDate(state.diagnosticsCheckedAt || "");
    checked.textContent = when ? "Last checked: " + when : "Last checked: —";
  }
  if (!report) {
    status.textContent = "No diagnostics result yet.";
    status.className = "status";
    return;
  }
  status.textContent = report.ok ? "All checks passed." : "A check needs attention.";
  status.className = report.ok ? "status good" : "status bad";
  byId("diagnostics-mongosh").textContent = report.mongosh_ok
    ? report.mongosh_version + " (" + report.mongosh_bin + ")"
    : (report.mongosh_error || "not available");
  byId("diagnostics-datadir").textContent = report.data_dir_ok
    ? "writable (" + report.data_dir + ")"
    : (report.data_dir_error || "not writable");
  if (report.port > 0) {
    byId("diagnostics-port").textContent = report.port + " (" + (report.port_status || (report.port_ok ? "ok" : "not available")) + ")" + (report.port_holder ? " — " + report.port_holder : "");
  } else {
    byId("diagnostics-port").textContent = "not checked";
  }
}

// Settings UI state. The baseline snapshot is the saved form after renderSettings;
// any difference shows the Unsaved changes indicator.
let settingsBaseline = "";
let auditFieldsOpen = false;
let webhookSecretReplacing = false;

const SETTINGS_VALUE_IDS = [
  "settings-idle", "settings-attempts", "settings-lock", "settings-company", "settings-help", "settings-support",
  "settings-keep", "settings-runs", "settings-preview", "settings-maxrows", "settings-audit",
  "settings-week-start",
  "settings-audit-forward", "settings-audit-syslog", "settings-audit-syslog-tls",
  "settings-audit-syslog-ca", "settings-audit-syslog-cert", "settings-audit-syslog-key",
  "settings-audit-webhook", "settings-audit-webhook-secret", "settings-audit-webhook-http",
  "settings-timeout", "settings-max-timeout", "settings-retry", "settings-workers",
  "settings-queue", "settings-queuewait", "settings-peruser"
];

function settingsFormSnapshot() {
  return JSON.stringify(SETTINGS_VALUE_IDS.map((id) => {
    const field = byId(id);
    if (!field) return "";
    return field.type === "checkbox" ? (field.checked ? "1" : "0") : field.value;
  }));
}

function settingsDirty() {
  return settingsBaseline !== "" && settingsFormSnapshot() !== settingsBaseline;
}

function updateSettingsDirty() {
  const dirty = settingsDirty();
  for (const id of ["settings-dirty", "settings-dirty-inline"]) {
    const chip = byId(id);
    if (chip) chip.classList.toggle("hidden", !dirty);
  }
}

function setSecretVisibility(inputId, visible) {
  const input = byId(inputId);
  if (!input) return;
  input.type = visible ? "text" : "password";
  const button = document.querySelector('[data-reveal="' + inputId + '"]');
  if (!button) return;
  const label = button.dataset.label || "value";
  button.textContent = visible ? "Hide" : "Show";
  button.setAttribute("aria-label", (visible ? "Hide " : "Show ") + label);
  button.setAttribute("aria-pressed", visible ? "true" : "false");
}

for (const button of document.querySelectorAll("[data-reveal]")) {
  button.addEventListener("click", () => {
    const input = byId(button.dataset.reveal);
    if (!input) return;
    setSecretVisibility(input.id, input.type === "password");
  });
}

function auditShortHost(raw) {
  const text = String(raw || "").trim();
  if (!text) return "";
  if (/^https?:\/\//i.test(text)) {
    try { return new URL(text).host || text; } catch (_) { return text; }
  }
  return text.replace(/^(udp|tcp):\/\//i, "").replace(/\/.*$/, "");
}

function auditDraft() {
  return {
    enabled: byId("settings-audit-forward").checked,
    syslog: byId("settings-audit-syslog").value.trim(),
    syslogTLS: byId("settings-audit-syslog-tls").checked,
    syslogCAFile: byId("settings-audit-syslog-ca").value.trim(),
    syslogCertFile: byId("settings-audit-syslog-cert").value.trim(),
    syslogKeyFile: byId("settings-audit-syslog-key").value.trim(),
    webhookURL: byId("settings-audit-webhook").value.trim(),
    webhookSecret: byId("settings-audit-webhook-secret").value,
    webhookAllowHTTP: byId("settings-audit-webhook-http").checked
  };
}

function savedAuditDraft() {
  const settings = state.settings;
  return {
    enabled: Boolean(settings.auditForwardEnabled),
    syslog: String(settings.auditSyslogAddr || "").trim(),
    syslogTLS: Boolean(settings.auditSyslogTLS),
    syslogCAFile: String(settings.auditSyslogCAFile || "").trim(),
    syslogCertFile: String(settings.auditSyslogCertFile || "").trim(),
    syslogKeyFile: String(settings.auditSyslogKeyFile || "").trim(),
    webhookURL: String(settings.auditWebhookURL || "").trim(),
    webhookSecret: settings.auditWebhookSecretSet ? "saved" : "",
    webhookAllowHTTP: Boolean(settings.auditWebhookAllowHTTP)
  };
}

function auditTargetParts(draft) {
  const parts = [];
  const syslogHost = auditShortHost(draft.syslog);
  const webhookHost = auditShortHost(draft.webhookURL);
  if (syslogHost) parts.push("Syslog (" + syslogHost + ")");
  if (webhookHost) parts.push("Webhook (" + webhookHost + ")");
  return parts;
}

function auditTargetShort(draft) {
  const parts = auditTargetParts(draft);
  return parts.length === 2 ? "Syslog + webhook" : (parts[0] || "");
}

function auditTargetLong(draft) {
  return auditTargetParts(draft).join(" and ");
}

function auditHasDetails(draft) {
  return Boolean(
    draft.syslog || draft.webhookURL || draft.webhookSecret ||
    draft.syslogCAFile || draft.syslogCertFile || draft.syslogKeyFile ||
    draft.syslogTLS || draft.webhookAllowHTTP || state.settings.auditWebhookSecretSet
  );
}

function savedAuditForwardValid() {
  const draft = savedAuditDraft();
  if (!draft.enabled) return false;
  if (!draft.syslog && !draft.webhookURL) return false;
  if (draft.syslog) {
    const raw = draft.syslog.replace(/^udp:\/\//i, "");
    if (/[\s/]/.test(raw)) return false;
    const match = raw.match(/^(\[[^\]]+\]|[^:]+):(\d+)$/);
    if (!match) return false;
    const port = Number(match[2]);
    if (!Number.isInteger(port) || port < 1 || port > 65535) return false;
    if (draft.syslogTLS && /^udp:\/\//i.test(draft.syslog)) return false;
    if ((draft.syslogCertFile === "") !== (draft.syslogKeyFile === "")) return false;
  }
  if (draft.webhookURL) {
    const allowed = /^https:\/\//i.test(draft.webhookURL) ||
      (draft.webhookAllowHTTP && /^http:\/\//i.test(draft.webhookURL));
    if (!allowed) return false;
    try {
      const url = new URL(draft.webhookURL);
      if (!url.hostname || url.username || url.password) return false;
    } catch (_) {
      return false;
    }
  }
  return true;
}

function renderWebhookSecretState() {
  const configured = byId("settings-audit-webhook-secret-configured");
  const edit = byId("settings-audit-webhook-secret-edit");
  const cancel = byId("settings-audit-webhook-secret-cancel");
  const input = byId("settings-audit-webhook-secret");
  const hint = byId("settings-audit-webhook-secret-hint");
  if (!configured || !edit || !cancel || !input || !hint) return;
  if (!state.settings.auditWebhookSecretSet) {
    configured.classList.add("hidden");
    edit.classList.remove("hidden");
    cancel.classList.add("hidden");
    input.placeholder = "Optional";
    hint.textContent = "Used to sign each webhook request. The saved value is never shown.";
    return;
  }
  if (webhookSecretReplacing) {
    configured.classList.add("hidden");
    edit.classList.remove("hidden");
    cancel.classList.remove("hidden");
    input.placeholder = "Enter a new secret";
    hint.textContent = "Enter a new secret to replace the saved one, or choose Keep current secret.";
  } else {
    configured.classList.remove("hidden");
    edit.classList.add("hidden");
    cancel.classList.add("hidden");
    if (input.value !== "") input.value = "";
    input.placeholder = "Optional";
    setSecretVisibility("settings-audit-webhook-secret", false);
  }
}

function updateAuditForwardUI() {
  const checkbox = byId("settings-audit-forward");
  const body = byId("settings-audit-body");
  const toggle = byId("settings-audit-toggle");
  const pill = byId("settings-audit-pill");
  const summary = byId("settings-audit-summary");
  if (!checkbox || !body || !toggle || !pill || !summary) return;
  const draft = auditDraft();
  const saved = savedAuditDraft();
  const hasDetails = auditHasDetails(draft) || auditHasDetails(saved);
  body.classList.toggle("hidden", !auditFieldsOpen);
  toggle.classList.toggle("hidden", !(checkbox.checked || hasDetails));
  toggle.textContent = auditFieldsOpen ? "Hide forwarding settings" : "Show forwarding settings";
  toggle.setAttribute("aria-expanded", auditFieldsOpen ? "true" : "false");
  renderWebhookSecretState();
  if (checkbox.checked) {
    const longTarget = auditTargetLong(draft);
    if (longTarget) {
      pill.textContent = "Active · " + auditTargetShort(draft);
      pill.className = "status-pill good";
      summary.textContent = settingsDirty()
        ? "Save settings to start forwarding events to " + longTarget + "."
        : "Forwarding events to " + longTarget + ".";
    } else {
      pill.textContent = "Needs a target";
      pill.className = "status-pill warn";
      summary.textContent = "Add a syslog address or an HTTPS webhook URL, then save settings.";
    }
  } else {
    pill.textContent = "Optional · Off";
    pill.className = "status-pill neutral";
    const savedTarget = auditTargetLong(saved);
    summary.textContent = savedTarget
      ? "Forwarding is off. Saved target: " + savedTarget + "."
      : "Forwarding is off. No events leave this server.";
  }
  const testButton = byId("settings-audit-test");
  const testHint = byId("settings-audit-test-hint");
  if (testButton && testHint) {
    let reason = "";
    if (settingsDirty()) {
      reason = "Save settings first. The test event uses the saved configuration.";
    } else if (!state.settings.auditForwardEnabled) {
      reason = "Turn on forwarding and save settings to send a test event.";
    } else if (!savedAuditForwardValid()) {
      reason = "Add a valid syslog address or webhook URL, then save settings.";
    }
    testButton.disabled = reason !== "";
    testButton.setAttribute("aria-disabled", reason !== "" ? "true" : "false");
    testHint.textContent = reason || "Sends one test event to the saved target(s).";
  }
}

function settingsFieldChanged() {
  updateSettingsDirty();
  updateAuditForwardUI();
}

function renderSettings() {
  if (!state.me.isAdmin) return;
  const settings = state.settings;
  renderDiagnostics();
  byId("settings-idle").value = String(settings.idleMinutes);
  byId("settings-attempts").value = String(settings.signinAttempts);
  byId("settings-lock").value = String(settings.signinLockMinutes || 15);
  byId("settings-company").value = settings.companyName;
  byId("settings-help").value = settings.helpEmail;
  byId("settings-support").value = settings.supportUrl;
  byId("settings-keep").value = String(settings.keepDays);
  byId("settings-runs").value = String(settings.keepRuns);
  byId("settings-preview").value = String(settings.previewRows);
  byId("settings-maxrows").value = String(settings.maxRows);
  byId("settings-timeout").value = String(settings.timeoutSeconds || 300);
  byId("settings-max-timeout").value = String(settings.maxTimeoutSeconds || 3600);
  byId("settings-retry").checked = !settings.retryDisabled;
  byId("settings-workers").value = String(settings.maxWorkers || 1);
  byId("settings-queue").value = String(settings.queueLimit || 4);
  byId("settings-queuewait").value = String(settings.maxQueueWaitSeconds || 60);
  byId("settings-peruser").value = String(settings.maxPerUser || 1);
  byId("settings-week-start").value = settings.weekStart || "monday";
  byId("settings-audit").value = String(settings.auditDays);
  byId("settings-audit-forward").checked = settings.auditForwardEnabled;
  byId("settings-audit-syslog").value = settings.auditSyslogAddr;
  byId("settings-audit-syslog-tls").checked = settings.auditSyslogTLS;
  byId("settings-audit-syslog-ca").value = settings.auditSyslogCAFile;
  byId("settings-audit-syslog-cert").value = settings.auditSyslogCertFile;
  byId("settings-audit-syslog-key").value = settings.auditSyslogKeyFile;
  byId("settings-audit-webhook").value = settings.auditWebhookURL;
  byId("settings-audit-webhook-secret").value = "";
  byId("settings-audit-webhook-http").checked = settings.auditWebhookAllowHTTP;
  webhookSecretReplacing = false;
  auditFieldsOpen = settings.auditForwardEnabled;
  setSecretVisibility("backup-passphrase", false);
  setSecretVisibility("backup-restore-passphrase", false);
  setSecretVisibility("settings-audit-webhook-secret", false);
  updateBackupPassphraseStrength();
  byId("audit-note").textContent = settings.auditDays > 0
    ? "kept for " + settings.auditDays + " days"
    : "kept for ever";
  settingsBaseline = settingsFormSnapshot();
  updateSettingsDirty();
  updateAuditForwardUI();
}

for (const id of SETTINGS_VALUE_IDS) {
  if (id === "settings-audit-forward") continue;
  const field = byId(id);
  if (!field) continue;
  field.addEventListener("input", settingsFieldChanged);
  field.addEventListener("change", settingsFieldChanged);
}

byId("settings-audit-forward").addEventListener("change", () => {
  auditFieldsOpen = byId("settings-audit-forward").checked;
  settingsFieldChanged();
});

byId("settings-audit-toggle").addEventListener("click", () => {
  auditFieldsOpen = !auditFieldsOpen;
  updateAuditForwardUI();
});

byId("settings-audit-webhook-secret-replace").addEventListener("click", () => {
  webhookSecretReplacing = true;
  byId("settings-audit-webhook-secret").value = "";
  setSecretVisibility("settings-audit-webhook-secret", false);
  renderWebhookSecretState();
  settingsFieldChanged();
  byId("settings-audit-webhook-secret").focus();
});

byId("settings-audit-webhook-secret-cancel").addEventListener("click", () => {
  webhookSecretReplacing = false;
  byId("settings-audit-webhook-secret").value = "";
  renderWebhookSecretState();
  settingsFieldChanged();
});

// loadAudit reads the log and draws it. Only an administrator is allowed to,
// and the server refuses a standard user's request in any case.
async function loadAudit() {
  if (!state.me.isAdmin) return;
  try {
    const log = await api("/api/audit");
    state.audit = log.entries || [];
    state.auditChain = log.chain || null;
    state.auditForwarding = log.forwarding || null;
  } catch (err) {
    // A password change is still owed, so the server refuses the log. The page
    // keeps working and the next visit reads the log again.
    state.audit = [];
    state.auditChain = null;
    state.auditForwarding = null;
  }
  renderAudit();
}

// The activity log is the administrator's view of who signed in and who changed
// what; it is read with the rest of the page so it is never out of date.
function renderAudit() {
  if (!state.me.isAdmin) return;
  const table = byId("audit-table");
  table.replaceChildren();
  const chain = state.auditChain;
  if (chain) {
    const chainStatus = byId("audit-chain-status");
    chainStatus.textContent = chain.ok
      ? "Chain verified: " + chain.entries + " entries" + (chain.last_seq ? " (newest seq " + chain.last_seq + ")" : "") + "."
      : "Chain check failed: " + (chain.problem || "unknown problem");
    chainStatus.className = chain.ok ? "status good" : "status bad";
    byId("audit-chain-state").textContent = chain.checkpoint ? "checkpoint seq " + chain.checkpoint.seq : "chain from seq 1";
    byId("audit-chain-pill").textContent = chain.ok ? "Chain verified" : "Chain failed";
    byId("audit-chain-pill").className = "status-pill " + (chain.ok ? "good" : "bad");
  } else {
    byId("audit-chain-pill").textContent = "Chain not checked";
    byId("audit-chain-pill").className = "status-pill neutral";
  }
  const fwd = state.auditForwarding;
  if (fwd) {
    const parts = [fwd.enabled ? "Forwarding is on" : "Forwarding is off"];
    parts.push("delivered " + (fwd.delivered || 0));
    if (fwd.failed) parts.push("failed " + fwd.failed);
    if (fwd.dropped) parts.push("dropped " + fwd.dropped);
    parts.push("queue " + (fwd.queue_length || 0) + "/" + (fwd.queue_capacity || 0));
    if (fwd.last_error) parts.push("last error: " + fwd.last_error);
    byId("audit-forwarding-status").textContent = parts.join(" · ");
    const failed = Number(fwd.failed || 0) > 0;
    byId("audit-forward-pill").textContent = !fwd.enabled ? "Forwarding off" : failed ? "Forwarding errors" : "Forwarding on";
    byId("audit-forward-pill").className = "status-pill " + (!fwd.enabled ? "neutral" : failed ? "warn" : "good");
  } else {
    byId("audit-forwarding-status").textContent = "";
    byId("audit-forward-pill").textContent = "Forwarding off";
    byId("audit-forward-pill").className = "status-pill neutral";
  }
  const labels = ["Seq", "When", "Who", "What", "Target", "Detail", "Hash"];
  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const label of labels) {
    const cell = document.createElement("th");
    cell.textContent = label;
    headRow.append(cell);
  }
  head.append(headRow);
  table.append(head);

  const body = document.createElement("tbody");
  if (!state.audit.length) {
    const row = document.createElement("tr");
    const cell = document.createElement("td");
    cell.colSpan = labels.length;
    cell.textContent = "Nothing in the log yet.";
    row.append(cell);
    body.append(row);
  }
  for (const entry of state.audit) {
    const row = document.createElement("tr");
    const seq = document.createElement("td");
    seq.className = "cell-seq";
    seq.textContent = entry.seq ? String(entry.seq) : "—";
    row.append(seq);
    const when = document.createElement("td");
    when.className = "cell-when";
    when.textContent = formatDate(entry.at);
    row.append(when);
    const who = document.createElement("td");
    who.textContent = entry.username || "—";
    row.append(who);
    const what = document.createElement("td");
    what.textContent = entry.action || "—";
    row.append(what);
    const target = document.createElement("td");
    target.textContent = entry.target || "—";
    row.append(target);
    const detail = document.createElement("td");
    detail.className = "hint";
    detail.textContent = entry.detail || "";
    row.append(detail);
    const hash = document.createElement("td");
    hash.className = "cell-hash";
    if (entry.hash) {
      const copy = document.createElement("button");
      copy.type = "button";
      copy.className = "hash-copy";
      copy.textContent = entry.hash.slice(0, 12) + "…";
      copy.title = "Copy full hash";
      copy.setAttribute("aria-label", "Copy full hash");
      const full = document.createElement("span");
      full.className = "sr-only";
      full.setAttribute("aria-hidden", "true");
      full.textContent = entry.hash;
      copy.addEventListener("click", () => copyText(entry.hash, copy, full));
      hash.append(copy, full);
    } else {
      hash.textContent = "—";
    }
    row.append(hash);
    body.append(row);
  }
  table.append(body);
}

// --- profile -----------------------------------------------------------

function renderProfile() {
  setStatus(byId("profile-status"), "");
  byId("profile-name").value = state.me.username;
  byId("profile-created").value = formatStamp(state.me.createdAt) || "—";
  byId("profile-group").value = state.me.groups.join(", ") || "—";
  byId("profile-role").textContent = state.me.isAdmin ? "Administrator" : "Standard user";

  const table = byId("profile-sources");
  table.replaceChildren();

  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const label of ["Data source", "Server", "Database", "Login"]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    headRow.append(cell);
  }
  head.append(headRow);
  table.append(head);

  const body = document.createElement("tbody");
  if (!state.connections.length) {
    const row = document.createElement("tr");
    const cell = document.createElement("td");
    cell.colSpan = 4;
    cell.textContent = state.me.isAdmin
      ? "No data source yet. Add one under Data sources."
      : "No data source has been given to you yet. Ask an administrator.";
    row.append(cell);
    body.append(row);
  }
  for (const connection of state.connections) {
    const row = document.createElement("tr");
    let first = null;
    for (const value of [connection.name, connection.where || "—", connection.database || "—", connection.username || "—"]) {
      const cell = document.createElement("td");
      cell.textContent = value;
      if (!first) first = cell;
      row.append(cell);
    }
    if (connection.read_only && first) {
      const badge = document.createElement("span");
      badge.className = "badge";
      badge.textContent = "Read only";
      first.append(" ", badge);
    }
    body.append(row);
  }
  table.append(body);
}

// --- preview and log ---------------------------------------------------

function renderPreview(columns, rows) {
  const table = byId("preview");
  table.replaceChildren();

  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const column of columns) {
    const cell = document.createElement("th");
    cell.textContent = column;
    headRow.append(cell);
  }
  head.append(headRow);
  table.append(head);

  const body = document.createElement("tbody");
  if (!rows.length) {
    const row = document.createElement("tr");
    const cell = document.createElement("td");
    cell.colSpan = Math.max(columns.length, 1);
    cell.textContent = "The script returned no rows.";
    row.append(cell);
    body.append(row);
  }
  for (const values of rows) {
    const row = document.createElement("tr");
    for (const value of values) {
      const cell = document.createElement("td");
      cell.textContent = value;
      row.append(cell);
    }
    body.append(row);
  }
  table.append(body);
}

function renderLog(lines) {
  const details = byId("log-details");
  if (!lines || !lines.length) {
    details.classList.add("hidden");
    byId("log").textContent = "";
    return;
  }
  details.classList.remove("hidden");
  byId("log").textContent = lines.join("\n");
}

function renderResult(result) {
  runResult = result;
  // A run with no rows can come back with no list at all.
  const columns = result.columns || [];
  const rows = result.rows || [];
  const layout = columnLayoutOf(result.run);
  byId("result").classList.remove("hidden");
  // The Download link makes the file in the format chosen in Run.
  byId("download-menu").classList.remove("hidden");
  const download = byId("download");
  const excel = Boolean(result.run && result.run.excel);
  download.href = result.download || "#";
  download.textContent = excel ? "Download Excel" : "Download CSV";
  download.setAttribute("download", "");
  download.setAttribute("aria-label", "Download " + (excel ? "Excel" : "CSV") + " file");
  download.title = excel
    ? "Download the Excel file (.xlsx) with every value and its type"
    : "Download the CSV file (.csv)";
  byId("run-columns").classList.toggle("hidden", !layout.length);
  let previewColumns = columns;
  let previewRows = rows;
  if (layout.length) {
    const sourceIndex = new Map(columns.map((column, index) => [column, index]));
    previewColumns = layout.map((column) => column.name);
    previewRows = rows.map((values) => layout.map((column) => {
      const index = sourceIndex.get(column.source);
      return index === undefined || values[index] === undefined ? "" : values[index];
    }));
  }
  byId("run-summary").textContent = result.row_count + " row(s) · " + previewColumns.length +
    " column(s) · " + formatMs(result.run.duration_ms);
  const note = byId("preview-note");
  if (result.text_fallback) {
    note.classList.remove("hidden");
    note.textContent = columns.length > 1
      ? "The script printed text instead of emit(), so its lines are split into " + columns.length + " columns."
      : "The script did not use emit(), so its printed lines became one column called output.";
  } else if (result.row_count > rows.length) {
    note.classList.remove("hidden");
    note.textContent = "The table shows the first " + rows.length + " rows; the file has all " + result.row_count + ".";
  } else {
    note.classList.add("hidden");
    note.textContent = "";
  }
  renderPreview(previewColumns, previewRows);
  renderLog(result.log);
}

byId("run-columns").addEventListener("click", () => {
  if (runResult && runResult.run) openColumnsEditor(runResult.run, runResult);
});
byId("columns-save").addEventListener("click", saveColumnsEditor);
byId("columns-close").addEventListener("click", closeColumnsEditor);
byId("columns-cancel").addEventListener("click", closeColumnsEditor);
byId("columns-dialog").addEventListener("close", () => { columnsEditor = null; });

// --- the controls ------------------------------------------------------

for (const radio of document.querySelectorAll('input[name="conn-mode"]')) {
  radio.addEventListener("change", () => {
    if (radio.checked) changeConnectionMode(radio.value);
  });
}

byId("conn-select").addEventListener("change", (event) => {
  editing.connectionId = event.target.value;
  renderConnectionSummary();
  updateTarget();
});

byId("source-new").addEventListener("click", () => openSourceForm(""));
byId("source-form-close").addEventListener("click", () => {
  closeSourceForm();
  setStatus(byId("source-status"), "");
});

byId("conn-save").addEventListener("click", async () => {
  const payload = sourcePayload();
  const status = byId("source-status");
  clearHelpDetails(byId("source-error-details"), byId("source-error"));
  // A new source must say where it is. The server asks for the same, so a
  // scripted request cannot save a name-only source either. An edit keeps
  // the rules the saved source already meets.
  const creating = !editing.connectionId;
  if (!payload.name) {
    setStatus(status, "Give the data source a name.", "bad");
    byId("conn-name").focus();
    return;
  }
  if (payload.mode === "uri") {
    const saved = currentConnection();
    const unchanged = saved && saved.uri_set && payload.uri === "";
    if (!payload.uri && !unchanged) {
      setStatus(status, "Paste the connection string.", "bad");
      byId("conn-uri").focus();
      return;
    }
  } else if (!payload.host) {
    setStatus(status, "Host is required.", "bad");
    byId("conn-host").focus();
    return;
  }
  if (creating && payload.mode !== "uri" && !payload.database) {
    setStatus(status, "Database is required for a new data source.", "bad");
    byId("conn-db").focus();
    return;
  }
  if (creating && payload.mode !== "uri" && !payload.username) {
    setStatus(status, "User is required for a new data source.", "bad");
    byId("conn-user").focus();
    return;
  }
  if (creating && payload.mode !== "uri" && !payload.password) {
    setStatus(status, "Password is required for a new data source.", "bad");
    byId("conn-pass").focus();
    return;
  }
  if (editing.connectionId) {
    const saved = currentConnection();
    const savedName = saved ? saved.name : "this data source";
    if (!window.confirm("Overwrite “" + savedName + "”? The saved values will be replaced.")) return;
  }
  setStatus(status, "Checking the connection…");
  try {
    const answer = await api("/api/connection", payload);
    await loadState(answer.id, editing.scriptId);
    // A save ends the edit: close the form and say so where the list is, so
    // the next step is the table, not the same boxes again.
    closeSourceForm();
    if (answer.warning) {
      setStatus(byId("sources-status"), "Saved “" + payload.name + "”. " + answer.warning, "warn");
    } else {
      setStatus(byId("sources-status"), "Saved “" + payload.name + "”.", "good");
    }
  } catch (error) {
    const data = error.data || {};
    if (data.field) focusConnectionField(data.field);
    showHelpAnswer(byId("source-status"), byId("source-error-details"), byId("source-error"),
      data.error ? data : { error: error.message }, error.message);
  }
});

// Delete lives beside Edit in the table, so it works on a whole row.
async function deleteConnection(connection) {
  const question = "Delete “" + connection.name + "”? Its saved password goes with it.";
  if (!window.confirm(question)) return;
  const status = byId("sources-status");
  try {
    await api("/api/connection/delete", { id: connection.id });
    if (editing.connectionId === connection.id) closeSourceForm();
    await loadState("", editing.scriptId);
    setStatus(status, "Deleted “" + connection.name + "”.", "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
  }
}

byId("source-test").addEventListener("click", async () => {
  setStatus(byId("source-status"), "Testing…");
  clearHelpDetails(byId("source-error-details"), byId("source-error"));
  try {
    const answer = await api("/api/connection/test", sourcePayload());
    if (answer.ok) {
      clearHelpDetails(byId("source-error-details"), byId("source-error"));
      setStatus(byId("source-status"),
        "Connected in " + formatMs(answer.duration_ms) + (answer.answer ? " — " + answer.answer : ""), "good");
    } else {
      showHelpAnswer(byId("source-status"), byId("source-error-details"), byId("source-error"), answer, "Cannot connect.");
    }
  } catch (error) {
    const data = error.data || {};
    showHelpAnswer(byId("source-status"), byId("source-error-details"), byId("source-error"),
      data.error ? data : { error: error.message }, error.message);
  }
});

byId("source-databases").addEventListener("click", async () => {
  setStatus(byId("source-status"), "Listing databases…");
  clearHelpDetails(byId("source-error-details"), byId("source-error"));
  try {
    const answer = await api("/api/connection/databases", sourcePayload());
    const list = byId("db-list");
    list.replaceChildren();
    if (!answer.ok) {
      showHelpAnswer(byId("source-status"), byId("source-error-details"), byId("source-error"), answer, "Cannot list databases.");
      list.classList.add("hidden");
      return;
    }
    clearHelpDetails(byId("source-error-details"), byId("source-error"));
    for (const name of answer.databases) {
      const item = document.createElement("li");
      item.textContent = name;
      item.title = "Use this database";
      item.addEventListener("click", () => {
        byId("conn-db").value = name;
        setStatus(byId("source-status"), "Database set to " + name + " — press Save.", "warn");
      });
      list.append(item);
    }
    list.classList.remove("hidden");
    setStatus(byId("source-status"), answer.databases.length + " database(s). Click one to use it.");
  } catch (error) {
    const data = error.data || {};
    showHelpAnswer(byId("source-status"), byId("source-error-details"), byId("source-error"),
      data.error ? data : { error: error.message }, error.message);
  }
});

byId("script-select").addEventListener("change", (event) => {
  editing.scriptId = event.target.value;
  fillScript(editing.scriptId);
  syncScriptShare();
  updateTarget();
});

byId("script-share").addEventListener("change", async (event) => {
  const script = currentScript();
  if (!script) return;
  const select = event.target;
  select.disabled = true;
  try {
    const share = splitShare(select.value);
    await api("/api/script/share", {
      id: script.id,
      visibility: share.visibility,
      group: share.group
    });
    await loadState(editing.connectionId, editing.scriptId);
    const label = share.visibility === "private"
      ? "Only you can use this script now."
      : share.visibility === "group"
        ? "Now for group " + share.group + "."
        : "Now public — anyone signed in can use it.";
    setStatus(byId("script-status"), label, "good");
  } catch (error) {
    setStatus(byId("script-status"), error.message, "bad");
    syncScriptShare();
  }
});

byId("script-new").addEventListener("click", () => {
  editing.scriptId = "";
  byId("script-select").value = "";
  fillScript("");
  byId("script-code").value = "";
  byId("script-name").focus();
  syncScriptShare();
  updateTarget();
});

byId("script-name").addEventListener("input", updateTarget);
byId("script-save").addEventListener("click", async () => {
  const name = byId("script-name").value.trim();
  if (!name) {
    setStatus(byId("script-status"), "Give the script a name before saving.", "warn");
    byId("script-name").focus();
    return;
  }
  const lower = name.toLowerCase();
  const clash = state.scripts.find((s) => s.id !== editing.scriptId && String(s.name || "").trim().toLowerCase() === lower);
  if (clash) {
    setStatus(byId("script-status"), "A script called “" + clash.name + "” already exists. Use another name, or open it from the list.", "bad");
    byId("script-name").focus();
    byId("script-name").select();
    return;
  }
  if (editing.scriptId) {
    const saved = state.scripts.find((s) => s.id === editing.scriptId);
    const savedName = saved ? saved.name : "this script";
    if (!window.confirm("Overwrite “" + savedName + "”? The saved code will be replaced.")) return;
  }
  try {
    const answer = await api("/api/script", { id: editing.scriptId, name, code: byId("script-code").value });
    await loadState(editing.connectionId, answer.id);
    setStatus(byId("script-status"), "Script saved.", "good");
  } catch (error) {
    setStatus(byId("script-status"), error.message, "bad");
  }
});

byId("script-delete").addEventListener("click", async () => {
  if (!editing.scriptId) {
    setStatus(byId("script-status"), "Nothing to delete.", "bad");
    return;
  }
  if (!window.confirm("Delete this saved script?")) return;
  try {
    await api("/api/script/delete", { id: editing.scriptId });
    editing.scriptId = "";
    await loadState(editing.connectionId, "");
    setStatus(byId("script-status"), "Script deleted.", "good");
  } catch (error) {
    setStatus(byId("script-status"), error.message, "bad");
  }
});

async function pruneHistory(mode, question) {
  if (!window.confirm(question)) return;
  const status = byId("history-status");
  try {
    const answer = await api("/api/runs/delete", { mode });
    await loadState(editing.connectionId, editing.scriptId);
    setStatus(status, answer.deleted === 1 ? "Deleted 1 run and its file." : "Deleted " + answer.deleted + " runs and their files.", "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
  }
}

async function deleteHistoryRun(run) {
  const name = run.label || run.connection || "query";
  if (!window.confirm("Delete “" + name + "” and its file from the history?")) return;
  const status = byId("history-status");
  try {
    await api("/api/runs/delete", { mode: "one", id: run.id });
    await loadState(editing.connectionId, editing.scriptId);
    setStatus(status, "Deleted the run and its file.", "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
  }
}

byId("history-empty").addEventListener("click", () =>
  pruneHistory("empty", "Delete the saved runs that exported no rows, and their files?")
);

byId("history-clear").addEventListener("click", () =>
  pruneHistory("all", "Delete the whole run history and every file? This cannot be undone.")
);

let activeJobId = "";
let jobWatch = 0;
let runInFlight = false;
const ACTIVE_JOB_STATES = ["queued", "running", "cancelling"];

function hideRunCancel() {
  activeJobId = "";
  jobWatch++;
  const cancel = byId("run-cancel");
  if (cancel) {
    cancel.classList.add("hidden");
    cancel.disabled = false;
  }
}

function showRunCancel(id) {
  activeJobId = id;
  const cancel = byId("run-cancel");
  if (cancel) {
    cancel.classList.remove("hidden");
    cancel.disabled = false;
  }
}

// myActiveJob picks the signed-in account's own live job from /api/jobs.
// An administrator sees every account there, so the owner must match too.
function myActiveJob(jobs) {
  const me = String(state.me.username || "").toLowerCase();
  if (!me) return null;
  return (Array.isArray(jobs) ? jobs : []).find((job) =>
    String(job.owner || "").toLowerCase() === me &&
    ACTIVE_JOB_STATES.includes(job.state)
  ) || null;
}

async function findMyActiveJob() {
  const answer = await api("/api/jobs");
  return myActiveJob(answer.jobs);
}

function isAlreadyBusy(error) {
  const data = error && error.data ? error.data : {};
  return data.reason === "user_busy";
}

function describeJob(job) {
  if (!job) return "Running the script…";
  const shape = job.kind === "shape";
  if (job.state === "queued") {
    const place = job.queue_position > 0 ? " (position " + job.queue_position + ")" : "";
    return (shape ? "Shape read queued" : "Queued") + place + "…";
  }
  if (job.state === "cancelling") return shape ? "Cancelling the shape read…" : "Cancelling the run…";
  if (job.phase === "retrying") {
    return "Retrying after a transient error" + (job.retry_count ? " (" + job.retry_count + "/3)" : "") + "…";
  }
  if (job.phase === "building") {
    return "Building the file" + (job.rows ? " (" + job.rows + " rows)" : "") + "…";
  }
  if (job.phase === "saving") return "Saving the file…";
  let text = shape ? "Reading the shape…" : "Running the script…";
  if (!shape && job.timeout_seconds > 0 && job.state === "running") {
    const left = Math.max(0, Math.ceil((job.remaining_ms || 0) / 1000));
    if (job.remaining_ms !== undefined) text = text.replace("…", " (" + left + "s left)…");
  }
  return text;
}

// attachActiveJob shows a job that was already live when the page opened, or
// that blocked a new run, and polls it until it ends.
function attachActiveJob(job) {
  if (!job || !job.id) return;
  showRunCancel(job.id);
  const watch = ++jobWatch;
  setBusy(true);
  clearHelpDetails(byId("run-error-details"), byId("run-error"));
  setStatus(byId("run-status"), describeJob(job));
  watchAttachedJob(job.id, watch);
}

async function watchAttachedJob(jobId, watch) {
  try {
    for (;;) {
      const detail = await api("/api/jobs/" + encodeURIComponent(jobId));
      if (watch !== jobWatch || activeJobId !== jobId) return;
      const job = detail.job || {};
      setStatus(byId("run-status"), describeJob(job));
      if (detail.finished) {
        await finishAttachedJob(job, detail);
        return;
      }
      await new Promise((resolve) => setTimeout(resolve, 500));
    }
  } catch (error) {
    if (watch !== jobWatch || activeJobId !== jobId) return;
    hideRunCancel();
    setBusy(false);
    setStatus(byId("run-status"), "Cannot read the job status: " + error.message, "bad");
  }
}

async function finishAttachedJob(job, detail) {
  hideRunCancel();
  const result = detail.result || {};
  const shape = job.kind === "shape";
  const what = shape ? "The shape read" : "The run";
  if (job.state === "cancelled" || result.cancelled) {
    setStatus(byId("run-status"), what + " was cancelled.");
    clearHelpDetails(byId("run-error-details"), byId("run-error"));
  } else if (job.state === "done" && result.ok) {
    const duration = result.run && Number.isFinite(result.run.duration_ms) ? result.run.duration_ms : null;
    if (!shape && duration !== null) {
      setStatus(byId("run-status"), "Done in " + formatMs(duration) + ".", "good");
    } else {
      setStatus(byId("run-status"), what + " finished.", "good");
    }
    clearHelpDetails(byId("run-error-details"), byId("run-error"));
  } else {
    showHelpAnswer(byId("run-status"), byId("run-error-details"), byId("run-error"),
      result, what + " failed.");
  }
  try {
    await loadState(editing.connectionId, editing.scriptId);
  } catch (error) {
    // The finished job left the page usable; the next refresh reads the state.
  }
  setBusy(false);
}

// On a page load or a new sign-in, pick up a job that is still live for this
// account, so its progress and Cancel button come back.
async function resumeActiveJob() {
  if (runInFlight || activeJobId) return;
  let job = null;
  try {
    job = await findMyActiveJob();
  } catch (error) {
    return;
  }
  if (!job || runInFlight || activeJobId) return;
  attachActiveJob(job);
}

// waitForJobResult polls one async job. It shows the queue position and phase,
// offers Cancel as soon as the job id is known, and returns the saved result
// when the job reaches a final state.
async function waitForJobResult(jobId) {
  showRunCancel(jobId);
  for (;;) {
    const detail = await api("/api/jobs/" + encodeURIComponent(jobId));
    const job = detail.job || {};
    setStatus(byId("run-status"), describeJob(job));
    if (detail.finished) {
      if (detail.result) {
        if (!detail.result.job_id) detail.result.job_id = jobId;
        return detail.result;
      }
      const cancelled = job.state === "cancelled";
      return {
        ok: false,
        job_id: jobId,
        cancelled,
        error: cancelled ? "The run was cancelled." : "The run ended without a result."
      };
    }
    await new Promise((resolve) => setTimeout(resolve, 500));
  }
}

byId("run-cancel").addEventListener("click", async () => {
  if (!activeJobId) return;
  const id = activeJobId;
  const cancel = byId("run-cancel");
  cancel.disabled = true;
  try {
    const answer = await api("/api/run/cancel", { id });
    if (activeJobId !== id) return;
    setStatus(byId("run-status"), answer.state === "cancelled"
      ? "Cancelling the run…"
      : "The run already finished.");
    if (answer.state !== "cancelled") cancel.disabled = false;
  } catch (error) {
    if (activeJobId !== id) return;
    cancel.disabled = false;
    setStatus(byId("run-status"), error.message, "bad");
  }
});

byId("run").addEventListener("click", async () => {
  const code = byId("script-code").value;
  if (!code.trim()) {
    setStatus(byId("run-status"), "The script is empty.", "bad");
    return;
  }
  if (!editing.connectionId) {
    setStatus(byId("run-status"), "Pick a data source first.", "bad");
    return;
  }
  const scriptName = byId("script-name").value.trim();
  const connection = currentConnection();
  const question = "Run \"" + (scriptName || "unsaved script") + "\" on " +
    (connection ? connection.name : "this data source") + "?\n\nAre you sure you want to proceed?";
  if (!window.confirm(question)) return;
  runInFlight = true;
  setBusy(true);
  setStatus(byId("run-status"), "Running the script…");
  clearHelpDetails(byId("run-error-details"), byId("run-error"));
  byId("result").classList.add("hidden");
  hideRunCancel();
  let attached = false;
  try {
    const runBody = {
      connection_id: editing.connectionId,
      code,
      label: byId("script-name").value.trim(),
      // Excel or CSV: the box on the page says which file to make.
      format: byId("run-format").value,
      // The first printed line names the columns, so the file gets real names
      // and not column_1, column_2.
      text_header: true,
      script_id: editing.scriptId || "",
      // Ask for the job id at once; the page polls the job for progress.
      async: true
    };
    const first = await api("/api/run", runBody);
    const result = first.accepted && first.job_id
      ? await waitForJobResult(first.job_id)
      : first;
    if (!result.ok) {
      if (result.cancelled) {
        setStatus(byId("run-status"), "The run was cancelled.");
        clearHelpDetails(byId("run-error-details"), byId("run-error"));
      } else {
        showHelpAnswer(byId("run-status"), byId("run-error-details"), byId("run-error"), result, "The script failed.");
      }
      renderLog(result.log);
      byId("result").classList.remove("hidden");
      byId("download-menu").classList.add("hidden");
      byId("run-columns").classList.add("hidden");
      runResult = null;
      renderPreview([], []);
      return;
    }
    clearHelpDetails(byId("run-error-details"), byId("run-error"));
    byId("download-menu").classList.remove("hidden");
    renderResult(result);
    setStatus(byId("run-status"), "Done in " + formatMs(result.run.duration_ms) + ".", "good");
    await loadState(editing.connectionId, editing.scriptId);
  } catch (error) {
    const data = error.data || {};
    if (isAlreadyBusy(error)) {
      const job = await findMyActiveJob().catch(() => null);
      if (job) {
        attached = true;
        attachActiveJob(job);
        return;
      }
      setStatus(byId("run-status"), "The previous job finished. Press Run and make the file again.");
      clearHelpDetails(byId("run-error-details"), byId("run-error"));
      return;
    }
    showHelpAnswer(byId("run-status"), byId("run-error-details"), byId("run-error"),
      data.error ? data : { error: error.message }, error.message);
  } finally {
    runInFlight = false;
    if (!attached) {
      hideRunCancel();
      setBusy(false);
    }
  }
});

// A whole number in one box, or a message that says which box is wrong.
function wholeNumber(id, low, high, what) {
  const value = Number(byId(id).value);
  if (!Number.isInteger(value) || value < low || value > high) {
    return { ok: false, message: what + " must be a whole number from " + low + " to " + high + "." };
  }
  return { ok: true, value };
}

byId("settings-save").addEventListener("click", async () => {
  const status = byId("settings-status");
  const boxes = [
    wholeNumber("settings-idle", 0, 1440, "The idle minutes"),
    wholeNumber("settings-attempts", 0, 100, "The failed sign-ins"),
    wholeNumber("settings-lock", 1, 1440, "The lock minutes"),
    wholeNumber("settings-keep", 0, 3650, "The history days"),
    wholeNumber("settings-runs", 0, 1000, "The runs kept"),
    wholeNumber("settings-preview", 0, 5000, "The preview rows"),
    wholeNumber("settings-maxrows", 0, 10000000, "The row limit"),
    wholeNumber("settings-workers", 1, 16, "The workers"),
    wholeNumber("settings-queue", 1, 100, "The queue limit"),
    wholeNumber("settings-queuewait", 1, 600, "The queue wait"),
    wholeNumber("settings-timeout", 1, 3600, "The run timeout"),
    wholeNumber("settings-max-timeout", 1, 3600, "The maximum run timeout"),
    wholeNumber("settings-peruser", 1, 16, "The jobs per account"),
    wholeNumber("settings-audit", 0, 3650, "The activity log days")
  ];
  for (const box of boxes) {
    if (!box.ok) {
      setStatus(status, box.message, "bad");
      return;
    }
  }
  const [idle, attempts, lock, keep, runs, preview, maxRows, workers, queueLimit, queueWait, timeout, maxTimeout, perUser, audit] = boxes.map((box) => box.value);
  if (maxTimeout < timeout) {
    setStatus(status, "The maximum run timeout must be at least the default run timeout.", "bad");
    return;
  }
  const previousWeekStart = state.settings.weekStart;
  try {
    const settingsPayload = {
      idle_minutes: idle,
      signin_attempts: attempts,
      signin_lock_minutes: lock,
      keep_days: keep,
      keep_runs: runs,
      preview_rows: preview,
      max_rows: maxRows,
      timeout_seconds: timeout,
      max_timeout_seconds: maxTimeout,
      retry_disabled: !byId("settings-retry").checked,
      max_workers: workers,
      queue_limit: queueLimit,
      max_queue_wait_seconds: queueWait,
      max_per_user: perUser,
      audit_days: audit,
      company_name: byId("settings-company").value.trim(),
      help_email: byId("settings-help").value.trim(),
      support_url: byId("settings-support").value.trim(),
      week_start: byId("settings-week-start").value,
      audit_forward_enabled: byId("settings-audit-forward").checked,
      audit_syslog_addr: byId("settings-audit-syslog").value.trim(),
      audit_syslog_tls: byId("settings-audit-syslog-tls").checked,
      audit_syslog_ca_file: byId("settings-audit-syslog-ca").value.trim(),
      audit_syslog_cert_file: byId("settings-audit-syslog-cert").value.trim(),
      audit_syslog_key_file: byId("settings-audit-syslog-key").value.trim(),
      audit_webhook_url: byId("settings-audit-webhook").value.trim(),
      audit_webhook_allow_http: byId("settings-audit-webhook-http").checked
    };
    const auditSecret = byId("settings-audit-webhook-secret").value;
    if (auditSecret !== "") settingsPayload.audit_webhook_secret = auditSecret;
    await api("/api/settings", settingsPayload);
    await loadState(editing.connectionId, editing.scriptId);
    if (state.settings.weekStart !== previousWeekStart) {
      renderSummary();
      summaryChanged();
    }
    setStatus(status, "Saved. " + (idle > 0
      ? "A browser is signed out after " + idle + " minutes without use."
      : "Automatic sign-out is off."), "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
  }
});

byId("audit-clear").addEventListener("click", async (event) => {
  event.preventDefault();
  const status = byId("audit-status");
  if (!window.confirm("Clear the activity log? Earlier entries cannot be restored. The clear action is recorded as a new signed entry.")) return;
  const button = event.currentTarget;
  button.disabled = true;
  setStatus(status, "Clearing…");
  try {
    await api("/api/audit/clear", {});
    state.audit = [];
    renderAudit();
    setStatus(status, "The activity log is empty.", "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
  } finally {
    button.disabled = false;
  }
});

const supportDialog = byId("support-dialog");
byId("support-open").addEventListener("click", openSupport);
byId("support-close").addEventListener("click", closeSupport);
byId("support-copy").addEventListener("click", () =>
  copyText(supportCopyText(), byId("support-copy"), byId("support-preview"))
);
supportDialog.addEventListener("close", restoreSupportFocus);
supportDialog.addEventListener("cancel", (event) => {
  event.preventDefault();
  closeSupport();
});
supportDialog.addEventListener("keydown", (event) => {
  if (event.key === "Escape") {
    event.preventDefault();
    closeSupport();
    return;
  }
  if (event.key !== "Tab") return;
  const items = supportFocusableItems(supportDialog);
  if (items.length === 0) {
    event.preventDefault();
    return;
  }
  const first = items[0];
  const last = items[items.length - 1];
  const active = document.activeElement;
  if (event.shiftKey && (active === first || !supportDialog.contains(active))) {
    event.preventDefault();
    last.focus();
  } else if (!event.shiftKey && (active === last || !supportDialog.contains(active))) {
    event.preventDefault();
    first.focus();
  }
});
supportDialog.addEventListener("pointerdown", (event) => {
  supportPointerDownTarget = event.target;
});
supportDialog.addEventListener("click", (event) => {
  const downTarget = supportPointerDownTarget;
  supportPointerDownTarget = null;
  if (event.target !== supportDialog) return;
  // A text drag that started inside the dialog must not dismiss it.
  if (downTarget && downTarget !== supportDialog) return;
  const selection = window.getSelection ? window.getSelection() : null;
  if (selection && !selection.isCollapsed && String(selection).trim() !== "") return;
  closeSupport();
});

byId("backup-passphrase").addEventListener("input", updateBackupPassphraseStrength);

byId("backup-passphrase-generate").addEventListener("click", () => {
  const input = byId("backup-passphrase");
  if (!input) return;
  input.value = generateBackupPassphrase();
  setSecretVisibility("backup-passphrase", true);
  const hint = byId("backup-passphrase-strength");
  if (hint) {
    hint.textContent = "Strong passphrase generated. Copy it now — it cannot be recovered.";
    hint.className = "field-hint backup-strength good";
  }
  input.focus();
  input.select();
});

byId("backup-restore-pick").addEventListener("change", updateRestoreSelection);
byId("backup-restore-confirm").addEventListener("change", updateRestoreSelection);
byId("backup-restore-passphrase").addEventListener("input", updateRestoreSelection);

byId("settings-backup").addEventListener("click", async () => {
  const status = byId("backup-status");
  setStatus(status, "Creating backup…");
  try {
    const passphrase = byId("backup-passphrase").value;
    const answer = await api("/api/backup", passphrase ? { passphrase } : {});
    if (answer.at) state.lastBackup = answer.at;
    if (answer.path) {
      const name = answer.path.split(/[\\/]/).pop();
      state.backups = [{ name, at: answer.at || state.lastBackup || "", encrypted: Boolean(answer.encrypted) }, ...(state.backups || []).filter((b) => b.name !== name)];
    }
    byId("backup-passphrase").value = "";
    setSecretVisibility("backup-passphrase", false);
    renderLastBackup();
    setStatus(status, "Backup created" + (answer.encrypted ? " (encrypted)" : "") + ": " + answer.path, "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
  }
});

byId("settings-restore").addEventListener("click", async () => {
  const status = byId("backup-restore-status");
  const pick = byId("backup-restore-pick");
  const confirm = byId("backup-restore-confirm");
  const button = byId("settings-restore");
  const name = pick ? pick.value : "";
  if (!name) {
    setStatus(status, "Make a backup first, then restore it here.", "bad");
    return;
  }
  if (!confirm || !confirm.checked) {
    setStatus(status, "Tick the confirmation box before restoring.", "bad");
    return;
  }
  const item = restoreBackupItem(name);
  const encrypted = isEncryptedBackup(item);
  const passField = byId("backup-restore-passphrase");
  const restorePassphrase = passField ? passField.value : "";
  if (encrypted && restorePassphrase.trim() === "") {
    setStatus(status, "This backup is encrypted. Enter its passphrase.", "bad");
    return;
  }
  setStatus(status, "Restoring…");
  button.disabled = true;
  button.setAttribute("aria-busy", "true");
  try {
    await api("/api/backup/restore", restorePassphrase ? { name, passphrase: restorePassphrase } : { name });
    // The restore ends every session, this one too. The sign-in page takes
    // the next step, with the password from the restored backup.
    window.location.href = "/login";
  } catch (error) {
    setStatus(status, error.message, "bad");
    button.removeAttribute("aria-busy");
    updateRestoreSelection();
  }
});

byId("settings-audit-test").addEventListener("click", async () => {
  const status = byId("settings-audit-status");
  const button = byId("settings-audit-test");
  if (button.disabled) return;
  button.disabled = true;
  button.setAttribute("aria-busy", "true");
  setStatus(status, "Sending a test event…");
  try {
    await api("/api/audit/forward/test", {});
    setStatus(status, "The test event was sent.", "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
  } finally {
    button.removeAttribute("aria-busy");
    updateAuditForwardUI();
  }
});

byId("diagnostics-refresh").addEventListener("click", async () => {
  const status = byId("diagnostics-status");
  const button = byId("diagnostics-refresh");
  const feedback = byId("diagnostics-feedback");
  const list = byId("diagnostics-list");
  if (button.disabled) return;
  button.disabled = true;
  button.classList.add("is-loading");
  button.setAttribute("aria-busy", "true");
  button.textContent = "Checking…";
  if (list) list.setAttribute("aria-busy", "true");
  if (feedback) {
    feedback.textContent = "Checking mongosh, data folder and port…";
    feedback.className = "field-hint";
  }
  setStatus(status, "Checking…");
  try {
    state.diagnostics = await api("/api/diagnostics", {});
    state.diagnosticsCheckedAt = new Date().toISOString();
    renderDiagnostics();
    if (feedback) {
      const report = state.diagnostics || {};
      feedback.textContent = report.ok ? "Checks updated: all passed." : "Checks updated: attention needed.";
      feedback.className = "field-hint " + (report.ok ? "feedback-good" : "feedback-warn");
    }
  } catch (error) {
    setStatus(status, error.message, "bad");
    if (feedback) {
      feedback.textContent = "Check failed: " + error.message;
      feedback.className = "field-hint feedback-bad";
    }
  } finally {
    button.disabled = false;
    button.classList.remove("is-loading");
    button.removeAttribute("aria-busy");
    button.textContent = "Check again";
    if (list) list.removeAttribute("aria-busy");
  }
});

byId("user-new").addEventListener("click", () => openUserForm(null));
byId("users-search").addEventListener("input", renderUsers);
byId("users-filter").addEventListener("change", renderUsers);
byId("sources-search").addEventListener("input", renderSources);
byId("sources-filter").addEventListener("change", renderSources);
byId("history-search").addEventListener("input", renderHistory);
byId("history-filter").addEventListener("change", renderHistory);

// --- groups -------------------------------------------------------------

byId("group-new").addEventListener("click", () => openGroupForm(null));
byId("groups-search").addEventListener("input", renderGroups);
byId("groups-filter").addEventListener("change", renderGroups);

byId("group-form-close").addEventListener("click", () => {
  byId("group-form-card").classList.add("hidden");
  editing.group = "";
  setStatus(byId("group-form-status"), "");
});

byId("group-save").addEventListener("click", async () => {
  const status = byId("group-form-status");
  const name = byId("group-name").value.trim();
  if (!name) {
    setStatus(status, "Give the group a name.", "bad");
    byId("group-name").focus();
    return;
  }
  const users = pickedGroupUsers();
  if (!users.length) {
    setStatus(status, "Tick at least one account for the group.", "bad");
    return;
  }
  try {
    await api("/api/group", { name, original: editing.group, users });
    await loadState(editing.connectionId, editing.scriptId);
    // A save ends the edit: close the form and say so where the list is.
    byId("group-form-card").classList.add("hidden");
    editing.group = "";
    setStatus(byId("group-status"), "Saved the group " + name + ".", "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
  }
});

byId("user-form-close").addEventListener("click", () => {
  byId("user-form-card").classList.add("hidden");
  editing.username = "";
  setStatus(byId("user-form-status"), "");
});

byId("user-save").addEventListener("click", async () => {
  // Every answer about this form stays in the form, beside the boxes.
  const formStatus = byId("user-form-status");
  const username = byId("user-name").value.trim();
  if (!username) {
    setStatus(formStatus, "Give the user a username.", "bad");
    byId("user-name").focus();
    return;
  }
  const password = byId("user-pass").value;
  const existing = state.users.some((u) => u.username.toLowerCase() === username.toLowerCase());
  if (!existing && !password) {
    setStatus(formStatus, "A new account needs a password.", "bad");
    byId("user-pass").focus();
    return;
  }
  const groups = pickedGroups();
  if (!groups.length) {
    setStatus(formStatus, "Tick at least one group.", "bad");
    return;
  }
  try {
    await api("/api/user", {
      username,
      original: editing.username,
      password,
      role: byId("user-role").value,
      active: byId("user-active").checked,
      groups
    });
    await loadState(editing.connectionId, editing.scriptId);
    // A save ends the edit: close the form and say so where the list is, so
    // the next step is the table, not the same boxes again.
    byId("user-form-card").classList.add("hidden");
    editing.username = "";
    setStatus(byId("user-status"),
      password
        ? "Saved “" + username + "”. " + username + " signs in with that password and chooses a new one."
        : "Saved “" + username + "”. ",
      "good");
  } catch (error) {
    setStatus(formStatus, error.message, "bad");
  }
});

// --- profile -----------------------------------------------------------

byId("profile-save").addEventListener("click", async () => {
  const status = byId("profile-status");
  const next = byId("profile-new").value;
  if (next.length < 8) {
    setStatus(status, "Use at least 12 characters.", "bad");
    return;
  }
  if (next !== byId("profile-confirm").value) {
    setStatus(status, "The two passwords do not match.", "bad");
    return;
  }
  const save = byId("profile-save");
  save.disabled = true;
  setStatus(status, "Saving…");
  try {
    await api("/api/password", {
      current_password: byId("profile-current").value,
      new_password: next,
      confirm_password: next
    });
    byId("profile-current").value = "";
    byId("profile-new").value = "";
    byId("profile-confirm").value = "";
    setStatus(status, "Password saved. Use it at the next sign-in.", "good");
    if (state.mustChange) setTimeout(() => window.location.reload(), 900);
  } catch (error) {
    setStatus(status, error.message, "bad");
  } finally {
    save.disabled = false;
  }
});

byId("profile-password").addEventListener("click", () => {
  byId("password-form").reset();
  setStatus(byId("password-status"), "");
  setPasswordGate(true, false);
});

byId("password-cancel").addEventListener("click", () => {
  setPasswordGate(false, false);
});

byId("who-signout").addEventListener("click", async () => {
  try {
    await api("/api/logout", {});
  } catch (error) {
    // the redirect below is what matters, whether or not the call landed
  }
  window.location.href = "/login";
});

byId("password-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const status = byId("password-status");
  const newPassword = byId("password-new").value;
  if (newPassword.length < 12) {
    setStatus(status, "Use at least 12 characters.", "bad");
    return;
  }
  if (newPassword !== byId("password-confirm").value) {
    setStatus(status, "The two passwords do not match.", "bad");
    return;
  }
  const save = byId("password-save");
  save.disabled = true;
  setStatus(status, "Saving…");
  try {
    await api("/api/password", {
      current_password: byId("password-current").value,
      new_password: newPassword,
      confirm_password: newPassword
    });
    if (state.mustChange) {
      setStatus(status, "Password changed. Reloading…", "good");
      setTimeout(() => window.location.reload(), 900);
      return;
    }
    byId("password-form").reset();
    setStatus(status, "Password changed.", "good");
    save.disabled = false;
    setTimeout(() => setPasswordGate(false, false), 900);
  } catch (error) {
    setStatus(status, error.message, "bad");
    save.disabled = false;
  }
});

// --- shape and the value search ---------------------------------------

// The Shape card reads a sample of one collection and shows what is in it: the
// diagram, the definition and a filter built by clicking. No model, no guess:
// every line comes from the documents that were read.
// sort holds the optional order by: a field path, and 1 for A to Z or -1 for
// Z to A. An empty path means no order.
const shapeState = { data: null, rows: [], sort: { path: "", dir: 1 }, limit: "", mode: "search" };
const summaryState = {
  groups: [], metrics: [], columns: [], script: "",
  sortKey: "", sortDir: -1, limit: 1000, useFilters: true,
  seq: 0, timer: null, configError: false, previewed: false
};
const SUMMARY_METRICS = [["count", "Count rows"], ["sum", "Sum"], ["avg", "Average"], ["min", "Minimum"], ["max", "Maximum"]];

// The operators of a row depend on the type of its field.
const SHAPE_OPERATORS = {
  text: [["is", "is"], ["not", "is not"], ["contains", "contains"], ["starts", "starts with"], ["empty", "is empty"]],
  choice: [["is", "is"], ["not", "is not"]],
  number: [["is", "is"], ["gt", "greater than"], ["lt", "less than"], ["not", "is not"]],
  date: [["on", "on"], ["after", "after"], ["before", "before"]],
  boolean: [["is", "is true"], ["not", "is false"]],
  list: [["has", "contains"]]
};

function setShapeStatus(text, kind) {
  setStatus(byId("shape-status"), text, kind || "");
}

function showShapeProblem(answer, fallback) {
  showHelpAnswer(byId("shape-status"), byId("shape-error-details"), byId("shape-error"), answer, fallback);
}

function fillPicker(node, values, empty, wanted) {
  node.replaceChildren();
  if (!values.length) {
    node.append(option("", empty));
    node.disabled = true;
    refreshSearchable(node);
    return;
  }
  node.disabled = false;
  for (const value of values) node.append(option(value, value));
  node.value = wanted && values.includes(wanted) ? wanted : values[0];
  refreshSearchable(node);
}

async function loadShapeDatabases() {
  const connection = currentConnection();
  const dbNode = byId("shape-db");
  shapeState.data = null;
  shapeState.rows = [];
  byId("shape-body").classList.add("hidden");
  if (!connection) {
    fillPicker(dbNode, [], "No data source yet", "");
    fillPicker(byId("shape-coll"), [], "No collection yet", "");
    return;
  }
  try {
    const answer = await api("/api/shape/browse", { connection_id: connection.id, database: "" });
    if (!answer.ok) {
      showShapeProblem(answer, "Cannot list the databases.");
      return;
    }
    clearHelpDetails(byId("shape-error-details"), byId("shape-error"));
    fillPicker(dbNode, answer.databases, "No database", connection.database || "");
    setShapeStatus("");
    await loadShapeCollections();
  } catch (error) {
    const data = error.data || {};
    showShapeProblem(data.error ? data : { error: error.message }, "Cannot list the databases.");
  }
}

async function loadShapeCollections() {
  const connection = currentConnection();
  const database = byId("shape-db").value;
  const collNode = byId("shape-coll");
  if (!connection || !database) {
    fillPicker(collNode, [], "Pick a database", "");
    return;
  }
  try {
    const answer = await api("/api/shape/browse", { connection_id: connection.id, database });
    if (!answer.ok) {
      showShapeProblem(answer, "Cannot list the collections.");
      return;
    }
    clearHelpDetails(byId("shape-error-details"), byId("shape-error"));
    fillPicker(collNode, answer.collections, "No collection in this database", "");
    setShapeStatus(answer.collections.length ? "" : "This database has no collection yet.");
  } catch (error) {
    const data = error.data || {};
    showShapeProblem(data.error ? data : { error: error.message }, "Cannot list the collections.");
  }
}

async function readShape() {
  const connection = currentConnection();
  const database = byId("shape-db").value;
  const collection = byId("shape-coll").value;
  if (!connection) {
    setShapeStatus("Pick a data source first.", "bad");
    return;
  }
  if (!collection) {
    setShapeStatus("Pick a collection first.", "bad");
    return;
  }
  const button = byId("shape-read");
  button.disabled = true;
  setShapeStatus("Reading a sample…");
  try {
    const answer = await api("/api/shape", {
      connection_id: connection.id, database, collection, size: 1000
    });
    if (!answer.ok) {
      showShapeProblem(answer, "Cannot read this collection.");
      return;
    }
    clearHelpDetails(byId("shape-error-details"), byId("shape-error"));
    shapeState.data = answer.shape;
    shapeState.rows = [];
    shapeState.sort = { path: "", dir: 1 };
    shapeState.limit = "";
    byId("filter-limit").value = "";
    resetSummaryState();
    renderShape();
    setShapeStatus("Read from a sample. Nothing was changed on the server.", "good");
  } catch (error) {
    const data = error.data || {};
    showShapeProblem(data.error ? data : { error: error.message }, "Cannot read this collection.");
  } finally {
    button.disabled = false;
  }
}

function renderShape() {
  const shape = shapeState.data;
  byId("shape-body").classList.remove("hidden");

  const parts = ["Sampled " + shape.sampled.toLocaleString() + " of " +
    shape.total.toLocaleString() + " documents"];
  if (shape.shapes > 1) parts.push(shape.shapes + " different shapes");
  byId("shape-note").textContent = parts.join(" · ") +
    ". A field can be missing from a sample; read it again for a bigger one.";

  byId("shape-ddl").textContent = shape.ddl;

  byId("shape-map-count").textContent = shape.blocks.length +
    (shape.blocks.length === 1 ? " block" : " blocks");
  setMapOpen(true);

  const map = byId("shape-map");
  map.replaceChildren();
  for (const block of shape.blocks) {
    const box = document.createElement("div");
    box.className = "shape-box" + (block.kind === "collection" ? "" : " child");
    const name = document.createElement("strong");
    name.textContent = block.name;
    const kind = document.createElement("span");
    kind.className = "hint";
    kind.textContent = block.kind === "collection"
      ? "collection"
      : block.parent + " → " + (block.kind === "list" ? "array of objects" : "object");
    box.append(name, kind);
    map.append(box);
  }

  renderShapeFields();
  renderSortChoices();
  renderFilterRows();
  renderSummary();
  setShapeMode("search");
  refreshSummaryScript();
}

// renderSortChoices gives the order by menu the fields of this collection, so
// the person picks a name the query can use. It is optional and starts empty.
function renderSortChoices() {
  const select = byId("filter-sort-field");
  const fields = shapeFields();
  select.replaceChildren(option("", "no order"));
  for (const field of fields) select.append(option(field.path, field.path + "  ·  " + field.type));
  // A field read before can be gone from a new sample.
  const known = fields.some((field) => field.path === shapeState.sort.path);
  if (!known) shapeState.sort.path = "";
  select.value = shapeState.sort.path;
  refreshSearchable(select);
  byId("filter-sort-dir").value = String(shapeState.sort.dir);
}

// The diagram opens again after each read, and the arrow hides it when the
// page needs the room.
function setMapOpen(open) {
  byId("shape-map-wrap").classList.toggle("closed", !open);
  const button = byId("shape-map-toggle");
  button.textContent = (open ? "▾" : "▸") + " Diagram";
  button.setAttribute("aria-expanded", open ? "true" : "false");
}

function toggleMap() {
  setMapOpen(byId("shape-map-wrap").classList.contains("closed"));
}

// The page can be opened over plain http on a local network, where the
// clipboard API is not there. The old copy command is the fallback. The button
// says what happened, so the page needs no message for it.
async function copyText(text, button, node) {
  const flash = (label, ms) => {
    if (button.dataset.label === undefined) button.dataset.label = button.textContent;
    button.textContent = label;
    clearTimeout(button.flashTimer);
    button.flashTimer = setTimeout(() => {
      button.textContent = button.dataset.label;
    }, ms);
  };
  // Last help: mark the text, so Ctrl+C copies it.
  const mark = () => {
    if (!node) return;
    if (node.tagName === "TEXTAREA") {
      node.focus();
      node.select();
      return;
    }
    const range = document.createRange();
    range.selectNodeContents(node);
    const selection = window.getSelection();
    selection.removeAllRanges();
    selection.addRange(range);
  };
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      flash("Copied", 1400);
      return;
    } catch (error) {
      // Fall through to the old way.
    }
  }
  // The old copy command needs the text in the page, so the box sits on the
  // page, not off it, and it is invisible.
  const area = document.createElement("textarea");
  area.value = text;
  area.setAttribute("aria-hidden", "true");
  area.style.position = "fixed";
  area.style.top = "0";
  area.style.left = "0";
  area.style.width = "1px";
  area.style.height = "1px";
  area.style.padding = "0";
  area.style.border = "0";
  area.style.opacity = "0";
  document.body.append(area);
  area.focus();
  // The old command can refuse once and work on the next try, so it gets two.
  let ok = false;
  for (let attempt = 0; attempt < 2 && !ok; attempt++) {
    area.select();
    area.setSelectionRange(0, text.length);
    try {
      ok = document.execCommand("copy");
    } catch (error) {
      ok = false;
    }
  }
  area.remove();
  if (ok) {
    flash("Copied", 1400);
    return;
  }
  mark();
  flash("Press Ctrl+C", 4000);
}

function renderShapeFields() {
  const table = byId("shape-fields");
  table.replaceChildren();

  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const label of ["Field", "Type", "Filled", "Note"]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    headRow.append(cell);
  }
  head.append(headRow);
  table.append(head);

  const body = document.createElement("tbody");
  for (const field of shapeState.data.fields) {
    const row = document.createElement("tr");
    // An object has no value of its own: its fields are the ones to search.
    const usable = field.kind !== "object";
    if (usable) {
      row.className = "pick-row";
      row.title = "Use this field in the search";
    }

    const path = document.createElement("td");
    path.textContent = field.path;
    const type = document.createElement("td");
    type.textContent = field.type;
    const filled = document.createElement("td");
    filled.textContent = field.label + (field.filled < 100 ? " · " + field.filled + "%" : "");
    const note = document.createElement("td");
    note.textContent = field.note || (field.samples && field.samples.length ? field.samples.join(", ") : "");
    row.append(path, type, filled, note);

    if (usable) row.addEventListener("click", () => addFilterRow(field.path));
    body.append(row);
  }
  table.append(body);
}

function shapeFields() {
  return shapeState.data ? shapeState.data.fields.filter((f) => f.kind !== "object") : [];
}

function shapeField(path) {
  return shapeState.data ? shapeState.data.fields.find((f) => f.path === path) : null;
}

function addFilterRow(path) {
  const fields = shapeFields();
  if (!fields.length) return;
  const wanted = fields.find((f) => f.path === path) || fields[0];
  shapeState.rows.push({ path: wanted.path, operator: "is", value: "" });
  renderFilterRows();
  summaryConditionsChanged();
  const inputs = byId("filter-rows").querySelectorAll("input");
  if (inputs.length) inputs[inputs.length - 1].focus();
}

function sampleHint(field) {
  if (field.samples && field.samples.length) return field.samples[0];
  return field.kind === "date" ? "2026-01-31" : "value";
}

function renderFilterRows() {
  const host = byId("filter-rows");
  host.replaceChildren();
  const fields = shapeFields();

  shapeState.rows.forEach((row, index) => {
    const line = document.createElement("div");
    line.className = "filter-row";

    const fieldSelect = document.createElement("select");
    fieldSelect.setAttribute("aria-label", "Field");
    for (const field of fields) fieldSelect.append(option(field.path, field.path + "  ·  " + field.type));
    fieldSelect.value = row.path;

    const field = fields.find((f) => f.path === row.path) || null;
    const choices = SHAPE_OPERATORS[(field && field.kind) || "text"] || SHAPE_OPERATORS.text;
    if (!choices.some((pair) => pair[0] === row.operator)) row.operator = choices[0][0];

    const operatorSelect = document.createElement("select");
    operatorSelect.setAttribute("aria-label", "Operator");
    for (const pair of choices) operatorSelect.append(option(pair[0], pair[1]));
    operatorSelect.value = row.operator;

    const value = document.createElement("input");
    value.placeholder = field ? sampleHint(field) : "value";
    value.value = row.value;
    if (field && field.kind === "date") value.type = "date";
    if (field && field.kind === "number") value.inputMode = "decimal";
    value.disabled = row.operator === "empty";
    if (field && field.kind === "choice" && field.choices && field.choices.length) {
      const list = document.createElement("datalist");
      list.id = "filter-values-" + index;
      for (const choice of field.choices) list.append(option(choice, choice));
      value.setAttribute("list", list.id);
      line.append(list);
    }

    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "mini ghost";
    remove.textContent = "Remove";

    fieldSelect.addEventListener("change", () => {
      row.path = fieldSelect.value;
      row.value = "";
      row.operator = "is";
      renderFilterRows();
      summaryConditionsChanged();
    });
    operatorSelect.addEventListener("change", () => {
      row.operator = operatorSelect.value;
      renderFilterRows();
      summaryConditionsChanged();
    });
    value.addEventListener("input", () => {
      row.value = value.value;
      updateFilterCode();
      summaryConditionsChanged();
    });
    remove.addEventListener("click", () => {
      shapeState.rows.splice(index, 1);
      renderFilterRows();
      summaryConditionsChanged();
    });

    line.append(fieldSelect, operatorSelect, value, remove);
    host.append(line);
    upgradeSearchable(fieldSelect, "Search a field");
    refreshSearchable(fieldSelect);
  });

  updateFilterCode();
  summaryUpdateFilterCount();
}

function escapeRegex(text) {
  return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

// filterLiteral turns one row into the value MongoDB expects for that type.
function filterLiteral(field, row) {
  const text = row.value;
  if (row.operator === "empty") return '{ $in: [null, ""] }';

  if (field.kind === "number") {
    const number = Number(text);
    if (text === "" || !isFinite(number)) return "null";
    if (row.operator === "gt") return "{ $gt: " + number + " }";
    if (row.operator === "lt") return "{ $lt: " + number + " }";
    if (row.operator === "not") return "{ $ne: " + number + " }";
    return String(number);
  }
  if (field.kind === "date") {
    const day = text || "1970-01-01";
    const start = 'ISODate("' + day + 'T00:00:00Z")';
    if (row.operator === "after") return "{ $gte: " + start + " }";
    if (row.operator === "before") return "{ $lt: " + start + " }";
    const next = new Date(day + "T00:00:00Z");
    next.setUTCDate(next.getUTCDate() + 1);
    const end = 'ISODate("' + next.toISOString().slice(0, 10) + 'T00:00:00Z")';
    return "{ $gte: " + start + ", $lt: " + end + " }";
  }
  if (field.kind === "boolean") return row.operator === "not" ? "false" : "true";
  if (row.operator === "contains") return '{ $regex: "' + escapeRegex(text) + '", $options: "i" }';
  if (row.operator === "starts") return '{ $regex: "^' + escapeRegex(text) + '", $options: "i" }';
  if (row.operator === "not") return "{ $ne: " + JSON.stringify(text) + " }";
  return JSON.stringify(text);
}

function filterClauses() {
  const clauses = [];
  for (const row of shapeState.rows) {
    const field = shapeField(row.path);
    if (!field || field.kind === "object") continue;
    if (row.operator !== "empty" && row.operator !== "not" && !row.value) continue;
    clauses.push(JSON.stringify(row.path) + ": " + filterLiteral(field, row));
  }
  return clauses;
}

// filterQueryText writes the object the rows build. One row is one line; more
// rows become a list under AND or OR.
function filterQueryText(clauses) {
  if (clauses.length === 1) return "{ " + clauses[0] + " }";
  const join = byId("filter-join").value || "$and";
  const body = clauses.map((clause) => "{ " + clause + " }").join(",\n    ");
  return "{\n  " + join + ": [\n    " + body + "\n  ]\n}";
}

// filterScript is the code the Run button already runs, so the Shape card adds
// no second way to read a database.
function filterScript() {
  const shape = shapeState.data;
  const clauses = filterClauses();
  const lines = [
    "// " + shape.database + "." + shape.collection + " — from a sample of " + shape.sampled.toLocaleString() + " documents",
    "// Change a value, or add a field, then run it to make the Excel file.",
    // mongosh starts in the database of the connection string, which may be
    // another one. Name the database here, or the query reads nothing.
    "const database = db.getSiblingDB(" + JSON.stringify(shape.database) + ");"
  ];
  // A filter of its own has a name, so the query can be read and changed
  // without counting brackets inside the find() call.
  let target = "{}";
  if (clauses.length) {
    lines.push("const query = " + filterQueryText(clauses) + ";");
    target = "query";
  }
  lines.push("const rows = database.getCollection(" + JSON.stringify(shape.collection) + ")");
  lines.push("  .find(" + target + ", { _id: 0 })");
  // The order comes before the optional limit, so a chosen limit keeps the
  // first rows of the order. With no limit chosen, the export has every row;
  // the preview row count is a setting and does not belong in the script.
  if (shapeState.sort.path) {
    lines.push("  .sort({ " + JSON.stringify(shapeState.sort.path) + ": " + shapeState.sort.dir + " })");
  }
  if (shapeState.limit) {
    lines.push("  .limit(" + Number(shapeState.limit) + ")");
  }
  lines.push("  .toArray();");
  lines.push("");
  lines.push("emit(rows);");
  return lines.join("\n");
}

function updateFilterCode() {
  byId("filter-code").textContent = shapeState.data ? filterScript() : "";
}

function useFilterInExport() {
  if (!shapeState.data) return;
  byId("script-code").value = filterScript();
  editing.scriptId = "";
  byId("script-select").value = "";
  byId("script-name").value = shapeState.data.collection + " — search";
  syncScriptShare();
  updateTarget();
  byId("script-code").scrollIntoView({ block: "center", behavior: "smooth" });
  setShapeStatus("The search is in the Script box. Press Run and make the Excel file, and save the script to use it again.", "good");
}

// --- Summarize mode ---------------------------------------------------

function shapeFieldInArray(path) {
  if (!shapeState.data) return false;
  return shapeState.data.fields.some((field) => field.kind === "list" &&
    (path === field.path || path.startsWith(field.path + ".")));
}

function summaryGroupFields() {
  if (!shapeState.data) return [];
  return shapeState.data.fields.filter((field) =>
    ["text", "choice", "boolean", "date"].includes(field.kind) &&
    !shapeFieldInArray(field.path));
}

function summaryNumericFields() {
  if (!shapeState.data) return [];
  return shapeState.data.fields.filter((field) =>
    field.kind === "number" && !shapeFieldInArray(field.path));
}

function resetSummaryState() {
  clearTimeout(summaryState.timer);
  summaryState.timer = null;
  summaryState.seq++;
  summaryState.columns = [];
  summaryState.script = "";
  summaryState.sortKey = "";
  summaryState.sortDir = -1;
  summaryState.limit = 1000;
  summaryState.useFilters = true;
  summaryState.configError = false;
  summaryState.previewed = false;
  const fields = summaryGroupFields();
  const preferred = fields.find((field) => field.path !== "_id" && field.kind === "choice") ||
    fields.find((field) => field.path !== "_id" && field.kind === "text") ||
    fields.find((field) => field.kind === "date") ||
    fields.find((field) => field.kind === "boolean") ||
    fields[0] || null;
  summaryState.groups = preferred
    ? [{ path: preferred.path, bucket: preferred.kind === "date" ? "day" : "" }]
    : [];
  summaryState.metrics = [{ op: "count", path: "" }];
  const useFilters = byId("summary-use-filters");
  if (useFilters) useFilters.checked = true;
  const limit = byId("summary-limit");
  if (limit) limit.value = "1000";
  const dir = byId("summary-sort-dir");
  if (dir) dir.value = "-1";
  const status = byId("summary-status");
  if (status) setStatus(status, "");
  const details = byId("summary-error-details");
  if (details) clearHelpDetails(details, byId("summary-error"));
  const note = byId("summary-note");
  if (note) {
    note.classList.add("hidden");
    note.textContent = "";
  }
  const table = byId("summary-preview-table");
  if (table) table.replaceChildren();
  const code = byId("summary-code");
  if (code) code.textContent = "";
}

function summaryUpdateFilterCount() {
  const node = byId("summary-filter-count");
  if (!node) return;
  if (!shapeState.data) {
    node.textContent = "";
    return;
  }
  const active = shapeState.rows.filter((row) => {
    const field = shapeField(row.path);
    if (!field || field.kind === "object") return false;
    return row.operator === "empty" || row.operator === "not" || row.value !== "";
  });
  node.textContent = active.length
    ? active.length + " Search condition" + (active.length === 1 ? "" : "s") + " ready."
    : "No Search conditions set.";
}

function summaryConditionsChanged() {
  summaryUpdateFilterCount();
  if (!shapeState.data || !summaryState.useFilters) return;
  summaryChanged();
}

function summarySetActions() {
  byId("summary-use").disabled = !summaryState.script;
  byId("summary-preview").disabled = !summaryState.groups.length || !summaryState.metrics.length;
}

function weekStartLabel(value) {
  return value === "sunday" ? "Sunday" : value === "saturday" ? "Saturday" : "Monday";
}

function renderSummary() {
  const weekHint = byId("summary-week-hint");
  if (weekHint) {
    weekHint.textContent = "Date groups use UTC boundaries. A week starts on " +
      weekStartLabel(state.settings.weekStart) + " at 00:00 UTC.";
  }
  summaryUpdateFilterCount();
  renderSummaryGroups();
  renderSummaryMetrics();
  renderSummarySort();
  summarySetActions();
}

function renderSummaryGroups() {
  const host = byId("summary-groups");
  host.replaceChildren();
  const fields = summaryGroupFields();
  if (!fields.length) {
    const hint = document.createElement("p");
    hint.className = "hint";
    hint.textContent = "This sample has no text, choice, boolean or date field outside an array to group by.";
    host.append(hint);
  }
  summaryState.groups.forEach((group, index) => {
    let field = fields.find((item) => item.path === group.path) || null;
    if (!field && fields.length) {
      field = fields[0];
      group.path = field.path;
      group.bucket = field.kind === "date" ? "day" : "";
    }
    if (field && field.kind === "date" && !["day", "week", "month"].includes(group.bucket)) group.bucket = "day";
    if (!field || field.kind !== "date") group.bucket = "";

    const line = document.createElement("div");
    line.className = "summary-row";
    const fieldSelect = document.createElement("select");
    fieldSelect.setAttribute("aria-label", "Group field");
    for (const item of fields) fieldSelect.append(option(item.path, item.path + "  ·  " + item.type));
    fieldSelect.value = group.path;
    fieldSelect.disabled = !fields.length;

    const bucket = document.createElement("select");
    bucket.setAttribute("aria-label", "Date bucket in UTC");
    bucket.append(option("day", "UTC day"), option("week", "UTC week (" + weekStartLabel(state.settings.weekStart) + ")"), option("month", "UTC month"));
    bucket.value = group.bucket || "day";
    bucket.classList.toggle("hidden", !field || field.kind !== "date");

    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "mini ghost";
    remove.textContent = "Remove";
    remove.disabled = summaryState.groups.length <= 1;

    fieldSelect.addEventListener("change", () => {
      group.path = fieldSelect.value;
      const next = summaryGroupFields().find((item) => item.path === group.path);
      group.bucket = next && next.kind === "date" ? "day" : "";
      renderSummaryGroups();
      summaryChanged();
    });
    bucket.addEventListener("change", () => {
      group.bucket = bucket.value;
      summaryChanged();
    });
    remove.addEventListener("click", () => {
      if (summaryState.groups.length <= 1) return;
      summaryState.groups.splice(index, 1);
      renderSummaryGroups();
      summaryChanged();
    });

    line.append(fieldSelect, bucket, remove);
    host.append(line);
    upgradeSearchable(fieldSelect, "Search a group field");
    refreshSearchable(fieldSelect);
  });
  byId("summary-group-add").disabled = !fields.length || summaryState.groups.length >= 3;
}

function addSummaryGroup() {
  if (summaryState.groups.length >= 3) return;
  const fields = summaryGroupFields();
  if (!fields.length) return;
  const used = new Set(summaryState.groups.map((group) => group.path));
  const next = fields.find((field) => !used.has(field.path)) || fields[0];
  summaryState.groups.push({ path: next.path, bucket: next.kind === "date" ? "day" : "" });
  renderSummaryGroups();
  summaryChanged();
}

function renderSummaryMetrics() {
  const host = byId("summary-metrics");
  host.replaceChildren();
  const numeric = summaryNumericFields();
  summaryState.metrics.forEach((metric, index) => {
    if (!SUMMARY_METRICS.some((pair) => pair[0] === metric.op)) metric.op = "count";
    if (metric.op === "count") metric.path = "";
    else if (!numeric.some((field) => field.path === metric.path)) metric.path = numeric.length ? numeric[0].path : "";

    const line = document.createElement("div");
    line.className = "summary-row";
    const opSelect = document.createElement("select");
    opSelect.setAttribute("aria-label", "Metric");
    for (const pair of SUMMARY_METRICS) opSelect.append(option(pair[0], pair[1]));
    opSelect.value = metric.op;

    const fieldSelect = document.createElement("select");
    fieldSelect.setAttribute("aria-label", "Metric field");
    if (metric.op === "count") {
      fieldSelect.append(option("", "all rows"));
      fieldSelect.disabled = true;
    } else if (!numeric.length) {
      fieldSelect.append(option("", "no numeric field in this sample"));
      fieldSelect.disabled = true;
    } else {
      for (const field of numeric) fieldSelect.append(option(field.path, field.path + "  ·  " + field.type));
      fieldSelect.value = metric.path;
    }

    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "mini ghost";
    remove.textContent = "Remove";
    remove.disabled = summaryState.metrics.length <= 1;

    opSelect.addEventListener("change", () => {
      metric.op = opSelect.value;
      if (metric.op === "count") metric.path = "";
      else if (!numeric.some((field) => field.path === metric.path)) metric.path = numeric.length ? numeric[0].path : "";
      renderSummaryMetrics();
      summaryChanged();
    });
    fieldSelect.addEventListener("change", () => {
      metric.path = fieldSelect.value;
      summaryChanged();
    });
    remove.addEventListener("click", () => {
      if (summaryState.metrics.length <= 1) return;
      summaryState.metrics.splice(index, 1);
      renderSummaryMetrics();
      summaryChanged();
    });

    line.append(opSelect, fieldSelect, remove);
    host.append(line);
    if (!fieldSelect.disabled) {
      upgradeSearchable(fieldSelect, "Search a numeric field");
      refreshSearchable(fieldSelect);
    }
  });
  byId("summary-metric-add").disabled = summaryState.metrics.length >= 8;
}

function addSummaryMetric() {
  if (summaryState.metrics.length >= 8) return;
  summaryState.metrics.push({ op: "count", path: "" });
  renderSummaryMetrics();
  summaryChanged();
}

function renderSummarySort() {
  const select = byId("summary-sort-key");
  const dir = byId("summary-sort-dir");
  select.replaceChildren();
  const columns = summaryState.columns || [];
  if (!columns.length) {
    select.append(option("", "no sort"));
    select.disabled = true;
    dir.disabled = true;
    refreshSearchable(select);
    return;
  }
  select.disabled = false;
  dir.disabled = false;
  for (const column of columns) {
    const role = column.role === "metric" ? "metric" : "group";
    select.append(option(column.key, (column.label || column.key) + "  ·  " + role));
  }
  if (!columns.some((column) => column.key === summaryState.sortKey)) {
    const metric = columns.find((column) => column.role === "metric");
    summaryState.sortKey = metric ? metric.key : columns[0].key;
    summaryState.sortDir = metric ? -1 : 1;
  }
  select.value = summaryState.sortKey;
  dir.value = String(summaryState.sortDir);
  refreshSearchable(select);
}

function summarySpecForRequest() {
  const shape = shapeState.data;
  const filters = [];
  if (summaryState.useFilters) {
    for (const row of shapeState.rows) {
      const field = shapeField(row.path);
      if (!field || field.kind === "object") continue;
      filters.push({ path: row.path, kind: field.kind, operator: row.operator, value: row.value || "" });
    }
  }
  return {
    database: shape.database,
    collection: shape.collection,
    groups: summaryState.groups.map((group) => {
      const field = shapeField(group.path);
      return {
        path: group.path,
        kind: field ? field.kind : "",
        bucket: group.bucket || "",
        in_array: shapeFieldInArray(group.path)
      };
    }),
    metrics: summaryState.metrics.map((metric) => {
      if (metric.op === "count") return { op: "count", path: "", kind: "", in_array: false };
      const field = shapeField(metric.path);
      return {
        op: metric.op,
        path: metric.path,
        kind: field ? field.kind : "",
        in_array: shapeFieldInArray(metric.path)
      };
    }),
    filters,
    join: byId("filter-join").value || "$and",
    sort: summaryState.sortKey ? [{ key: summaryState.sortKey, dir: summaryState.sortDir }] : [],
    limit: Number(summaryState.limit) || 1000
  };
}

function summaryChanged() {
  if (!shapeState.data) return;
  summaryState.previewed = false;
  const note = byId("summary-note");
  note.classList.add("hidden");
  note.textContent = "";
  byId("summary-preview-table").replaceChildren();
  setStatus(byId("summary-status"), "");
  clearHelpDetails(byId("summary-error-details"), byId("summary-error"));
  summaryState.configError = false;
  summaryUpdateFilterCount();
  scheduleSummaryScript();
}

function scheduleSummaryScript() {
  clearTimeout(summaryState.timer);
  summaryState.timer = setTimeout(() => {
    summaryState.timer = null;
    refreshSummaryScript();
  }, 120);
}

async function refreshSummaryScript() {
  if (!shapeState.data) return false;
  const seq = ++summaryState.seq;
  if (!summaryState.groups.length || !summaryState.metrics.length) {
    summaryState.script = "";
    summaryState.columns = [];
    byId("summary-code").textContent = "// Pick a group field and a metric to build a summary.";
    renderSummarySort();
    summarySetActions();
    return false;
  }
  try {
    const connection = currentConnection();
    if (!connection) return false;
    const answer = await api("/api/shape/summary/script", {
      connection_id: connection.id,
      summary: summarySpecForRequest()
    });
    if (seq !== summaryState.seq) return false;
    summaryState.script = answer.script || "";
    summaryState.columns = answer.columns || [];
    byId("summary-code").textContent = summaryState.script;
    clearHelpDetails(byId("summary-error-details"), byId("summary-error"));
    if (summaryState.configError) {
      summaryState.configError = false;
      setStatus(byId("summary-status"), "");
    }
    renderSummarySort();
    summarySetActions();
    return Boolean(summaryState.script);
  } catch (error) {
    if (seq !== summaryState.seq) return false;
    const data = error && error.data && error.data.error ? error.data : { error: error.message || "request failed" };
    summaryState.script = "";
    summaryState.columns = [];
    summaryState.configError = true;
    byId("summary-code").textContent = "// " + (data.error || "Cannot build this summary.");
    renderSummarySort();
    summarySetActions();
    showHelpAnswer(byId("summary-status"), byId("summary-error-details"), byId("summary-error"), data, "Cannot build this summary.");
    return false;
  }
}

function renderSummaryTable(labels, rows, emptyNote) {
  const table = byId("summary-preview-table");
  table.replaceChildren();
  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const label of labels) {
    const cell = document.createElement("th");
    cell.textContent = label;
    headRow.append(cell);
  }
  head.append(headRow);
  table.append(head);
  const body = document.createElement("tbody");
  if (!rows.length) {
    const row = document.createElement("tr");
    const cell = document.createElement("td");
    cell.colSpan = Math.max(labels.length, 1);
    cell.textContent = emptyNote || "No rows matched this summary.";
    row.append(cell);
    body.append(row);
  }
  for (const values of rows) {
    const row = document.createElement("tr");
    for (const value of values) {
      const cell = document.createElement("td");
      cell.textContent = value === null || value === undefined ? "" : String(value);
      row.append(cell);
    }
    body.append(row);
  }
  table.append(body);
}

async function previewSummary() {
  if (!shapeState.data) return;
  const connection = currentConnection();
  if (!connection) {
    setStatus(byId("summary-status"), "Pick a data source first.", "bad");
    return;
  }
  if (!summaryState.groups.length) {
    setStatus(byId("summary-status"), "Pick at least one group field first.", "bad");
    return;
  }
  if (!summaryState.metrics.length) {
    setStatus(byId("summary-status"), "Pick at least one metric first.", "bad");
    return;
  }
  clearTimeout(summaryState.timer);
  summaryState.timer = null;
  // Make sure the script, column keys and default sort match the current
  // choices before the preview request. This call reads no data.
  const ready = await refreshSummaryScript();
  if (!ready) {
    summarySetActions();
    return;
  }
  clearTimeout(summaryState.timer);
  summaryState.timer = null;
  summaryState.seq++;
  byId("summary-preview").disabled = true;
  setStatus(byId("summary-status"), "Running the summary preview…");
  clearHelpDetails(byId("summary-error-details"), byId("summary-error"));
  try {
    const answer = await api("/api/shape/summary/preview", {
      connection_id: connection.id,
      summary: summarySpecForRequest()
    });
    if (!answer.ok) {
      byId("summary-preview-table").replaceChildren();
      byId("summary-note").classList.add("hidden");
      showHelpAnswer(byId("summary-status"), byId("summary-error-details"), byId("summary-error"), answer, "Cannot preview this summary.");
      return;
    }
    clearHelpDetails(byId("summary-error-details"), byId("summary-error"));
    summaryState.script = answer.script || summaryState.script;
    summaryState.columns = answer.columns || summaryState.columns;
    byId("summary-code").textContent = summaryState.script;
    summaryState.configError = false;
    summaryState.previewed = true;
    renderSummarySort();
    const labels = summaryState.columns.map((column) => column.label || column.key);
    const rows = answer.rows || [];
    const count = Number(answer.row_count || 0);
    const emptyNote = answer.empty_note || "No documents matched this summary. Change the Search conditions or pick another group field.";
    renderSummaryTable(labels, rows, emptyNote);
    const note = byId("summary-note");
    if (count === 0) {
      setStatus(byId("summary-status"), emptyNote, "");
      note.textContent = emptyNote;
      note.classList.remove("hidden");
    } else {
      const duration = formatMs(answer.duration_ms);
      setStatus(byId("summary-status"), "Previewed " + count.toLocaleString() + " row" + (count === 1 ? "" : "s") + (duration ? " in " + duration : "") + ".", "good");
      if (count > rows.length) {
        note.textContent = "The table shows the first " + rows.length.toLocaleString() + " rows; the summary has " + count.toLocaleString() + " in total.";
        note.classList.remove("hidden");
      } else {
        note.textContent = "";
        note.classList.add("hidden");
      }
    }
  } catch (error) {
    const data = error && error.data && error.data.error ? error.data : { error: error.message || "request failed" };
    byId("summary-preview-table").replaceChildren();
    byId("summary-note").classList.add("hidden");
    showHelpAnswer(byId("summary-status"), byId("summary-error-details"), byId("summary-error"), data, "Cannot preview this summary.");
  } finally {
    summarySetActions();
  }
}

function useSummaryInExport() {
  if (!shapeState.data || !summaryState.script) return;
  byId("script-code").value = summaryState.script;
  editing.scriptId = "";
  byId("script-select").value = "";
  byId("script-name").value = shapeState.data.collection + " — summary";
  syncScriptShare();
  updateTarget();
  byId("script-code").scrollIntoView({ block: "center", behavior: "smooth" });
  setStatus(byId("summary-status"), "The summary script is in the Script box. Edit it if you like, press Run and make the file, and save the script to use it again.", "good");
}

function setShapeMode(mode) {
  shapeState.mode = mode === "summary" ? "summary" : "search";
  const summarize = shapeState.mode === "summary";
  byId("shape-mode-search").classList.toggle("active", !summarize);
  byId("shape-mode-search").setAttribute("aria-selected", String(!summarize));
  byId("shape-mode-summary").classList.toggle("active", summarize);
  byId("shape-mode-summary").setAttribute("aria-selected", String(summarize));
  byId("search-panel").classList.toggle("hidden", summarize);
  byId("summary-panel").classList.toggle("hidden", !summarize);
  if (summarize) {
    summaryUpdateFilterCount();
    if (shapeState.data && !summaryState.script) refreshSummaryScript();
  }
}

byId("shape-read").addEventListener("click", readShape);
byId("shape-mode-search").addEventListener("click", () => setShapeMode("search"));
byId("shape-mode-summary").addEventListener("click", () => setShapeMode("summary"));
byId("summary-use-filters").addEventListener("change", (event) => {
  summaryState.useFilters = event.target.checked;
  summaryChanged();
});
byId("summary-group-add").addEventListener("click", addSummaryGroup);
byId("summary-metric-add").addEventListener("click", addSummaryMetric);
byId("summary-sort-key").addEventListener("change", (event) => {
  summaryState.sortKey = event.target.value;
  summaryChanged();
});
byId("summary-sort-dir").addEventListener("change", (event) => {
  summaryState.sortDir = event.target.value === "-1" ? -1 : 1;
  summaryChanged();
});
byId("summary-limit").addEventListener("change", (event) => {
  summaryState.limit = Number(event.target.value) || 1000;
  summaryChanged();
});
byId("summary-preview").addEventListener("click", previewSummary);
byId("summary-use").addEventListener("click", useSummaryInExport);
byId("summary-copy").addEventListener("click", () => {
  copyText(byId("summary-code").textContent, byId("summary-copy"), byId("summary-code"));
});
byId("shape-map-toggle").addEventListener("click", toggleMap);
byId("shape-copy").addEventListener("click", () => {
  if (!shapeState.data) return;
  copyText(shapeState.data.ddl, byId("shape-copy"), byId("shape-ddl"));
});
byId("script-copy").addEventListener("click", () => {
  copyText(byId("script-code").value, byId("script-copy"), byId("script-code"));
});
byId("filter-copy").addEventListener("click", () => {
  copyText(byId("filter-code").textContent, byId("filter-copy"), byId("filter-code"));
});
byId("shape-db").addEventListener("change", loadShapeCollections);
byId("filter-add").addEventListener("click", () => addFilterRow(""));
byId("filter-join").addEventListener("change", () => {
  updateFilterCode();
  summaryConditionsChanged();
});
byId("filter-limit").addEventListener("change", (event) => {
  shapeState.limit = event.target.value;
  updateFilterCode();
});
byId("filter-sort-field").addEventListener("change", (event) => {
  shapeState.sort.path = event.target.value;
  updateFilterCode();
});
byId("filter-sort-dir").addEventListener("change", (event) => {
  shapeState.sort.dir = event.target.value === "-1" ? -1 : 1;
  updateFilterCode();
});
byId("filter-use").addEventListener("click", useFilterInExport);
byId("conn-select").addEventListener("change", () => {
  loadShapeDatabases();
});

// --- scheduled runs and the administrator dashboard --------------------

function repeatTitle(repeat) {
  switch (repeat) {
    case "hourly": return "Hourly";
    case "daily": return "Daily";
    case "weekly": return "Weekly";
    case "monthly": return "Monthly";
    default: return "Once";
  }
}

function renderScheduleTable(table, list) {
  if (!table) return;
  table.replaceChildren();
  const labels = ["Script"];
  if (state.me.isAdmin) labels.push("Who");
  labels.push("Connection", "Next run", "Repeats", "Format", "");
  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const label of labels) {
    const cell = document.createElement("th");
    cell.textContent = label;
    headRow.append(cell);
  }
  head.append(headRow);
  table.append(head);

  const body = document.createElement("tbody");
  if (!list.length) {
    const row = document.createElement("tr");
    const cell = document.createElement("td");
    cell.colSpan = labels.length;
    cell.textContent = "No scheduled run.";
    row.append(cell);
    body.append(row);
  }
  for (const item of list) {
    const row = document.createElement("tr");
    const name = document.createElement("td");
    name.textContent = item.label || "query";
    row.append(name);
    if (state.me.isAdmin) {
      const who = document.createElement("td");
      who.textContent = item.owner || "—";
      row.append(who);
    }
    const conn = document.createElement("td");
    conn.textContent = item.connection || "—";
    row.append(conn);
    const when = document.createElement("td");
    when.textContent = formatDate(item.run_at);
    row.append(when);
    const repeat = document.createElement("td");
    repeat.textContent = repeatTitle(item.repeat);
    row.append(repeat);
    const format = document.createElement("td");
    format.textContent = String(item.format || "xlsx").toUpperCase();
    row.append(format);
    const action = document.createElement("td");
    const cancel = document.createElement("button");
    cancel.type = "button";
    cancel.className = "mini danger ghost";
    cancel.textContent = "Cancel";
    cancel.addEventListener("click", () => cancelSchedule(item));
    action.append(cancel);
    row.append(action);
    body.append(row);
  }
  table.append(body);
}

function renderSchedules() {
  renderScheduleTable(byId("schedules"), state.schedules || []);
}

function renderDashboardSchedules() {
  renderScheduleTable(byId("dashboard-schedules"), state.dashboardSchedules || []);
}

async function loadSchedules() {
  try {
    const answer = await api("/api/schedules");
    state.schedules = answer.schedules || [];
    state.dashboardSchedules = state.schedules;
    renderSchedules();
    renderDashboardSchedules();
  } catch (error) {
    // The next refresh reads the list again.
  }
}

async function cancelSchedule(item) {
  const status = byId("schedule-status");
  const question = "Cancel the scheduled run \"" + (item.label || "query") + "\" on " +
    (item.connection || "this data source") + "?";
  if (!window.confirm(question)) return;
  try {
    await api("/api/schedule/cancel", { id: item.id });
    await loadSchedules();
    if (state.view === "dashboard") loadDashboard();
    setStatus(status, "Cancelled the scheduled run.", "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
  }
}

function statCard(label, value, note) {
  const card = document.createElement("div");
  card.className = "stat-card";
  const top = document.createElement("span");
  top.className = "stat-label";
  top.textContent = label;
  const big = document.createElement("span");
  big.className = "stat-value";
  big.textContent = value;
  const sub = document.createElement("span");
  sub.className = "stat-note";
  sub.textContent = note || "";
  card.append(top, big, sub);
  return card;
}

function renderDashboard() {
  if (!state.me.isAdmin) return;
  const stats = state.dashboardStats || {};
  const host = byId("dashboard-stats");
  if (host) {
    host.replaceChildren();
    const running = Number.isFinite(stats.running) ? stats.running : 0;
    const workers = Number.isFinite(stats.max_workers) ? stats.max_workers : (state.settings.maxWorkers || 1);
    const queued = Number.isFinite(stats.queued) ? stats.queued : 0;
    const queueLimit = Number.isFinite(stats.queue_limit) ? stats.queue_limit : (state.settings.queueLimit || 4);
    const waits = Number.isFinite(stats.total_queued) ? stats.total_queued : 0;
    const avg = Number.isFinite(stats.average_wait_ms) ? stats.average_wait_ms : 0;
    const util = Number.isFinite(stats.utilisation_percent) ? stats.utilisation_percent : 0;
    host.append(
      statCard("Workers in use", running + " / " + workers, util + "% of workers busy"),
      statCard("Waiting in queue", queued + " / " + queueLimit, "queue limit " + queueLimit),
      statCard("Queue waits", String(waits), waits ? "average " + formatMs(avg) : "no job had to wait yet"),
      statCard("Completed", String(stats.done || 0), "runs and shape reads"),
      statCard("Failed", String(stats.failed || 0), (stats.expired || 0) + " expired in the queue"),
      statCard("Cancelled", String(stats.cancelled || 0), "stopped by a person")
    );
  }
  const note = byId("dashboard-note");
  if (note) {
    note.textContent = "Total jobs: " + (stats.total_submitted || 0) + " · updated " + new Date().toLocaleTimeString();
  }

  const table = byId("dashboard-jobs");
  if (table) {
    table.replaceChildren();
    const labels = ["State", "Script", "Who", "Connection", "Position", "Waited", "Elapsed"];
    const head = document.createElement("thead");
    const headRow = document.createElement("tr");
    for (const label of labels) {
      const cell = document.createElement("th");
      cell.textContent = label;
      headRow.append(cell);
    }
    head.append(headRow);
    table.append(head);
    const body = document.createElement("tbody");
    if (!state.dashboardJobs.length) {
      const row = document.createElement("tr");
      const cell = document.createElement("td");
      cell.colSpan = labels.length;
      cell.textContent = "No job yet.";
      row.append(cell);
      body.append(row);
    }
    for (const job of state.dashboardJobs) {
      const row = document.createElement("tr");
      const stateCell = document.createElement("td");
      const badge = document.createElement("span");
      badge.className = "badge";
      badge.textContent = job.state || "—";
      stateCell.append(badge);
      row.append(stateCell);
      const values = [
        job.label || job.kind || "query",
        job.owner || "—",
        job.connection || "—",
        job.queue_position > 0 ? "#" + job.queue_position : "—",
        Number.isFinite(job.wait_ms) ? formatMs(job.wait_ms) : "—",
        Number.isFinite(job.elapsed_ms) ? formatMs(job.elapsed_ms) : "—"
      ];
      for (const value of values) {
        const cell = document.createElement("td");
        cell.textContent = value;
        row.append(cell);
      }
      body.append(row);
    }
    table.append(body);
  }
  renderDashboardSchedules();
}

async function loadDashboard() {
  if (!state.me.isAdmin) return;
  try {
    const [jobsAnswer, schedulesAnswer] = await Promise.all([api("/api/jobs"), api("/api/schedules")]);
    state.dashboardJobs = jobsAnswer.jobs || [];
    state.dashboardStats = jobsAnswer.stats || null;
    state.dashboardSchedules = schedulesAnswer.schedules || [];
    state.schedules = state.dashboardSchedules;
    renderDashboard();
    renderSchedules();
  } catch (error) {
    const note = byId("dashboard-note");
    if (note) note.textContent = "Cannot read the queue: " + error.message;
  }
}

byId("dashboard-refresh").addEventListener("click", loadDashboard);

byId("run-schedule").addEventListener("click", async () => {
  const status = byId("run-status");
  const code = byId("script-code").value;
  if (!code.trim()) {
    setStatus(status, "The script is empty.", "bad");
    return;
  }
  if (!editing.connectionId) {
    setStatus(status, "Pick a data source first.", "bad");
    return;
  }
  const when = byId("run-schedule-at").value;
  if (!when) {
    setStatus(status, "Pick the date and time to run.", "bad");
    byId("run-schedule-at").focus();
    return;
  }
  const at = new Date(when);
  if (isNaN(at.getTime())) {
    setStatus(status, "Pick a valid date and time.", "bad");
    return;
  }
  if (at.getTime() <= Date.now()) {
    setStatus(status, "Pick a time in the future.", "bad");
    return;
  }
  const label = byId("script-name").value.trim();
  const connection = currentConnection();
  const repeat = byId("run-schedule-repeat").value || "once";
  const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  const repeatText = repeat === "once" ? "" : " (" + repeatTitle(repeat).toLowerCase() + ")";
  const question = "Schedule \"" + (label || "unsaved script") + "\" on " +
    (connection ? connection.name : "this data source") + " for " + at.toLocaleString() + repeatText + "?";
  if (!window.confirm(question)) return;
  setStatus(status, "Scheduling…");
  try {
    await api("/api/schedule", {
      connection_id: editing.connectionId,
      code,
      label,
      format: byId("run-format").value,
      run_at: at.toISOString(),
      repeat,
      timezone
    });
    byId("run-schedule-at").value = "";
    setStatus(status, "Scheduled" + repeatText + " for " + at.toLocaleString() + ". It will land in History when it finishes.", "good");
    await loadSchedules();
  } catch (error) {
    setStatus(status, error.message, "bad");
  }
});

// The dashboard keeps itself fresh while it is open.
setInterval(() => {
  if (state.me.isAdmin && state.view === "dashboard") loadDashboard();
}, 4000);
// Every dropdown in the Shape and Search card can be searched by typing.
upgradeSearchable(byId("shape-db"), "Search a database");
upgradeSearchable(byId("shape-coll"), "Search a collection");
upgradeSearchable(byId("filter-sort-field"), "Search a field");
upgradeSearchable(byId("filter-limit"), "Rows to export");
upgradeSearchable(byId("summary-sort-key"), "Search a column");
upgradeSearchable(byId("summary-limit"), "Rows to show");
loadState().then(() => {
  watchSession();
  loadShapeDatabases();
  resumeActiveJob();
}).catch((error) => {
  showView("export");
  setStatus(byId("run-status"), "Cannot reach the server: " + error.message, "bad");
});
