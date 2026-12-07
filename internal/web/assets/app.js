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

const state = { connections: [], scripts: [], runs: [], version: "", mustChangePassword: false };
const editing = { connectionId: "", scriptId: "" };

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

// The first sign-in with admin/admin must set a new password before anything
// else on the page can be used; the server enforces the same rule.
function setPasswordGate(show) {
  byId("password-gate").classList.toggle("hidden", !show);
  if (show) {
    byId("password-new").focus();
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

async function loadState(connectionId, scriptId) {
  const data = await api("/api/state");
  state.connections = data.connections || [];
  state.scripts = data.scripts || [];
  state.runs = data.runs || [];
  state.version = data.version || "";
  state.mustChangePassword = Boolean(data.must_change_password);
  byId("version").textContent = state.version ? "v" + state.version : "";

  const connectionSelect = byId("conn-select");
  connectionSelect.replaceChildren();
  connectionSelect.append(option("", state.connections.length ? "— new connection —" : "No connection saved yet"));
  for (const connection of state.connections) {
    const where = connection.uri_set ? "connection string" : connection.host + ":" + connection.port;
    connectionSelect.append(option(connection.id, connection.name + "  ·  " + where));
  }
  const wanted = connectionId !== undefined
    ? connectionId
    : editing.connectionId || (state.connections[0] ? state.connections[0].id : "");
  editing.connectionId = state.connections.some((c) => c.id === wanted) ? wanted : "";
  connectionSelect.value = editing.connectionId;
  fillConnection(editing.connectionId);

  const scriptSelect = byId("script-select");
  scriptSelect.replaceChildren();
  scriptSelect.append(option("", "— new script —"));
  for (const script of state.scripts) {
    scriptSelect.append(option(script.id, script.name));
  }
  const wantedScript = scriptId !== undefined ? scriptId : editing.scriptId;
  if (wantedScript && state.scripts.some((s) => s.id === wantedScript)) {
    editing.scriptId = wantedScript;
    scriptSelect.value = wantedScript;
    fillScript(wantedScript);
  } else {
    editing.scriptId = "";
    scriptSelect.value = "";
    if (scriptId !== undefined) {
      fillScript("");
    }
  }

  renderHistory();
  updateTarget();
  setPasswordGate(state.mustChangePassword);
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
  if (!saved) return;
  const savedMode = saved.uri_set ? "uri" : "fields";
  if (savedMode === mode) return;

  editing.connectionId = "";
  byId("conn-select").value = "";
  if (byId("conn-name").value.trim() === saved.name) {
    byId("conn-name").value = "";
  }
  byId("conn-pass").placeholder = "password";
  byId("conn-uri").placeholder = "mongodb://user:pass@host:27017/sales?authSource=admin";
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
  const uriSaved = Boolean(connection && connection.uri_set);
  byId("conn-uri").value = "";
  byId("conn-uri").placeholder = uriSaved
    ? "saved — leave empty to keep it"
    : "mongodb://user:pass@host:27017/sales?authSource=admin";
  setConnectionMode(uriSaved ? "uri" : "fields");
  byId("db-list").classList.add("hidden");
  byId("db-list").replaceChildren();
  setStatus(byId("conn-status"), "");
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

  // The ping belongs to the connection, so it goes inside that group only:
  // [script name]      (o) Demo (sales)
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
    uri: byId("conn-uri").value.trim(),
    mode: connectionMode()
  };
}

function renderHistory() {
  const table = byId("history");
  table.replaceChildren();
  table.classList.toggle("empty", state.runs.length === 0);
  // Nothing to prune when the history is empty, and nothing to delete when no
  // run came back empty; a button that cannot do anything says so by itself.
  byId("history-empty").disabled = !state.runs.some((run) => !run.rows);
  byId("history-clear").disabled = !state.runs.length;

  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const label of ["Script", "When", "Rows", ""]) {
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
    cell.colSpan = 4;
    cell.textContent = "Nothing run yet.";
    row.append(cell);
    body.append(row);
  }
  for (const run of state.runs) {
    const row = document.createElement("tr");

    const name = document.createElement("td");
    name.textContent = run.label || run.connection || "query";
    row.append(name);

    const when = document.createElement("td");
    when.textContent = formatDate(run.started_at);
    row.append(when);

    const rows = document.createElement("td");
    rows.textContent = String(run.rows);
    row.append(rows);

    const linkCell = document.createElement("td");
    const actions = document.createElement("div");
    actions.className = "run-actions";
    const link = document.createElement("a");
    link.href = "/api/runs/" + encodeURIComponent(run.id) + "/csv";
    link.textContent = "CSV";
    link.className = "hint";
    link.setAttribute("download", "");
    // One run at a time, so a single CSV can go without clearing the rest.
    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "mini danger ghost";
    remove.textContent = "Delete";
    remove.addEventListener("click", () => deleteHistoryRun(run));
    actions.append(link, remove);
    linkCell.append(actions);
    row.append(linkCell);

    body.append(row);
  }
  table.append(body);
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
    if (!payload.uri && !(saved && saved.uri_set)) {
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
  if (!window.confirm("Delete this saved connection?")) return;
  try {
    await api("/api/connection/delete", { id: editing.connectionId });
    editing.connectionId = "";
    await loadState("");
    setStatus(byId("conn-status"), "Deleted.", "good");
  } catch (error) {
    setStatus(byId("conn-status"), error.message, "bad");
  }
});

// Test and Databases work on the form as it is, without saving first. An empty
// password box on a saved connection is filled by the server from the saved
// one, so the browser never has to send a password back.
byId("conn-test").addEventListener("click", async () => {
  const payload = currentConnectionPayload();
  if (payload.mode === "uri") {
    const saved = state.connections.find((c) => c.id === editing.connectionId);
    if (!payload.uri && !(saved && saved.uri_set)) {
      setStatus(byId("conn-status"), "Paste the connection string.", "bad");
      byId("conn-uri").focus();
      return;
    }
  } else if (!payload.host) {
    setStatus(byId("conn-status"), "Host is required.", "bad");
    return;
  }
  setBusy(true);
  setStatus(byId("conn-status"), "Connecting…");
  try {
    const answer = await api("/api/connection/test", payload);
    if (answer.ok) {
      setStatus(byId("conn-status"), "Connected in " + formatMs(answer.duration_ms) + ".", "good");
    } else {
      setStatus(byId("conn-status"), answer.error || "Connection failed.", "bad");
    }
  } catch (error) {
    setStatus(byId("conn-status"), error.message, "bad");
  } finally {
    setBusy(false);
  }
});

byId("conn-databases").addEventListener("click", async () => {
  const payload = currentConnectionPayload();
  if (payload.mode === "uri") {
    const saved = state.connections.find((c) => c.id === editing.connectionId);
    if (!payload.uri && !(saved && saved.uri_set)) {
      setStatus(byId("conn-status"), "Paste the connection string.", "bad");
      byId("conn-uri").focus();
      return;
    }
  } else if (!payload.host) {
    setStatus(byId("conn-status"), "Host is required.", "bad");
    return;
  }
  setBusy(true);
  try {
    const answer = await api("/api/connection/databases", payload);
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
    await api("/api/password", { new_password: newPassword, confirm_password: newPassword });
    setStatus(status, "Password changed. Sign in again with the new one…", "good");
    setTimeout(() => {
      window.location.href = "/?password-changed=" + Date.now();
    }, 900);
  } catch (error) {
    setStatus(status, error.message, "bad");
    save.disabled = false;
  }
});

loadState().catch((error) => {
  setStatus(byId("run-status"), "Cannot reach the server: " + error.message, "bad");
});
