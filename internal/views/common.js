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

const METHOD_TONES = { GET: "green", POST: "blue", PUT: "yellow", PATCH: "purple", DELETE: "red" };

function methodLabel(method) {
  return el("span", { class: "method tone-" + (METHOD_TONES[method] || "muted") }, method);
}

function statusLabel(status) {
  const tone = status >= 500 ? "red" : status >= 400 ? "yellow" : status >= 300 ? "blue" : status >= 200 ? "green" : "muted";
  return el("span", { class: "status tone-" + tone }, String(status));
}
