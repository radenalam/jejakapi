"use strict";

const PAGE_SIZE = 20;
const REFRESH_MS = 10000;
const DEFAULT_RANGE = "24h";
const PLOT_HEIGHT = 140;
const SERIES = [
  { key: "server_errors", label: "Server errors", fill: "fill-server" },
  { key: "client_errors", label: "Client errors", fill: "fill-client" },
  { key: "ok", label: "OK", fill: "fill-ok" },
];

const $ = (id) => document.getElementById(id);
const statusTabs = [...document.querySelectorAll("#status-tabs button")];
let page = 1;
let status = "";
let recording = true;
let latestRequest = 0;
let buckets = [];
let bucketMs = 0;
let activeBar = -1;

function setSelect(id, value, fallback) {
  $(id).value = value;
  if ($(id).selectedIndex < 0) $(id).value = fallback;
}

function readLocation() {
  const params = new URLSearchParams(location.search);
  page = Math.max(1, parseInt(params.get("page"), 10) || 1);
  status = params.get("status") || "";
  if (!statusTabs.some((tab) => tab.dataset.status === status)) status = "";
  setSelect("filter-range", params.get("range") || DEFAULT_RANGE, DEFAULT_RANGE);
  setSelect("filter-method", params.get("method") || "", "");
  setSelect("filter-sort", params.get("sort") || "", "");
  $("filter-q").value = params.get("q") || "";
}

function setNonEmpty(params, values) {
  for (const [name, value] of Object.entries(values)) if (value) params.set(name, value);
  return params;
}

// scope adalah filter yang berlaku untuk ringkasan, grafik, dan daftar sekaligus
function scope() {
  return { method: $("filter-method").value, q: $("filter-q").value.trim() };
}

// Filter disimpan di URL agar bertahan setelah membuka detail lalu kembali
function saveLocation() {
  const range = $("filter-range").value;
  const params = setNonEmpty(new URLSearchParams(), {
    range: range === DEFAULT_RANGE ? "" : range,
    ...scope(),
    status,
    sort: $("filter-sort").value,
    page: page > 1 ? page : "",
  });
  const search = params.toString();
  history.replaceState(null, "", BASE + (search ? "?" + search : ""));
  sessionStorage.setItem("jejakapi:list", location.pathname + location.search);
}

function showError(text) {
  $("message").textContent = text;
  $("message").hidden = !text;
}

function setRecording(enabled) {
  recording = enabled;
  $("toggle-btn").setAttribute("aria-pressed", String(enabled));
  $("toggle-btn").title = enabled ? "Pause recording" : "Resume recording";
  $("toggle-label").textContent = enabled ? "Recording" : "Paused";
  $("paused").hidden = enabled;
}

/* Ringkasan dan grafik */

function niceMax(value) {
  if (value <= 2) return 2;
  const magnitude = 10 ** Math.floor(Math.log10(value));
  return [1, 2, 4, 6, 10].map((step) => step * magnitude).find((step) => step >= value && step % 2 === 0) || 10 * magnitude;
}

function axisNumber(value) {
  return value < 10000 ? value.toLocaleString() : Intl.NumberFormat(undefined, { notation: "compact" }).format(value);
}

function bucketLabel(date) {
  const sameDaySpan = bucketMs * buckets.length <= 86400000;
  return date.toLocaleString(undefined, sameDaySpan ? { hour: "2-digit", minute: "2-digit" } : { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

function bucketRange(bucket) {
  const start = new Date(bucket.start);
  return bucketLabel(start) + " – " + bucketLabel(new Date(start.getTime() + bucketMs));
}

function renderChart() {
  const max = niceMax(Math.max(0, ...buckets.map((bucket) => bucket.total)));
  $("axis-max").textContent = axisNumber(max);
  $("axis-mid").textContent = axisNumber(max / 2);

  $("chart").replaceChildren(
    ...buckets.map((bucket, index) => {
      const bar = el("div", { class: "bar" });
      const parts = SERIES.filter(({ key }) => bucket[key] > 0);
      const available = PLOT_HEIGHT - 2 * (parts.length - 1);
      for (const { key, fill } of parts) {
        const segment = el("div", { class: "segment " + fill });
        segment.style.height = Math.max(2, (bucket[key] / max) * available) + "px";
        bar.append(segment);
      }
      bar.addEventListener("pointerenter", () => showBar(index));
      return bar;
    })
  );

  const ends = buckets.length
    ? [buckets[0].start, buckets[Math.floor(buckets.length / 2)].start, new Date(buckets[buckets.length - 1].start).getTime() + bucketMs]
    : [];
  $("chart-labels").replaceChildren(...ends.map((time) => el("span", {}, bucketLabel(new Date(time)))));
  if (activeBar >= 0) showBar(Math.min(activeBar, buckets.length - 1));

  $("chart-table").replaceChildren(
    el(
      "table",
      {},
      el("thead", {}, el("tr", {}, ...["Time", "Requests", "OK", "Client errors", "Server errors"].map((name) => el("th", { scope: "col" }, name)))),
      el(
        "tbody",
        {},
        ...buckets
          .filter((bucket) => bucket.total > 0)
          .reverse()
          .map((bucket) =>
            el("tr", {}, ...[bucketRange(bucket), bucket.total, bucket.ok, bucket.client_errors, bucket.server_errors].map((value) => el("td", {}, value.toLocaleString())))
          )
      )
    )
  );
}

function showBar(index) {
  const bars = $("chart").children;
  for (const bar of bars) bar.classList.remove("active");
  activeBar = index;
  $("tooltip").hidden = index < 0;
  if (index < 0) return;

  const bucket = buckets[index];
  bars[index].classList.add("active");
  $("tooltip").replaceChildren(
    el("div", { class: "tooltip-title" }, bucketRange(bucket)),
    ...[...SERIES].reverse().map(({ key, label, fill }) =>
      el("div", { class: "tooltip-row" }, el("span", { class: "tooltip-key " + fill }), el("strong", {}, bucket[key].toLocaleString()), label)
    )
  );

  // Letakkan di samping batang, berpindah sisi di separuh kanan agar tidak keluar dari kartu
  const wrap = $("chart-wrap").getBoundingClientRect();
  const bar = bars[index].getBoundingClientRect();
  const width = $("tooltip").offsetWidth;
  const right = bar.right - wrap.left + 8;
  const left = right + width <= wrap.width ? right : bar.left - wrap.left - width - 8;
  $("tooltip").style.left = Math.max(0, left) + "px";
}

function renderStats(stats) {
  const failed = stats.client_errors + stats.server_errors;
  const rate = stats.total ? (failed / stats.total) * 100 : 0;
  $("tile-total").textContent = stats.total.toLocaleString();
  $("tile-total-note").textContent = $("filter-range").selectedOptions[0].textContent.toLowerCase();
  $("tile-failed").textContent = stats.total ? (rate > 0 && rate < 0.1 ? "<0.1" : +rate.toFixed(1)) + "%" : "–";
  $("tile-failed-note").textContent = stats.total ? `${failed.toLocaleString()} of ${plural(stats.total, "request")}` : "";
  $("tile-avg").textContent = stats.total ? formatDuration(stats.avg_duration) : "–";
  $("tile-max").textContent = stats.total ? formatDuration(stats.max_duration) : "–";

  const counts = { "": stats.total, ok: stats.total - failed, "4xx": stats.client_errors, "5xx": stats.server_errors };
  for (const tab of statusTabs) {
    tab.setAttribute("aria-pressed", String(tab.dataset.status === status));
    tab.querySelector(".count").textContent = counts[tab.dataset.status].toLocaleString();
  }

  bucketMs = stats.bucket_seconds * 1000;
  buckets = stats.buckets.map((bucket) => ({ ...bucket, ok: bucket.total - bucket.client_errors - bucket.server_errors }));
  if (!buckets.length) activeBar = -1;
  renderChart();
}

/* Daftar log */

function logRow(log, slowest) {
  return el(
    "a",
    { class: "log-row", href: BASE + "/logs/" + encodeURIComponent(log.id) },
    statusLabel(log.status_code),
    methodLabel(log.method),
    el("span", { class: "log-url", title: log.url }, log.url),
    el("span", { class: "log-queries" }, log.query_count ? plural(log.query_count, "query") : ""),
    el("span", { class: "log-duration" }, formatDuration(log.duration), meter(log.duration, slowest)),
    el("span", { class: "log-time", title: formatTimestamp(log.created_at) }, formatAge(log.created_at))
  );
}

function emptyState(hasOlderLogs) {
  const { method, q } = scope();
  if (hasOlderLogs) {
    const showAll = () => {
      $("filter-range").value = "all";
      goTo(1);
    };
    return el(
      "div",
      { class: "empty" },
      el("strong", {}, "Nothing in this time range"),
      "Older logs are available.",
      el("div", {}, el("button", { type: "button", class: "btn", onclick: showAll }, "Show all time"))
    );
  }
  if (method || q || status) {
    const reset = () => {
      status = "";
      $("filter-method").value = "";
      $("filter-q").value = "";
      goTo(1);
    };
    return el(
      "div",
      { class: "empty" },
      el("strong", {}, "No logs match these filters"),
      el("div", {}, el("button", { type: "button", class: "btn", onclick: reset }, "Clear filters"))
    );
  }
  return el(
    "div",
    { class: "empty" },
    el("strong", {}, "No requests recorded yet"),
    "Send a request to your app and it will show up here within 10 seconds.",
    el(
      "div",
      {},
      el(
        "ol",
        {},
        el("li", {}, "Try it from a terminal: ", el("code", {}, "curl " + location.origin + "/")),
        el("li", {}, "Still empty? Install JejakAPI before you register your routes."),
        el("li", {}, "Health checks and excluded paths are never recorded.")
      )
    )
  );
}

async function load() {
  const request = ++latestRequest;
  const range = $("filter-range").value;
  const shared = { range, ...scope() };
  saveLocation();

  const statsQuery = setNonEmpty(new URLSearchParams(), shared);
  const listQuery = setNonEmpty(new URLSearchParams({ page, limit: PAGE_SIZE }), { ...shared, status, sort: $("filter-sort").value });
  try {
    const [stats, data] = await Promise.all([api("/stats?" + statsQuery), api("/logs?" + listQuery)]);
    let hasOlderLogs = false;
    if (data.total === 0 && range !== "all") {
      listQuery.set("range", "all");
      listQuery.set("limit", 1);
      hasOlderLogs = (await api("/logs?" + listQuery)).total > 0;
    }
    // Abaikan respons lama yang tiba setelah filter atau halaman berubah
    if (request !== latestRequest) return;

    const pages = Math.max(1, Math.ceil(data.total / PAGE_SIZE));
    if (page > pages) {
      page = pages;
      return load();
    }

    showError("");
    setRecording(data.enabled);
    renderStats(stats);

    const logs = data.logs || [];
    const slowest = Math.max(0, ...logs.map((log) => log.duration));
    const rows = logs.map((log) => logRow(log, slowest));
    // Pertahankan fokus keyboard saat auto-refresh mengganti baris
    const focused = document.activeElement && document.activeElement.getAttribute("href");
    $("logs").replaceChildren(...(rows.length ? rows : [emptyState(hasOlderLogs)]));
    if (focused) rows.find((row) => row.getAttribute("href") === focused)?.focus({ preventScroll: true });

    $("log-columns").hidden = rows.length === 0;
    $("pagination").hidden = pages <= 1;
    $("page-info").textContent = `Page ${page} of ${pages}`;
    $("prev-btn").disabled = page <= 1;
    $("next-btn").disabled = page >= pages;
  } catch (error) {
    if (request === latestRequest) showError("Could not load logs: " + error.message);
  }
}

function goTo(target) {
  page = target;
  return load();
}

async function toggleRecording() {
  try {
    setRecording((await api("/toggle", { method: "POST" })).enabled);
    showError("");
  } catch (error) {
    showError("Could not change recording: " + error.message);
  }
}

$("prev-btn").addEventListener("click", () => goTo(page - 1));
$("next-btn").addEventListener("click", () => goTo(page + 1));
$("refresh-btn").addEventListener("click", load);
$("toggle-btn").addEventListener("click", toggleRecording);
$("resume-btn").addEventListener("click", toggleRecording);

$("clear-btn").addEventListener("click", async () => {
  if (!confirm("Delete all logs? This cannot be undone.")) return;
  try {
    await api("/logs", { method: "DELETE" });
    goTo(1);
  } catch (error) {
    showError("Could not clear logs: " + error.message);
  }
});

for (const tab of statusTabs) {
  tab.addEventListener("click", () => {
    status = tab.dataset.status;
    goTo(1);
  });
}
for (const id of ["filter-range", "filter-method", "filter-sort"]) $(id).addEventListener("change", () => goTo(1));

let searchTimer;
$("filter-q").addEventListener("input", () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => goTo(1), 300);
});
$("filters").addEventListener("submit", (event) => {
  event.preventDefault();
  clearTimeout(searchTimer);
  goTo(1);
});

$("chart").addEventListener("pointerleave", () => showBar(-1));
$("chart").addEventListener("blur", () => showBar(-1));
$("chart").addEventListener("focus", () => {
  // Hanya untuk keyboard; klik mouse sudah ditangani pointerenter
  if (buckets.length && $("chart").matches(":focus-visible")) showBar(buckets.length - 1);
});
$("chart").addEventListener("keydown", (event) => {
  const step = { ArrowLeft: -1, ArrowRight: 1 }[event.key];
  if (!step || !buckets.length) return;
  event.preventDefault();
  showBar(Math.min(buckets.length - 1, Math.max(0, activeBar + step)));
});
$("chart-table-btn").addEventListener("click", () => {
  const showTable = $("chart-table").hidden;
  $("chart-table").hidden = !showTable;
  $("chart-wrap").hidden = showTable;
  $("chart-table-btn").setAttribute("aria-pressed", String(showTable));
  $("chart-table-btn").textContent = showTable ? "Show chart" : "Show table";
});

setInterval(() => {
  if (recording && page === 1 && !document.hidden) load();
}, REFRESH_MS);

readLocation();
load();
