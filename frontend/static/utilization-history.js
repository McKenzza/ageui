import "./vendor/chart.js/chart.umd.min.js";
import { t } from "./i18n.js";
import { shortNode } from "./jobs.js";
import { formatMemory } from "./memory-size.js";

const minute = 60;
const hour = 60 * minute;
const day = 24 * hour;
const maxRange = 90 * day;
const presets = [
  [5, "minute", minute], [15, "minute", minute], [30, "minute", minute],
  [1, "hour", hour], [6, "hour", hour], [24, "hour", hour],
  [7, "day", day], [30, "day", day], [90, "day", day],
];

const dialog = document.querySelector("#utilization-history");
const heading = document.querySelector("#utilization-history-heading");
const summary = document.querySelector("#utilization-history-selection");
const period = document.querySelector("#utilization-history-period");
const dates = document.querySelector("#utilization-history-dates");
const status = document.querySelector("#utilization-history-status");
const plot = document.querySelector("#utilization-history-plot");
const canvas = plot.querySelector("canvas");
const options = presets.map(([value, unit, seconds]) => {
  const option = new Option("", value * seconds);
  period.add(option, period.lastElementChild);
  return { option, value, unit };
});

const selections = { queue: [], node: [] };
const periods = new Map();
const metrics = {
  queue_slots: { kind: "queue", heading: "queueHistoryHeading", counts: "queueOverviewSlotCount", used: "used_slots", total: "total_slots" },
  node_cpu: { kind: "node", heading: "nodeCPUHistoryHeading", counts: "nodeOverviewCPUCount", used: "used", total: "total" },
  node_ram: { kind: "node", heading: "nodeRAMHistoryHeading", counts: "nodeMemoryUsage", used: "used", total: "total" },
};
let opener;
let view;
let metric;
let request;
let range;
let history;
let chart;
let statusKey;

function translatePresets() {
  const language = document.documentElement.lang;
  for (const { option, value, unit } of options) {
    option.textContent = new Intl.NumberFormat(language, { style: "unit", unit, unitDisplay: "short" }).format(value);
  }
}

function renderSelection() {
  const language = document.documentElement.lang;
  const names = selections[metric.kind];
  const nodes = metric.kind === "node";
  heading.textContent = t(metric.heading);
  summary.hidden = !names.length;
  const count = new Intl.NumberFormat(language).format(names.length);
  summary.textContent = names.length <= 3
    ? new Intl.ListFormat(language).format(nodes ? names.map(shortNode) : names)
    : nodes ? `${t("nodesTab")} (${count})` : t("queueSelectedCount", { count });
}

function setStatus(key) {
  statusKey = key;
  status.textContent = key ? t(key) : "";
  status.hidden = !key;
}

function clearChart() {
  chart?.destroy();
  chart = undefined;
  plot.hidden = true;
}

function chartPoints(points, step) {
  const values = [];
  for (const point of points) {
    const previous = values.at(-1);
    if (previous && point.at - previous.x > step) {
      values.push({ x: previous.x + step, y: null });
    }
    const used = point[metric.used];
    const total = point[metric.total];
    const y = total > 0 ? Math.min(100, 100 * used / total) : null;
    values.push({ x: point.at, y, used, total });
  }
  return values;
}

function renderChart() {
  clearChart();
  const { points, step_seconds: step } = history;
  const values = chartPoints(points, step);
  if (!values.some(point => point.y !== null)) {
    setStatus(points.length ? "queueHistoryZeroCapacity" : "utilizationHistoryEmpty");
    return;
  }
  setStatus(step > minute ? "utilizationHistoryAverage" : undefined);
  const language = document.documentElement.lang;
  const styles = getComputedStyle(canvas);
  const color = name => styles.getPropertyValue(name).trim();
  const counts = new Intl.NumberFormat(language, { maximumFractionDigits: 2 });
  const formatCount = view === "node_ram" ? value => formatMemory(value, counts) : value => counts.format(value);
  const percent = new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 });
  const time = new Intl.DateTimeFormat(language, { dateStyle: "medium", timeStyle: "short" });
  const first = values[0].x;
  const last = values.at(-1).x;
  const axisDates = new Intl.DateTimeFormat(language, last - first > day
    ? { month: "short", day: "numeric" }
    : { hour: "numeric", minute: "2-digit" });
  const padding = first === last ? step / 2 : Math.min(step / 2, (last - first) * .03);
  const tickColor = color("--muted");
  const gridColor = color("--divider");
  const markerRadius = values.length < 60 ? 2 : 0;
  plot.hidden = false;
  chart = new globalThis.Chart(canvas, {
    type: "line",
    data: { datasets: [{
      data: values,
      borderColor: color("--utilization-history-line"),
      backgroundColor: color("--utilization-history-line"),
      borderWidth: 2,
      pointRadius: markerRadius,
      pointHoverRadius: 4,
      spanGaps: false,
    }] },
    options: {
      animation: false,
      parsing: false,
      normalized: true,
      maintainAspectRatio: false,
      interaction: { mode: "nearest", axis: "x", intersect: false },
      scales: {
        x: {
          type: "linear", min: first - padding, max: last + padding,
          grid: { display: false },
          ticks: {
            color: tickColor, maxTicksLimit: 6, maxRotation: 0,
            callback(value, index, ticks) {
              const label = axisDates.format(value * 1000);
              return index > 0 && axisDates.format(ticks[index - 1].value * 1000) === label ? null : label;
            },
          },
        },
        y: {
          min: 0, max: 100, grid: { color: gridColor },
          ticks: { color: tickColor, stepSize: 25, callback: value => percent.format(value / 100) },
        },
      },
      plugins: {
        legend: { display: false },
        tooltip: {
          displayColors: false,
          backgroundColor: color("--surface"),
          borderColor: color("--field-border"),
          borderWidth: 1,
          titleColor: color("--text"),
          bodyColor: color("--text"),
          callbacks: {
            title([item]) {
              const start = new Date(Math.max(range.from, item.raw.x) * 1000);
              if (step === minute) return time.format(start);
              const end = new Date(Math.min(range.to, item.raw.x + step) * 1000);
              return time.formatRange(start, end);
            },
            label({ raw }) {
              return [
                t(metric.counts, { used: formatCount(raw.used), total: formatCount(raw.total) }),
                percent.format(raw.y / 100),
              ];
            },
          },
        },
      },
    },
  });
}

async function loadHistory(from, to) {
  request?.abort();
  request = undefined;
  range = { from, to };
  history = undefined;
  clearChart();
  const names = selections[metric.kind];
  if (!names.length) {
    setStatus(metric.kind === "node" ? "nodeHistoryNoNodes" : "queueHistoryNoQueues");
    return;
  }
  const controller = new AbortController();
  request = controller;
  setStatus("historyLoading");
  try {
    const body = new URLSearchParams({ kind: metric.kind, view, from, to });
    for (const name of names) body.append("name", name);
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]);
    const response = await fetch("/api/metrics/history", { method: "POST", body, signal });
    if (request !== controller) return;
    if (response.status === 401) {
      location.replace("/login");
      return;
    }
    const result = await response.json();
    if (request !== controller) return;
    if (!response.ok) {
      if (result.code === "metrics_disabled") {
        period.closest("label").hidden = true;
        dates.hidden = true;
        setStatus("utilizationHistoryDisabled");
        return;
      }
      throw new Error("Could not load utilization history");
    }
    history = result;
    renderChart();
  } catch {
    if (request === controller) {
      history = undefined;
      clearChart();
      setStatus("utilizationHistoryError");
    }
  }
}

function loadPreset() {
  const to = Math.floor(Date.now() / 1000) + 1;
  void loadHistory(to - Number(period.value), to);
}

function localDate(seconds) {
  const date = new Date(seconds * 1000);
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}

function updateDates() {
  dates.hidden = period.value !== "custom";
  if (!dates.hidden) {
    dates.elements.from.value = localDate(range.from);
    dates.elements.to.value = localDate(range.to);
  }
}

period.addEventListener("change", () => {
  updateDates();
  if (dates.hidden) loadPreset();
});

dates.addEventListener("submit", event => {
  event.preventDefault();
  const from = Date.parse(dates.elements.from.value) / 1000;
  const to = Date.parse(dates.elements.to.value) / 1000;
  if (!Number.isFinite(from) || !Number.isFinite(to) || from < 0 || from >= to || to - from > maxRange) {
    setStatus("queueHistoryInvalidRange");
    return;
  }
  void loadHistory(from, to);
});

function loadSelectedRange() {
  if (period.value === "custom" && range) void loadHistory(range.from, range.to);
  else loadPreset();
}

export function updateUtilizationSelection(kind, names) {
  const next = [...names].sort();
  const previous = selections[kind];
  if (next.length === previous.length && next.every((name, index) => name === previous[index])) return;
  selections[kind] = next;
  if (dialog.open && metric.kind === kind) {
    renderSelection();
    loadSelectedRange();
  }
}

function openHistory(event) {
  if (dialog.open) return;
  opener = event.currentTarget;
  view = opener.dataset.utilizationHistory;
  metric = metrics[view];
  const saved = periods.get(view);
  period.value = saved?.value ?? day;
  range = saved?.range;
  period.closest("label").hidden = false;
  updateDates();
  renderSelection();
  dialog.showModal();
  loadSelectedRange();
}

for (const trigger of document.querySelectorAll("[data-utilization-history]")) {
  trigger.addEventListener("click", openHistory);
}

function closeHistory(event) {
  event.preventDefault();
  periods.set(view, { value: period.value, range });
  dialog.close();
  request?.abort();
  request = undefined;
  history = undefined;
  clearChart();
  opener.focus();
}

dialog.querySelector("form[method='dialog']").addEventListener("submit", closeHistory);
dialog.addEventListener("cancel", closeHistory);

translatePresets();
document.addEventListener("languagechange", () => {
  translatePresets();
  if (!dialog.open) return;
  renderSelection();
  if (history) renderChart();
  else setStatus(statusKey);
});
document.addEventListener("themechange", () => {
  if (history) renderChart();
});
