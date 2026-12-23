"use strict";

const BASE = "/jejakapi";

// el membuat elemen DOM. Teks selalu masuk sebagai text node, sehingga isi log tidak pernah dibaca sebagai HTML.
function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  for (const [name, value] of Object.entries(props)) {
    if (name === "class") node.className = value;
    else if (name.startsWith("on")) node.addEventListener(name.slice(2), value);
    else node.setAttribute(name, value);
  }
  node.append(...children.filter((child) => child !== null && child !== undefined));
  return node;
}

async function api(path, options) {
  const response = await fetch(BASE + "/api" + path, options);
  if (!response.ok) {
    const body = await response.json().catch(() => ({}));
    throw new Error(body.error || "HTTP " + response.status);
  }
  return response.json();
}

function formatDuration(microseconds) {
  if (microseconds < 1000) return Math.round(microseconds) + " μs";
  if (microseconds < 1000000) return (microseconds / 1000).toFixed(microseconds < 10000 ? 1 : 0) + " ms";
  return (microseconds / 1000000).toFixed(2) + " s";
}

function formatTimestamp(timestamp) {
  return new Date(timestamp).toLocaleString();
}

function formatAge(timestamp) {
  const seconds = Math.max(0, Math.round((Date.now() - new Date(timestamp)) / 1000));
  if (seconds < 5) return "just now";
  if (seconds < 60) return seconds + "s ago";
  if (seconds < 3600) return Math.floor(seconds / 60) + "m ago";
  if (seconds < 86400) return Math.floor(seconds / 3600) + "h ago";
  return Math.floor(seconds / 86400) + "d ago";
}

function plural(count, word) {
  if (count === 1) return "1 " + word;
  return count.toLocaleString() + " " + (word.endsWith("y") ? word.slice(0, -1) + "ies" : word + "s");
}

const STATUS_TEXT = {
  200: "OK", 201: "Created", 202: "Accepted", 204: "No Content", 206: "Partial Content",
  301: "Moved Permanently", 302: "Found", 303: "See Other", 304: "Not Modified", 307: "Temporary Redirect", 308: "Permanent Redirect",
  400: "Bad Request", 401: "Unauthorized", 403: "Forbidden", 404: "Not Found", 405: "Method Not Allowed", 408: "Request Timeout",
  409: "Conflict", 410: "Gone", 413: "Payload Too Large", 415: "Unsupported Media Type", 422: "Unprocessable Entity", 429: "Too Many Requests",
  500: "Internal Server Error", 501: "Not Implemented", 502: "Bad Gateway", 503: "Service Unavailable", 504: "Gateway Timeout",
};

function statusText(status) {
  if (STATUS_TEXT[status]) return STATUS_TEXT[status];
  return status >= 500 ? "Server error" : status >= 400 ? "Client error" : status >= 300 ? "Redirect" : "OK";
}

function statusLabel(status) {
  const kind = status >= 500 ? "server" : status >= 400 ? "client" : "ok";
  return el(
    "span",
    { class: "status" },
    el("span", { class: "dot fill-" + kind, "aria-hidden": "true" }),
    el("span", { class: "status-code" }, String(status)),
    el("span", { class: "status-text", title: statusText(status) }, statusText(status))
  );
}

function methodLabel(method) {
  return el("span", { class: "method" }, method);
}

// meter menggambar batang kecil; lebar diatur lewat CSSOM karena CSP melarang atribut style.
function meter(value, max) {
  const fill = el("span");
  fill.style.width = (max > 0 ? Math.max(2, (value / max) * 100) : 0) + "%";
  return el("span", { class: "meter", "aria-hidden": "true" }, fill);
}
