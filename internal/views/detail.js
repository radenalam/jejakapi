"use strict";

function parseJSON(raw) {
  if (typeof raw !== "string") return raw;
  try {
    return JSON.parse(raw);
  } catch {
    return undefined;
  }
}

function treeNode(value, key) {
  const label = key === undefined ? null : el("span", { class: "tree-key" }, key + ": ");

  if (value !== null && typeof value === "object") {
    const isArray = Array.isArray(value);
    const entries = Object.entries(value);
    const size = (isArray ? "[ ] " : "{ } ") + entries.length + (entries.length === 1 ? " item" : " items");
    return el(
      "details",
      { open: "" },
      el("summary", {}, label, el("span", { class: "tree-meta" }, size)),
      el("div", { class: "tree-children" }, ...entries.map(([k, v]) => treeNode(v, isArray ? `[${k}]` : k)))
    );
  }

  const type = value === null ? "null" : typeof value;
  return el("div", {}, label, el("span", { class: "tree-" + type }, JSON.stringify(value)));
}

function viewer(raw) {
  if (raw === null || raw === undefined || raw === "") {
    return el("p", { class: "tone-muted" }, "No data");
  }

  const text = typeof raw === "string" ? raw : JSON.stringify(raw, null, 2);
  const parsed = parseJSON(raw);
  if (parsed === null || typeof parsed !== "object") {
    return el("div", { class: "viewer" }, el("pre", {}, text));
  }

  const tree = el("div", { class: "tree" }, treeNode(parsed));
  const source = el("pre", { hidden: "" }, text);
  const setAll = (open) => tree.querySelectorAll("details").forEach((node) => (node.open = open));
  const button = (label, onclick, props = {}) =>
    el("button", { type: "button", class: "btn btn-small", onclick, ...props }, label);
  const rawButton = button(
    "Raw",
    () => {
      source.hidden = !source.hidden;
      tree.hidden = !source.hidden;
      rawButton.setAttribute("aria-pressed", String(!source.hidden));
    },
    { "aria-pressed": "false" }
  );

  return el(
    "div",
    {},
    el("div", { class: "viewer-tools" }, button("Expand all", () => setAll(true)), button("Collapse all", () => setAll(false)), rawButton, copyButton("Copy", text)),
    el("div", { class: "viewer" }, tree, source)
  );
}

function messageCard(title, body, headers) {
  const panels = { Body: viewer(body), Headers: viewer(headers) };
  const tabs = Object.keys(panels).map((name) =>
    el("button", { type: "button", role: "tab", class: "btn btn-small", onclick: () => select(name) }, name)
  );
  function select(name) {
    tabs.forEach((tab) => tab.setAttribute("aria-selected", String(tab.textContent === name)));
    for (const [key, panel] of Object.entries(panels)) panel.hidden = key !== name;
  }
  select("Body");

  return el(
    "section",
    { class: "card" },
    el("div", { class: "card-head" }, el("h2", {}, title), el("div", { class: "tabs", role: "tablist", "aria-label": title }, ...tabs)),
    el("div", { class: "card-body" }, ...Object.values(panels))
  );
}

// Durasi query disimpan dalam nanodetik; tampilan memakai mikrodetik
function queryTime(query) {
  return (query.duration || 0) / 1000;
}

// repeatedQueries mencari query yang sama kecuali nilainya, tanda umum masalah N+1
function repeatedQueries(queries) {
  const counts = new Map();
  for (const { sql } of queries) {
    // SQLite menulis nilai dengan kutip ganda, sama seperti nama kolom di PostgreSQL, jadi hanya yang setelah "=" dianggap nilai
    const shape = sql
      .replace(/'(?:[^']|'')*'/g, "?")
      .replace(/=\s*"[^"]*"(?!\.)/g, "= ?")
      .replace(/\b\d+(?:\.\d+)?\b/g, "?");
    counts.set(shape, (counts.get(shape) || 0) + 1);
  }
  return [...counts].filter(([, count]) => count >= 3).sort((a, b) => b[1] - a[1]);
}

function queriesCard(queries) {
  if (queries.length === 0) {
    return el(
      "section",
      { class: "card" },
      el("div", { class: "card-head" }, el("h2", {}, "Database queries")),
      el(
        "p",
        { class: "card-body empty-inline" },
        "None captured. If this endpoint uses the database, pass the request context to GORM: ",
        el("code", {}, "db.WithContext(c.UserContext())")
      )
    );
  }

  const times = queries.map(queryTime);
  const slowest = Math.max(...times);
  return el(
    "section",
    { class: "card" },
    el(
      "div",
      { class: "card-head" },
      el("h2", {}, `Database queries (${queries.length})`),
      el("span", { class: "tone-muted" }, formatDuration(times.reduce((sum, time) => sum + time, 0)) + " total")
    ),
    ...repeatedQueries(queries).map(([shape, count]) =>
      el(
        "div",
        { class: "hint hint-warning" },
        `The same query ran ${count} times. Loading the rows in one query (for example with Preload) is usually faster.`,
        el("pre", { class: "tone-muted" }, shape)
      )
    ),
    ...queries.map((query, index) =>
      el(
        "div",
        { class: "query" },
        el(
          "div",
          { class: "query-meta" },
          el("span", {}, "#" + (index + 1)),
          el("span", {}, formatDuration(times[index])),
          el("span", {}, query.rows_affected >= 0 ? plural(query.rows_affected, "row") : "rows unknown"),
          query.error ? el("span", { class: "tone-red" }, "Failed") : null
        ),
        meter(times[index], slowest),
        el("pre", {}, query.sql),
        query.error ? el("pre", { class: "query-error" }, query.error) : null
      )
    )
  );
}

function fact(name, value) {
  return el("div", {}, el("dt", {}, name), el("dd", {}, value || "Unknown"));
}

function headline(log, queries) {
  const outcome = log.status_code >= 500 ? "Failed on the server" : log.status_code >= 400 ? "Rejected" : log.status_code >= 300 ? "Redirected" : "Succeeded";
  const database = queries.length ? ` and ran ${plural(queries.length, "database query")}` : "";
  return `${outcome} with ${log.status_code} ${statusText(log.status_code)}. It took ${formatDuration(log.duration)}${database}.`;
}

function timing(log, queries) {
  const database = Math.min(log.duration, queries.reduce((sum, query) => sum + queryTime(query), 0));
  if (!database) return null;
  const parts = [
    ["fill-db", "Database", database],
    ["fill-app", "App code and everything else", log.duration - database],
  ];
  return el(
    "div",
    { class: "timing" },
    el(
      "div",
      { class: "timing-bar", "aria-hidden": "true" },
      ...parts.map(([fill, , time]) => {
        const part = el("span", { class: fill });
        part.style.width = (time / log.duration) * 100 + "%";
        return part;
      })
    ),
    el("ul", { class: "legend" }, ...parts.map(([fill, label, time]) => el("li", {}, el("span", { class: "swatch " + fill }), `${label}: ${formatDuration(time)}`)))
  );
}

const SKIPPED_HEADERS = ["host", "content-length", "accept-encoding", "connection"];

function toCurl(log) {
  const quote = (text) => "'" + String(text).replace(/'/g, "'\\''") + "'";
  const contentType = String((log.headers || {})["Content-Type"] || "");
  // Body yang hanya disimpan sebagai ringkasan atau terpotong tidak dapat dikirim ulang
  const partial = log.body && (/^\[(BINARY|STREAM|COMPRESSED|MULTIPART)\b/.test(log.body) || log.body.endsWith("[TRUNCATED]") || contentType.startsWith("multipart/"));

  const lines = [`curl -X ${quote(log.method)} ${quote(location.origin + log.url)}`];
  for (const [name, value] of Object.entries(log.headers || {})) {
    const skip = SKIPPED_HEADERS.includes(name.toLowerCase()) || (partial && name.toLowerCase() === "content-type");
    if (!skip) lines.push(`-H ${quote(name + ": " + value)}`);
  }
  if (log.body && !partial) lines.push(`--data-raw ${quote(log.body)}`);
  return lines.join(" \\\n  ") + (partial ? "\n# The request body was not stored in full, so it is left out." : "");
}

async function copyText(text) {
  if (navigator.clipboard) return navigator.clipboard.writeText(text);
  // Clipboard API hanya tersedia di HTTPS atau localhost
  const area = el("textarea", { class: "copy-area", readonly: "" });
  area.value = text;
  document.body.append(area);
  area.select();
  const copied = document.execCommand("copy");
  area.remove();
  if (!copied) throw new Error("copy failed");
}

function copyButton(label, text) {
  const button = el("button", { type: "button", class: "btn btn-small" }, label);
  button.addEventListener("click", async () => {
    try {
      await copyText(text);
      button.textContent = "Copied";
    } catch {
      button.textContent = "Could not copy";
    }
    setTimeout(() => (button.textContent = label), 2000);
  });
  return button;
}

async function loadDetail() {
  const container = document.getElementById("detail");
  try {
    const log = await api("/logs/" + location.pathname.split("/").filter(Boolean).pop());
    document.title = `${log.method} ${log.url} - JejakAPI`;
    const queries = (log.sql_queries && log.sql_queries.queries) || [];
    container.replaceChildren(
      el(
        "section",
        { class: "card" },
        el(
          "div",
          { class: "card-head" },
          el("div", { class: "summary" }, statusLabel(log.status_code), methodLabel(log.method), el("span", { class: "summary-url" }, log.url)),
          copyButton("Copy as cURL", toCurl(log))
        ),
        el(
          "div",
          { class: "card-body" },
          el("p", { class: "headline" }, headline(log, queries))
        ),
        timing(log, queries),
        el(
          "dl",
          { class: "facts card-body" },
          fact("Time", formatTimestamp(log.created_at) + " (" + formatAge(log.created_at) + ")"),
          fact("Client IP", log.ip),
          fact("User agent", log.user_agent)
        )
      ),
      el("div", { class: "exchange" }, messageCard("Request", log.body, log.headers), messageCard("Response", log.response_body, log.response_headers)),
      queriesCard(queries)
    );
  } catch (error) {
    container.replaceChildren(el("p", { class: "message", role: "alert" }, "Could not load this log: " + error.message));
  }
}

const listURL = sessionStorage.getItem("jejakapi:list");
if (listURL && listURL.startsWith(BASE)) document.getElementById("back-link").href = listURL;

loadDetail();
