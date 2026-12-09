import "./vendor/chart.js/chart.umd.min.js";
import { t } from "./i18n.js";

const minute = 60;
const hour = 60 * minute;
const day = 24 * hour;
const maxRange = 90 * day;
const presets = [
  [5, "minute", minute], [15, "minute", minute], [30, "minute", minute],
  [1, "hour", hour], [6, "hour", hour], [24, "hour", hour],
  [7, "day", day], [30, "day", day], [90, "day", day],
];

const dialog = document.querySelector("#queue-slot-history");
const trigger = document.querySelector("#queue-history-trigger");
const queueSummary = document.querySelector("#queue-history-queues");
const period = document.querySelector("#queue-history-period");
const dates = document.querySelector("#queue-history-dates");
const status = document.querySelector("#queue-history-status");
const plot = document.querySelector("#queue-history-plot");
const canvas = plot.querySelector("canvas");
const options = presets.map(([value, unit, seconds]) => {
  const option = new Option("", value * seconds);
  period.add(option, period.lastElementChild);
  return { option, value, unit };
});

let queueNames = [];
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

function renderQueueSummary() {
  const language = document.documentElement.lang;
  queueSummary.hidden = queueNames.length === 0;
  queueSummary.textContent = queueNames.length <= 3
    ? new Intl.ListFormat(language).format(queueNames)
    : t("queueSelectedCount", { count: new Intl.NumberFormat(language).format(queueNames.length) });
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
    const y = point.total_slots > 0 ? Math.min(100, 100 * point.used_slots / point.total_slots) : null;
    values.push({ x: point.at, y, used: point.used_slots, total: point.total_slots });
  }
  return values;
}

function renderChart() {
  clearChart();
  const { points, step_seconds: step } = history;
  const values = chartPoints(points, step);
  if (!values.some(point => point.y !== null)) {
    setStatus(points.length ? "queueHistoryZeroCapacity" : "queueHistoryEmpty");
    return;
  }
  setStatus(step > minute ? "queueHistoryAverage" : undefined);
  const language = document.documentElement.lang;
  const styles = getComputedStyle(canvas);
  const color = name => styles.getPropertyValue(name).trim();
  const counts = new Intl.NumberFormat(language, { maximumFractionDigits: 2 });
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
      borderColor: color("--queue-history-line"),
      backgroundColor: color("--queue-history-line"),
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
                t("queueOverviewSlotCount", { used: counts.format(raw.used), total: counts.format(raw.total) }),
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
  if (!queueNames.length) {
    setStatus("queueHistoryNoQueues");
    return;
  }
  const controller = new AbortController();
  request = controller;
  setStatus("historyLoading");
  try {
    const query = new URLSearchParams({ kind: "queue", view: "queue_slots", from, to });
    for (const name of queueNames) query.append("name", name);
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]);
    const response = await fetch(`/api/metrics/history?${query}`, { signal });
    if (request !== controller) return;
    if (response.status === 401) {
      location.replace("/login");
      return;
    }
    const body = await response.json();
    if (request !== controller) return;
    if (!response.ok) {
      if (body.code === "metrics_disabled") {
        period.closest("label").hidden = true;
        dates.hidden = true;
        setStatus("queueHistoryDisabled");
        return;
      }
      throw new Error("Could not load queue metrics history");
    }
    history = body;
    renderChart();
  } catch {
    if (request === controller) {
      history = undefined;
      clearChart();
      setStatus("queueHistoryError");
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

period.addEventListener("change", () => {
  dates.hidden = period.value !== "custom";
  if (dates.hidden) {
    loadPreset();
    return;
  }
  dates.elements.from.value = localDate(range.from);
  dates.elements.to.value = localDate(range.to);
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

export function updateQueueSlotHistoryQueues(names) {
  const next = [...names].sort();
  if (next.length === queueNames.length && next.every((name, index) => name === queueNames[index])) return;
  queueNames = next;
  if (dialog.open) {
    renderQueueSummary();
    loadSelectedRange();
  }
}

trigger.addEventListener("click", () => {
  if (dialog.open) return;
  period.closest("label").hidden = false;
  dates.hidden = period.value !== "custom";
  renderQueueSummary();
  dialog.showModal();
  loadSelectedRange();
});

function closeHistory(event) {
  event.preventDefault();
  dialog.close();
  request?.abort();
  request = undefined;
  history = undefined;
  clearChart();
  trigger.focus();
}

dialog.querySelector("form[method='dialog']").addEventListener("submit", closeHistory);
dialog.addEventListener("cancel", closeHistory);

translatePresets();
period.value = day;
document.addEventListener("languagechange", () => {
  translatePresets();
  if (!dialog.open) return;
  renderQueueSummary();
  if (history) renderChart();
  else setStatus(statusKey);
});
document.addEventListener("themechange", () => {
  if (history) renderChart();
});
