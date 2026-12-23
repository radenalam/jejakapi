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
    el("div", { class: "viewer-tools" }, button("Expand all", () => setAll(true)), button("Collapse all", () => setAll(false)), rawButton),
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

function queriesCard(queries) {
  // Durasi query disimpan dalam nanodetik
  const total = queries.reduce((sum, query) => sum + (query.duration || 0), 0) / 1000;
  return el(
    "section",
    { class: "card" },
    el(
      "div",
      { class: "card-head" },
      el("h2", {}, `Database queries (${queries.length})`),
      el("span", { class: "tone-muted" }, formatDuration(total) + " total")
    ),
    ...queries.map((query, index) =>
      el(
        "div",
        { class: "query" },
        el(
          "div",
          { class: "query-meta" },
          el("span", {}, "#" + (index + 1)),
          el("span", {}, formatDuration((query.duration || 0) / 1000)),
          el("span", {}, query.rows_affected >= 0 ? query.rows_affected + (query.rows_affected === 1 ? " row" : " rows") : "rows unknown"),
          query.error ? el("span", { class: "tone-red" }, "Failed") : null
        ),
        el("pre", {}, query.sql),
        query.error ? el("pre", { class: "query-error" }, query.error) : null
      )
    )
  );
}

function fact(name, value) {
  return el("div", {}, el("dt", {}, name), el("dd", {}, value || "Unknown"));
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
          el("div", { class: "summary" }, methodLabel(log.method), el("span", { class: "summary-url" }, log.url), statusLabel(log.status_code))
        ),
        el(
          "dl",
          { class: "facts card-body" },
          fact("Duration", formatDuration(log.duration)),
          fact("Time", formatTimestamp(log.created_at)),
          fact("Client IP", log.ip),
          fact("User agent", log.user_agent)
        )
      ),
      messageCard("Request", log.body, log.headers),
      messageCard("Response", log.response_body, log.response_headers),
      ...(queries.length ? [queriesCard(queries)] : [])
    );
  } catch (error) {
    container.replaceChildren(el("p", { class: "message", role: "alert" }, "Could not load this log: " + error.message));
  }
}

const listURL = sessionStorage.getItem("jejakapi:list");
if (listURL && listURL.startsWith(BASE)) document.getElementById("back-link").href = listURL;

loadDetail();
