import { usageLevel } from "./usage-meter.js";
import { t } from "./i18n.js";

const batchSize = 12; // maxUtilizationSeries in backend/utilization_history.go
const hour = 3600;
const cache = new Map();
document.addEventListener("thresholdchange", () => cache.clear());
const visible = new Set();
let observer;
let pending;
let retryAt = 0;
let timer;
let gradientID = 0;
const rendered = new WeakMap();

function pathFor(points, from, step) {
  let path = "";
  let previous;
  let level;
  const stops = [];
  let start;
  let area = "";
  for (const { at, used, total } of points) {
    if (!Number.isFinite(at) || !Number.isFinite(used) || used < 0 || !(total > 0) || at < from || at >= from + hour) continue;
    const x = ((at - from) / hour * 120).toFixed(2);
    const next = usageLevel(used / total);
    if (level !== next) {
      // Split the interval between samples without blending threshold colors.
      const offset = level ? ((previous + at) / 2 - from) / hour : 0;
      if (level) stops.push({ offset, level });
      stops.push({ offset, level: next });
      level = next;
    }
    const y = (23 - 22 * Math.min(1, used / total)).toFixed(2);
    // Keep gaps in collection visible, including isolated samples.
    const gap = previous == null || at - previous > step * 1.5;
    if (gap) {
      if (previous != null) area += `V24H${start}Z`;
      start = x;
    }
    area += gap ? `M${x} ${y}` : `L${x} ${y}`;
    path += gap ? `M${x} ${y}h0.01` : `L${x} ${y}`;
    previous = at;
  }
  return path ? { stops, line: path, area: area + `V24H${start}Z` } : null;
}

function draw(row, path) {
  const current = row.querySelector(".node-spark");
  if (!path) {
    rendered.delete(row);
    current?.remove();
    return;
  }
  if (rendered.get(row) === path) return;
  rendered.set(row, path);
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 120 24");
  svg.setAttribute("preserveAspectRatio", "none");
  svg.setAttribute("aria-hidden", "true");
  const gradient = document.createElementNS(svg.namespaceURI, "linearGradient");
  gradient.id = "spark-usage-" + ++gradientID;
  gradient.setAttribute("gradientUnits", "userSpaceOnUse");
  gradient.setAttribute("x2", "120");
  for (const { offset, level } of path.stops) {
    const stop = document.createElementNS(svg.namespaceURI, "stop");
    stop.setAttribute("offset", offset);
    stop.dataset.usage = level;
    gradient.append(stop);
  }
  svg.append(gradient);
  for (const key of ["area", "line"]) {
    const curve = document.createElementNS(svg.namespaceURI, "path");
    curve.classList.add("spark-" + key);
    curve.setAttribute("d", path[key]);
    curve.setAttribute(key === "area" ? "fill" : "stroke", `url(#${gradient.id})`);
    svg.append(curve);
  }
  const spark = document.createElement("span");
  spark.className = "node-spark";
  spark.setAttribute("role", "img");
  spark.setAttribute("aria-label", row.firstElementChild.textContent + " · " + t("nodeSparkHour") + " · 0–100%");
  spark.append(svg);
  if (current) current.replaceWith(spark);
  else row.insertBefore(spark, row.querySelector("meter"));
}

function schedule() {
  clearTimeout(timer);
  timer = setTimeout(loadVisible, 50);
}

async function loadVisible() {
  if (pending || document.hidden || !visible.size) return;
  const now = Date.now();
  const groups = new Map();
  for (const card of visible) {
    const name = card.querySelector(".node-card-trigger").dataset.nodeName;
    for (const row of card.querySelectorAll("[data-spark]")) {
      const view = row.dataset.spark;
      const saved = cache.get(view + ":" + name);
      if (saved?.expires > now) {
        draw(row, saved.path);
        continue;
      }
      if (!groups.has(view)) groups.set(view, new Set());
      groups.get(view).add(name);
    }
  }
  if (retryAt > now || !groups.size) return;
  const controller = new AbortController();
  pending = controller;
  const to = Math.floor(now / 1000) + 1;
  const from = to - hour;
  try {
    await Promise.all([...groups].map(async ([view, names]) => {
      const batch = [...names].slice(0, batchSize);
      const body = new URLSearchParams({ kind: "node", mode: "separate", view, from, to });
      for (const name of batch) body.append("name", name);
      const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]);
      const response = await fetch("/api/metrics/history", { method: "POST", body, signal });
      if (response.status === 401) location.replace("/login");
      const data = await response.json();
      if (!response.ok) throw new Error(data.code);
      const series = new Map(data.series.map(item => [item.name, item.points]));
      for (const name of batch) {
        const path = pathFor(series.get(name) ?? [], from, data.step_seconds);
        cache.set(view + ":" + name, { path, expires: now + 60000 });
      }
    }));
  } catch (error) {
    if (!controller.signal.aborted) {
      retryAt = now + (error.message === "metrics_disabled" ? 300000 : 60000);
      controller.abort();
    }
  } finally {
    pending = undefined;
    schedule();
  }
}

export function observeNodeCards(cards) {
  observer?.disconnect();
  observer?.takeRecords();
  visible.clear();
  clearTimeout(timer);
  for (const [key, item] of cache) if (item.expires <= Date.now()) cache.delete(key);
  if (!cards.length || !cards[0].querySelector("[data-spark]")) {
    pending?.abort();
    return;
  }
  observer = new IntersectionObserver((entries, source) => {
    if (source !== observer) return;
    for (const entry of entries) {
      if (entry.isIntersecting) visible.add(entry.target);
      else visible.delete(entry.target);
    }
    schedule();
  });
  for (const card of cards) observer.observe(card);
}

document.addEventListener("visibilitychange", () => {
  if (document.hidden) pending?.abort();
  else schedule();
});
