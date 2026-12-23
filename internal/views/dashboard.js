"use strict";

const PAGE_SIZE = 20;
const REFRESH_MS = 10000;
const FILTERS = ["q", "method", "status"];

const $ = (id) => document.getElementById(id);
let page = 1;
let recording = true;
let latestRequest = 0;

function readLocation() {
  const params = new URLSearchParams(location.search);
  page = Math.max(1, parseInt(params.get("page"), 10) || 1);
  for (const name of FILTERS) $("filter-" + name).value = params.get(name) || "";
}

// currentQuery juga disimpan di URL agar filter bertahan setelah membuka detail lalu kembali.
function currentQuery() {
  const params = new URLSearchParams();
  for (const name of FILTERS) {
    const value = $("filter-" + name).value.trim();
    if (value) params.set(name, value);
  }
  if (page > 1) params.set("page", page);
  return params;
}

function showError(text) {
  $("message").textContent = text;
  $("message").hidden = !text;
}

function setRecording(enabled) {
  recording = enabled;
  $("toggle-btn").setAttribute("aria-pressed", String(enabled));
  $("toggle-label").textContent = enabled ? "Recording" : "Paused";
  $("toggle-btn").title = enabled ? "Pause recording" : "Resume recording";
}

function logRow(log) {
  return el(
    "a",
    { class: "log-row", href: BASE + "/logs/" + encodeURIComponent(log.id) },
    methodLabel(log.method),
    el("span", { class: "log-url", title: log.url }, log.url),
    statusLabel(log.status_code),
    el("span", { class: "log-duration" }, formatDuration(log.duration)),
    el("span", { class: "log-time" }, formatTimestamp(log.created_at))
  );
}

async function loadLogs() {
  const request = ++latestRequest;
  const query = currentQuery();
  const search = query.toString();
  history.replaceState(null, "", BASE + (search ? "?" + search : ""));
  sessionStorage.setItem("jejakapi:list", location.pathname + location.search);

  query.set("page", page);
  query.set("limit", PAGE_SIZE);
  try {
    const data = await api("/logs?" + query);
    // Abaikan respons lama yang tiba setelah filter atau halaman berubah
    if (request !== latestRequest) return;

    const pages = Math.max(1, Math.ceil(data.total / PAGE_SIZE));
    if (page > pages) {
      page = pages;
      return loadLogs();
    }

    showError("");
    setRecording(data.enabled);
    const filtered = FILTERS.some((name) => $("filter-" + name).value.trim());
    const rows = (data.logs || []).map(logRow);
    if (rows.length === 0) {
      rows.push(
        el("p", { class: "empty" }, filtered ? "No logs match these filters." : "No logs yet. Send a request to your app to see it here.")
      );
    }

    // Pertahankan fokus keyboard saat auto-refresh mengganti baris
    const focused = document.activeElement && document.activeElement.getAttribute("href");
    $("logs").replaceChildren(...rows);
    if (focused) rows.find((row) => row.getAttribute("href") === focused)?.focus({ preventScroll: true });

    $("pagination").hidden = pages <= 1;
    $("page-info").textContent = `Page ${page} of ${pages} (${data.total} logs)`;
    $("prev-btn").disabled = page <= 1;
    $("next-btn").disabled = page >= pages;
  } catch (error) {
    if (request === latestRequest) showError("Could not load logs: " + error.message);
  }
}

function goTo(target) {
  page = target;
  loadLogs();
}

$("prev-btn").addEventListener("click", () => goTo(page - 1));
$("next-btn").addEventListener("click", () => goTo(page + 1));
$("refresh-btn").addEventListener("click", loadLogs);

$("toggle-btn").addEventListener("click", async () => {
  try {
    setRecording((await api("/toggle", { method: "POST" })).enabled);
    showError("");
  } catch (error) {
    showError("Could not change recording: " + error.message);
  }
});

$("clear-btn").addEventListener("click", async () => {
  if (!confirm("Delete all logs? This cannot be undone.")) return;
  try {
    await api("/logs", { method: "DELETE" });
    goTo(1);
  } catch (error) {
    showError("Could not clear logs: " + error.message);
  }
});

let searchTimer;
$("filter-q").addEventListener("input", () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => goTo(1), 300);
});
$("filter-method").addEventListener("change", () => goTo(1));
$("filter-status").addEventListener("change", () => goTo(1));
$("filters").addEventListener("submit", (event) => {
  event.preventDefault();
  clearTimeout(searchTimer);
  goTo(1);
});

setInterval(() => {
  if (recording && page === 1 && !document.hidden) loadLogs();
}, REFRESH_MS);

readLocation();
loadLogs();
