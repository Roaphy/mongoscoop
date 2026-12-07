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

const state = {
  connections: [],
  scripts: [],
  runs: [],
  users: [],
  groups: [],
  version: "",
  me: { username: "", role: "user", group: "", isAdmin: false },
  mustChange: false
};
const editing = { connectionId: "", scriptId: "", username: "" };

const byId = (id) => document.getElementById(id);

function setStatus(node, text, kind) {
  node.textContent = text || "";
  node.className = "status" + (kind ? " " + kind : "");
}

function setBusy(busy) {
  byId("busy").classList.toggle("hidden", !busy);
  byId("run").disabled = busy;
  byId("conn-test").disabled = busy;
}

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
    throw new Error((data && data.error) || "request failed: " + response.status);
  }
  return data || {};
}

function option(value, label) {
  const node = document.createElement("option");
  node.value = value;
  node.textContent = label;
  return node;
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

function canManage(run) {
  return state.me.isAdmin || (run.owner && run.owner === state.me.username);
}

async function loadState(connectionId, scriptId) {
  const data = await api("/api/state");
  state.connections = data.connections || [];
  state.scripts = data.scripts || [];
  state.runs = data.runs || [];
  state.users = data.users || [];
  state.groups = data.groups || [];
  state.version = data.version || "";
  state.mustChange = Boolean(data.must_change_password);
  state.me = {
    username: data.username || "",
    role: data.role || "user",
    group: data.group || "",
    isAdmin: Boolean(data.is_admin)
  };

  byId("version").textContent = state.version ? "v" + state.version : "";
  byId("who-name").textContent = state.me.username;
  byId("who-role").textContent = state.me.isAdmin
    ? "administrator"
    : "standard user" + (state.me.group ? " · " + state.me.group : "");

  	applyRole();
	// The owner menu is built first: filling a connection sets the menu's value,
	// and rebuilding it afterwards would put it back to "Administrators only".
	fillOwnerSelect();
	fillConnectionSelect(connectionId);
	fillScriptSelect(scriptId);
  renderHistory();
  renderUsers();
  updateTarget();
  setPasswordGate(state.mustChange, state.mustChange);
}

// A standard user runs the connections an administrator gave them: no New, no
// Save, no Delete, and nothing to type into.
function applyRole() {
  const admin = state.me.isAdmin;
  for (const id of ["conn-new", "conn-save", "conn-delete"]) {
    byId(id).classList.toggle("hidden", !admin);
  }
  byId("conn-owner-row").classList.toggle("hidden", !admin);
  for (const node of document.querySelectorAll(
    "#conn-name, #conn-host, #conn-port, #conn-db, #conn-authdb, #conn-user, #conn-pass, #conn-options, #conn-uri"
  )) {
    node.readOnly = !admin;
    node.classList.toggle("readonly", !admin);
  }
  for (const radio of document.querySelectorAll('input[name="conn-mode"]')) {
    radio.disabled = !admin;
  }
  byId("conn-readonly").classList.toggle("hidden", admin);
  byId("users-card").classList.toggle("hidden", !admin);
}

function fillConnectionSelect(wantedId) {
  const select = byId("conn-select");
  select.replaceChildren();
  const admin = state.me.isAdmin;

  if (!state.connections.length) {
    select.append(option("", admin ? "No connection saved yet" : "No connection yet — ask an administrator"));
    select.disabled = true;
  } else {
    select.disabled = false;
    if (admin) select.append(option("", "— new connection —"));
    for (const connection of state.connections) {
      const where = connection.where || connection.host + ":" + connection.port;
      const owner = admin && connection.owner ? "  ·  " + connection.owner : "";
      select.append(option(connection.id, connection.name + "  ·  " + where + owner));
    }
  }

  const wanted = wantedId !== undefined
    ? wantedId
    : editing.connectionId || (state.connections[0] ? state.connections[0].id : "");
  editing.connectionId = state.connections.some((c) => c.id === wanted) ? wanted : "";
  select.value = editing.connectionId;
  fillConnection(editing.connectionId);
}

function fillScriptSelect(wantedId) {
  const select = byId("script-select");
  select.replaceChildren();
  select.append(option("", "— new script —"));
  for (const script of state.scripts) {
    select.append(option(script.id, script.name));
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
}

function fillOwnerSelect() {
  const select = byId("conn-owner");
  if (!state.me.isAdmin) return;
  select.replaceChildren();
  select.append(option("", "Administrators only"));
  for (const user of state.users) {
    select.append(option(user.username, user.username + (user.role === "admin" ? " (administrator)" : "")));
  }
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

// Changing the kind of a saved connection is a new connection, not an edit:
// the saved one keeps its connection string (or its host and login) untouched.
function changeConnectionMode(mode) {
  setConnectionMode(mode);
  const saved = state.connections.find((c) => c.id === editing.connectionId);
  if (!saved || !state.me.isAdmin) return;
  const savedMode = saved.uri_set ? "uri" : "fields";
  if (savedMode === mode) return;

  editing.connectionId = "";
  byId("conn-select").value = "";
  if (byId("conn-name").value.trim() === saved.name) {
    byId("conn-name").value = "";
  }
  byId("conn-pass").placeholder = "password";
  byId("conn-uri").placeholder = "mongodb://user:pass@host:27017/sales?authSource=admin";
  byId("conn-summary").textContent = "";
  setStatus(byId("conn-status"), "New connection — the saved one is unchanged.");
  updateTarget();
}

function fillConnection(id) {
  const connection = state.connections.find((c) => c.id === id);
  byId("conn-name").value = connection ? connection.name : "";
  byId("conn-host").value = connection ? connection.host : "localhost";
  byId("conn-port").value = connection ? connection.port : "27017";
  byId("conn-db").value = connection ? connection.database : "";
  byId("conn-authdb").value = connection ? connection.auth_database : "admin";
  byId("conn-user").value = connection ? connection.username : "";
  byId("conn-pass").value = "";
  byId("conn-pass").placeholder = connection && connection.has_password
    ? "saved — leave empty to keep it"
    : "password";
  byId("conn-options").value = connection ? connection.options : "";

  // The saved connection string comes back with its password masked, so the
  // page shows what is stored instead of an empty box.
  const uriSaved = Boolean(connection && connection.uri_set);
  const display = connection && connection.display ? connection.display : "";
  byId("conn-uri").value = uriSaved ? display : "";
  byId("conn-uri").placeholder = uriSaved
    ? "saved — edit the line to replace it"
    : "mongodb://user:pass@host:27017/sales?authSource=admin";

  byId("conn-owner").value = connection && connection.owner ? connection.owner : "";
  setConnectionMode(uriSaved ? "uri" : "fields");
  byId("db-list").classList.add("hidden");
  byId("db-list").replaceChildren();
  renderConnectionSummary(connection);
  setStatus(byId("conn-status"), "");
}

function renderConnectionSummary(connection) {
  const node = byId("conn-summary");
  node.replaceChildren();
  if (!connection) {
    node.textContent = state.me.isAdmin
      ? "Nothing selected — fill the form and press Save."
      : "No connection has been given to you yet.";
    return;
  }
  const label = document.createElement("span");
  label.textContent = "Saved: ";
  const code = document.createElement("code");
  code.textContent = connection.display || connection.where || connection.name;
  node.append(label, code);
  const owner = document.createElement("span");
  owner.className = "muted";
  owner.textContent = connection.owner
    ? "  ·  for " + connection.owner
    : (state.me.isAdmin ? "  ·  administrators only" : "");
  node.append(owner);
}

function fillScript(id) {
  const script = state.scripts.find((s) => s.id === id);
  byId("script-name").value = script ? script.name : "";
  byId("script-code").value = script ? script.code : (state.scripts.length ? "" : EXAMPLE);
}

// updateTarget says, in the Run card, which script will run and on which
// connection, with a green dot for the connection that is live.
function updateTarget() {
  const connection = state.connections.find((c) => c.id === editing.connectionId);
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
  label.textContent = connection.name;
  target.append(label);

  node.append(target);
}

function currentConnectionPayload() {
  const saved = state.connections.find((c) => c.id === editing.connectionId);
  const uriField = byId("conn-uri").value.trim();
  // A masked string that was not edited is not a connection string: send
  // nothing and let the server keep the saved one.
  const unchanged = saved && saved.display && uriField === saved.display;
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
    uri: unchanged ? "" : uriField,
    mode: connectionMode(),
    owner: byId("conn-owner").value
  };
}

function groupOf(run) {
  if (!run.owner || run.owner === state.me.username) return state.me.group;
  const owner = state.users.find((u) => u.username === run.owner);
  return owner ? owner.group : "";
}

function groupLabel(run) {
  const group = groupOf(run);
  return group ? "Group — " + group : "Group — none set";
}

// One run per row: who ran it, when, how big, and who may see it.
function renderHistory() {
  const table = byId("history");
  const admin = state.me.isAdmin;
  table.replaceChildren();
  table.classList.toggle("empty", state.runs.length === 0);
  byId("history-empty").disabled = !state.runs.some((run) => !run.rows && canManage(run));
  byId("history-clear").disabled = !state.runs.some(canManage);

  const labels = ["Script"];
  if (admin) labels.push("Who");
  labels.push("When", "Rows", "Shared", "");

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
  if (!state.runs.length) {
    const row = document.createElement("tr");
    const cell = document.createElement("td");
    cell.colSpan = labels.length;
    cell.textContent = "Nothing run yet.";
    row.append(cell);
    body.append(row);
  }
  for (const run of state.runs) {
    const row = document.createElement("tr");

    const name = document.createElement("td");
    name.textContent = run.label || run.connection || "query";
    row.append(name);

    if (admin) {
      const who = document.createElement("td");
      who.textContent = run.owner || "—";
      row.append(who);
    }

    const when = document.createElement("td");
    when.textContent = formatDate(run.started_at);
    row.append(when);

    const rows = document.createElement("td");
    rows.textContent = String(run.rows);
    row.append(rows);

    row.append(shareCell(run));

    const linkCell = document.createElement("td");
    const actions = document.createElement("div");
    actions.className = "run-actions";
    const link = document.createElement("a");
    link.href = "/api/runs/" + encodeURIComponent(run.id) + "/csv";
    link.textContent = "CSV";
    link.className = "hint";
    link.setAttribute("download", "");
    actions.append(link);
    if (canManage(run)) {
      const remove = document.createElement("button");
      remove.type = "button";
      remove.className = "mini danger ghost";
      remove.textContent = "Delete";
      remove.addEventListener("click", () => deleteHistoryRun(run));
      actions.append(remove);
    }
    linkCell.append(actions);
    row.append(linkCell);

    body.append(row);
  }
  table.append(body);
}

function shareCell(run) {
  const cell = document.createElement("td");
  if (!canManage(run)) {
    const badge = document.createElement("span");
    badge.className = "badge";
    badge.textContent = run.visibility === "group" ? "group " + (run.group || "") : "public";
    cell.append(badge);
    return cell;
  }

  const select = document.createElement("select");
  select.className = "share-select";
  select.append(option("private", "Only me"));
  select.append(option("group", groupLabel(run)));
  select.append(option("public", "Public — anyone signed in"));
  select.value = run.visibility || "private";
  select.addEventListener("change", () => setShare(run, select.value, select));
  cell.append(select);
  return cell;
}

async function setShare(run, visibility, select) {
  const status = byId("history-status");
  select.disabled = true;
  try {
    await api("/api/runs/share", { id: run.id, visibility });
    await loadState(editing.connectionId, editing.scriptId);
    const message = visibility === "private"
      ? "Only you can see this run now."
      : visibility === "group"
        ? "Shared with " + groupOf(run) + "."
        : "Shared publicly — anyone signed in can download it.";
    setStatus(status, message, "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
    select.value = run.visibility || "private";
    select.disabled = false;
  }
}

function renderUsers() {
  if (!state.me.isAdmin) return;
  const table = byId("users");
  table.replaceChildren();

  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const label of ["Username", "Role", "Group", "Password", ""]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    headRow.append(cell);
  }
  head.append(headRow);
  table.append(head);

  const body = document.createElement("tbody");
  for (const user of state.users) {
    const row = document.createElement("tr");

    const name = document.createElement("td");
    name.textContent = user.username;
    row.append(name);

    const role = document.createElement("td");
    role.textContent = user.role === "admin" ? "administrator" : "standard user";
    row.append(role);

    const group = document.createElement("td");
    group.textContent = user.group || "—";
    row.append(group);

    const password = document.createElement("td");
    password.textContent = user.must_change_password ? "must be changed" : "set";
    row.append(password);

    const action = document.createElement("td");
    const edit = document.createElement("button");
    edit.type = "button";
    edit.className = "mini ghost";
    edit.textContent = "Edit";
    edit.addEventListener("click", () => selectUser(user));
    action.append(edit);
    row.append(action);

    body.append(row);
  }
  table.append(body);
}

function selectUser(user) {
  editing.username = user.username;
  byId("user-name").value = user.username;
  byId("user-pass").value = "";
  byId("user-role").value = user.role === "admin" ? "admin" : "user";
  byId("user-group").value = user.group || "";
  setStatus(byId("user-status"), "");
}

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
  byId("result").classList.remove("hidden");
  byId("download").href = result.download;
  byId("download").setAttribute("download", "");
  byId("run-summary").textContent = result.row_count + " row(s) · " + result.columns.length +
    " column(s) · " + formatMs(result.run.duration_ms);
  const note = byId("preview-note");
  if (result.text_fallback) {
    note.classList.remove("hidden");
    note.textContent = "The script did not use emit(), so its printed lines became one column called output.";
  } else if (result.row_count > result.rows.length) {
    note.classList.remove("hidden");
    note.textContent = "The table shows the first " + result.rows.length + " rows; the CSV has all " + result.row_count + ".";
  } else {
    note.classList.add("hidden");
    note.textContent = "";
  }
  renderPreview(result.columns, result.rows);
  renderLog(result.log);
}

for (const radio of document.querySelectorAll('input[name="conn-mode"]')) {
  radio.addEventListener("change", () => {
    if (radio.checked) changeConnectionMode(radio.value);
  });
}

byId("conn-select").addEventListener("change", (event) => {
  editing.connectionId = event.target.value;
  fillConnection(editing.connectionId);
  updateTarget();
});

byId("conn-new").addEventListener("click", () => {
  editing.connectionId = "";
  byId("conn-select").value = "";
  fillConnection("");
  byId("conn-name").focus();
  updateTarget();
});

byId("conn-save").addEventListener("click", async () => {
  const payload = currentConnectionPayload();
  if (payload.mode === "uri") {
    const saved = state.connections.find((c) => c.id === editing.connectionId);
    const unchanged = saved && saved.uri_set && payload.uri === "";
    if (!payload.uri && !unchanged) {
      setStatus(byId("conn-status"), "Paste the connection string.", "bad");
      byId("conn-uri").focus();
      return;
    }
  } else if (!payload.host) {
    setStatus(byId("conn-status"), "Host is required.", "bad");
    return;
  }
  // Saving an existing connection replaces it, so ask before doing that.
  if (editing.connectionId) {
    const saved = state.connections.find((c) => c.id === editing.connectionId);
    const savedName = saved ? saved.name : "this connection";
    if (!window.confirm("Overwrite the saved connection \"" + savedName + "\"? The saved values will be replaced.")) return;
  }
  try {
    const answer = await api("/api/connection", payload);
    await loadState(answer.id);
    setStatus(byId("conn-status"), "Saved.", "good");
  } catch (error) {
    setStatus(byId("conn-status"), error.message, "bad");
  }
});

byId("conn-delete").addEventListener("click", async () => {
  if (!editing.connectionId) {
    setStatus(byId("conn-status"), "Nothing to delete.", "bad");
    return;
  }
  const saved = state.connections.find((c) => c.id === editing.connectionId);
  if (!window.confirm("Delete the saved connection \"" + (saved ? saved.name : "this connection") + "\"?")) return;
  try {
    await api("/api/connection/delete", { id: editing.connectionId });
    editing.connectionId = "";
    await loadState("");
    setStatus(byId("conn-status"), "Connection deleted.", "good");
  } catch (error) {
    setStatus(byId("conn-status"), error.message, "bad");
  }
});

byId("conn-test").addEventListener("click", async () => {
  setBusy(true);
  setStatus(byId("conn-status"), "Testing…");
  try {
    const answer = await api("/api/connection/test", currentConnectionPayload());
    if (answer.ok) {
      setStatus(byId("conn-status"),
        "Connected in " + formatMs(answer.duration_ms) + (answer.answer ? " — " + answer.answer : ""), "good");
    } else {
      setStatus(byId("conn-status"), answer.error || "Cannot connect.", "bad");
    }
  } catch (error) {
    setStatus(byId("conn-status"), error.message, "bad");
  } finally {
    setBusy(false);
  }
});

byId("conn-databases").addEventListener("click", async () => {
  setBusy(true);
  setStatus(byId("conn-status"), "Listing databases…");
  try {
    const answer = await api("/api/connection/databases", currentConnectionPayload());
    const list = byId("db-list");
    list.replaceChildren();
    if (!answer.ok) {
      setStatus(byId("conn-status"), answer.error || "Cannot list databases.", "bad");
      list.classList.add("hidden");
      return;
    }
    for (const name of answer.databases) {
      const item = document.createElement("li");
      item.textContent = name;
      list.append(item);
    }
    list.classList.remove("hidden");
    setStatus(byId("conn-status"), answer.databases.length + " database(s). Click one to use it.");
  } catch (error) {
    setStatus(byId("conn-status"), error.message, "bad");
  } finally {
    setBusy(false);
  }
});

byId("db-list").addEventListener("click", (event) => {
  if (event.target.tagName !== "LI") return;
  if (!state.me.isAdmin) return;
  byId("conn-db").value = event.target.textContent;
  setStatus(byId("conn-status"), "Database set to " + event.target.textContent + " — press Save.", "warn");
});

byId("script-select").addEventListener("change", (event) => {
  editing.scriptId = event.target.value;
  fillScript(editing.scriptId);
  updateTarget();
});

byId("script-new").addEventListener("click", () => {
  editing.scriptId = "";
  byId("script-select").value = "";
  fillScript("");
  byId("script-code").value = "";
  byId("script-name").focus();
  updateTarget();
});

byId("script-name").addEventListener("input", updateTarget);

byId("script-save").addEventListener("click", async () => {
  const name = byId("script-name").value.trim();
  if (!name) {
    setStatus(byId("conn-status"), "Give the script a name before saving.", "warn");
    byId("script-name").focus();
    return;
  }
  // Saving an existing script replaces its code, so ask before doing that.
  if (editing.scriptId) {
    const saved = state.scripts.find((s) => s.id === editing.scriptId);
    const savedName = saved ? saved.name : "this script";
    if (!window.confirm("Overwrite the saved script \"" + savedName + "\"? The saved code will be replaced.")) return;
  }
  try {
    const answer = await api("/api/script", { id: editing.scriptId, name, code: byId("script-code").value });
    await loadState(editing.connectionId, answer.id);
    setStatus(byId("conn-status"), "Script saved.", "good");
  } catch (error) {
    setStatus(byId("conn-status"), error.message, "bad");
  }
});

byId("script-delete").addEventListener("click", async () => {
  if (!editing.scriptId) {
    setStatus(byId("conn-status"), "Nothing to delete.", "bad");
    return;
  }
  if (!window.confirm("Delete this saved script?")) return;
  try {
    await api("/api/script/delete", { id: editing.scriptId });
    editing.scriptId = "";
    await loadState(editing.connectionId, "");
    setStatus(byId("conn-status"), "Script deleted.", "good");
  } catch (error) {
    setStatus(byId("conn-status"), error.message, "bad");
  }
});

// History clean-up, so the CSVs do not have to be deleted over SSH. The page
// reloads afterwards, which is what makes the rows and the buttons agree.
async function pruneHistory(mode, question) {
  if (!window.confirm(question)) return;
  const status = byId("history-status");
  try {
    const answer = await api("/api/runs/delete", { mode });
    await loadState(editing.connectionId, editing.scriptId);
    setStatus(status, answer.deleted === 1 ? "Deleted 1 run and its CSV." : "Deleted " + answer.deleted + " runs and their CSVs.", "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
  }
}

// A single run, so one bad or unwanted CSV can go without touching the rest.
async function deleteHistoryRun(run) {
  const name = run.label || run.connection || "query";
  if (!window.confirm("Delete \"" + name + "\" and its CSV from the history?")) return;
  const status = byId("history-status");
  try {
    await api("/api/runs/delete", { mode: "one", id: run.id });
    await loadState(editing.connectionId, editing.scriptId);
    setStatus(status, "Deleted the run and its CSV.", "good");
  } catch (error) {
    setStatus(status, error.message, "bad");
  }
}

byId("history-empty").addEventListener("click", () =>
  pruneHistory("empty", "Delete the saved runs that exported no rows, and their CSVs?")
);

byId("history-clear").addEventListener("click", () =>
  pruneHistory("all", "Delete the whole run history and every CSV? This cannot be undone.")
);

byId("run").addEventListener("click", async () => {
  const code = byId("script-code").value;
  if (!code.trim()) {
    setStatus(byId("run-status"), "The script is empty.", "bad");
    return;
  }
  if (!editing.connectionId) {
    setStatus(byId("run-status"), "Save a connection first.", "bad");
    return;
  }
  const scriptName = byId("script-name").value.trim();
  const connection = state.connections.find((c) => c.id === editing.connectionId);
  const question = "Run \"" + (scriptName || "unsaved script") + "\" on " +
    (connection ? connection.name : "this connection") + "?\n\nAre you sure you want to proceed?";
  if (!window.confirm(question)) return;
  setBusy(true);
  setStatus(byId("run-status"), "Running the script…");
  byId("result").classList.add("hidden");
  try {
    const result = await api("/api/run", {
      connection_id: editing.connectionId,
      code,
      label: byId("script-name").value.trim(),
      excel: byId("excel").checked
    });
    if (!result.ok) {
      setStatus(byId("run-status"), result.error || "The script failed.", "bad");
      renderLog(result.log);
      byId("result").classList.remove("hidden");
      byId("download").classList.add("hidden");
      renderPreview([], []);
      return;
    }
    byId("download").classList.remove("hidden");
    renderResult(result);
    setStatus(byId("run-status"), "Done in " + formatMs(result.run.duration_ms) + ".", "good");
    await loadState(editing.connectionId, editing.scriptId);
  } catch (error) {
    setStatus(byId("run-status"), error.message, "bad");
  } finally {
    setBusy(false);
  }
});

byId("user-new").addEventListener("click", () => {
  editing.username = "";
  byId("user-name").value = "";
  byId("user-pass").value = "";
  byId("user-role").value = "user";
  byId("user-group").value = "";
  byId("user-name").focus();
  setStatus(byId("user-status"), "");
});

byId("user-save").addEventListener("click", async () => {
  const username = byId("user-name").value.trim();
  if (!username) {
    setStatus(byId("user-status"), "Give the person a username.", "bad");
    byId("user-name").focus();
    return;
  }
  const password = byId("user-pass").value;
  const existing = state.users.some((u) => u.username.toLowerCase() === username.toLowerCase());
  if (!existing && !password) {
    setStatus(byId("user-status"), "A new account needs a temporary password.", "bad");
    byId("user-pass").focus();
    return;
  }
  try {
    await api("/api/user", {
      username,
      password,
      role: byId("user-role").value,
      group: byId("user-group").value.trim()
    });
    editing.username = username;
    await loadState(editing.connectionId, editing.scriptId);
    setStatus(byId("user-status"),
      password ? "Saved. " + username + " signs in with that password and chooses a new one." : "Saved.",
      "good");
  } catch (error) {
    setStatus(byId("user-status"), error.message, "bad");
  }
});

byId("user-delete").addEventListener("click", async () => {
  const username = byId("user-name").value.trim();
  if (!username) {
    setStatus(byId("user-status"), "Pick a person first.", "bad");
    return;
  }
  if (!window.confirm("Delete the account \"" + username + "\"? Their history stays, but they can no longer sign in.")) return;
  try {
    await api("/api/user/delete", { username });
    editing.username = "";
    byId("user-name").value = "";
    byId("user-pass").value = "";
    byId("user-group").value = "";
    await loadState(editing.connectionId, editing.scriptId);
    setStatus(byId("user-status"), "Account deleted.", "good");
  } catch (error) {
    setStatus(byId("user-status"), error.message, "bad");
  }
});

byId("who-password").addEventListener("click", () => {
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
  if (newPassword.length < 8) {
    setStatus(status, "Use at least 8 characters.", "bad");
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
    setStatus(byId("run-status"), "");
    save.disabled = false;
    setTimeout(() => setPasswordGate(false, false), 900);
  } catch (error) {
    setStatus(status, error.message, "bad");
    save.disabled = false;
  }
});

loadState().catch((error) => {
  setStatus(byId("run-status"), "Cannot reach the server: " + error.message, "bad");
});
