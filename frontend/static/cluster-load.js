import "./vendor/chart.js/chart.umd.min.js";
import { chartEvents, loadChartEvents } from "./chart-events.js";
import { timeZoom } from "./chart-zoom.js";
import { usageBands, usageAxis } from "./usage-bands.js";
import { chartPoints } from "./usage-points.js";
import { dateFormat } from "./time-zone.js";
import { t } from "./i18n.js";

const period = document.querySelector("#cluster-period");
const plot = document.querySelector("#cluster-plot");
const canvas = plot.querySelector("canvas");
const status = document.querySelector("#cluster-load-status");
const hour = 3600;
const day = 24 * hour;
const metrics = [
  { view: "node_cpu", label: "CPU", light: "#2154c5", dark: "#8bb4ff" },
  { view: "node_ram", label: "RAM", light: "#087b62", dark: "#59d1b3" },
  { view: "queue_slots", light: "#963c96", dark: "#f0a3ec" },
];
const hidden = new Set();
let names, controller, chart, result;
let loadedAt = 0;

function translatePeriods() {
  const selected = period.value || String(day);
  period.replaceChildren(...[hour, 6 * hour, day, 7 * day, 30 * day].map(seconds => {
    const unit = seconds > day ? "day" : "hour";
    const format = new Intl.NumberFormat(document.documentElement.lang, { style: "unit", unit, unitDisplay: "short" });
    return new Option(format.format(seconds / (unit === "day" ? day : hour)), seconds);
  }));
  period.value = selected;
}

function message(text) {
  status.textContent = text;
  status.hidden = !text;
}

function clear() {
  chart?.destroy();
  chart = undefined;
  plot.hidden = true;
}

async function series(metric, range, signal) {
  const slots = metric.view === "queue_slots";
  const kind = slots ? "queue" : "node";
  if (!names[kind].length) return { metric, error: "utilizationHistoryEmpty" };
  const body = new URLSearchParams({ kind, view: metric.view, ...range });
  for (const name of names[kind]) body.append("name", name);
  try {
    const response = await fetch("/api/metrics/history", { method: "POST", body, signal });
    if (response.status === 401) location.replace("/login");
    const data = await response.json();
    if (data.code === "metrics_disabled") return { metric, error: "utilizationHistoryDisabled" };
    if (!response.ok) throw new Error("Missing history");
    const points = chartPoints(data.points ?? [], data.step_seconds, slots);
    if (!points.some(point => point.y != null)) return { metric, error: "utilizationHistoryEmpty" };
    return { metric, points, averaged: data.step_seconds > 60 };
  } catch {
    return { metric, error: "utilizationHistoryError" };
  }
}

function render() {
  clear();
  if (!result) return;
  const { range, lines } = result;
  const label = metric => metric.label ?? t("slots");
  const failures = lines.filter(line => line.error);
  const available = lines.filter(line => !line.error);
  if (!available.length && lines.every(line => line.error === lines[0].error)) {
    message(t(lines[0].error));
    return;
  }
  const notices = failures.map(line => label(line.metric) + " · " + t(line.error));
  if (available.some(line => line.averaged)) notices.push(t("utilizationHistoryAverage"));
  message(notices.join(" "));
  if (!available.length) return;
  const language = document.documentElement.lang;
  const style = getComputedStyle(canvas);
  const color = style.getPropertyValue("--muted").trim();
  const grid = style.getPropertyValue("--divider").trim();
  const dark = document.documentElement.dataset.theme === "dark";
  const time = dateFormat(language, { dateStyle: "medium", timeStyle: "short" });
  const ticks = dateFormat(language, range.to - range.from > day
    ? { day: "numeric", month: "short" } : { hour: "2-digit", minute: "2-digit" });
  const percent = new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 });
  const datasets = available.map(({ metric, points }) => ({
    label: label(metric), data: points, hidden: hidden.has(metric.view),
    borderColor: dark ? metric.dark : metric.light, borderWidth: 2,
    // An isolated measurement has no line segment to make it visible.
    pointRadius: points.map((point, i) => point.y != null &&
      points[i - 1]?.y == null && points[i + 1]?.y == null ? 3 : 0),
    pointHoverRadius: 4, pointHitRadius: 8,
  }));
  if (datasets.every(dataset => dataset.hidden)) datasets[0].hidden = false;
  plot.hidden = false;
  chart = new globalThis.Chart(canvas, {
    type: "line",
    data: { datasets },
    plugins: [usageBands, timeZoom(), chartEvents("cluster", null, [], () => result.events)],
    options: {
      animation: false, parsing: false, maintainAspectRatio: false,
      layout: { padding: { top: 26 } },
      interaction: { mode: "nearest", axis: "x", intersect: false },
      scales: {
        x: {
          type: "linear", min: range.from, max: range.to,
          grid: { display: false },
          ticks: { color, count: plot.clientWidth < 500 ? 4 : 9, maxRotation: 0,
            callback: value => ticks.format(value * 1000) },
        },
        y: usageAxis(color, grid, value => percent.format(value / 100)),
      },
      plugins: {
        legend: {
          position: "bottom", labels: { color, boxWidth: 18, boxHeight: 2, padding: 16 },
          onClick(_, { datasetIndex }, legend) {
            const current = legend.chart;
            const visible = current.isDatasetVisible(datasetIndex);
            if (visible && current.getVisibleDatasetCount() === 1) return;
            const key = available[datasetIndex].metric.view;
            if (visible) hidden.add(key);
            else hidden.delete(key);
            current.setDatasetVisibility(datasetIndex, !visible);
            current.update("none");
          },
        },
        tooltip: { callbacks: {
          title: items => time.format(items[0].parsed.x * 1000),
          label: item => item.dataset.label + " · " + percent.format(item.parsed.y / 100),
        } },
      },
    },
  });
}

async function load() {
  controller?.abort();
  controller = new AbortController();
  const { signal } = controller;
  const to = Math.floor(Date.now() / 1000);
  const range = { from: to - Number(period.value), to };
  loadedAt = Date.now();
  message(t("historyLoading"));
  const timeout = AbortSignal.any([signal, AbortSignal.timeout(10000)]);
  const lines = await Promise.all(metrics.map(metric => series(metric, range, timeout)));
  if (signal.aborted) return;
  result = { range, lines };
  render();
  if (!chart) return;
  const events = await loadChartEvents(range, signal);
  if (signal.aborted) return;
  result.events = events;
  chart?.update("none");
}

export function updateClusterLoad(nodes, queues, force) {
  names = { node: nodes.map(item => item.name), queue: queues.map(item => item.name) };
  // Leave the selected interval in place during automatic snapshot refreshes.
  const zoomed = chart && (chart.scales.x.min !== result.range.from || chart.scales.x.max !== result.range.to);
  if (!force && (zoomed || Date.now() - loadedAt < 300000)) return;
  void load();
}

export function closeClusterLoad() {
  controller?.abort();
  clear();
  names = undefined;
  result = undefined;
  loadedAt = 0;
}

translatePeriods();
period.addEventListener("change", () => {
  clear();
  result = undefined;
  void load();
});
document.addEventListener("languagechange", () => {
  translatePeriods();
  if (result) render();
});
document.addEventListener("themechange", () => { if (result) render(); });
document.addEventListener("thresholdchange", () => chart?.update("none"));
