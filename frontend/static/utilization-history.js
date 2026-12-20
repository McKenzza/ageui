import { chartEvents, loadChartEvents } from "./chart-events.js";
import { renderComparison } from "./node-comparison.js";
import { timeZoom } from "./chart-zoom.js";
import { usageAxis, usageBands } from "./usage-bands.js";
import { dismissOnBackdrop } from "./dialog-backdrop.js";
import { dateFormat, wallTime, wallSeconds } from "./time-zone.js";
import "./vendor/chart.js/chart.umd.min.js";
import { t } from "./i18n.js";
import { shortNode } from "./host-name.js";
import { formatMemory } from "./memory-size.js";

const minute = 60;
const hour = 60 * minute;
const day = 24 * hour;
const maxRange = 90 * day;
const linesPerPage = 12;
const lightColors = ["#2154c5", "#087b62", "#ac3c72", "#a35413", "#6b46bc", "#357187"];
const darkColors = ["#86a7ff", "#59d1b3", "#f38cb7", "#f4af66", "#bfa2ff", "#71bcd7"];
const presets = [
  [5, "minute", minute], [15, "minute", minute], [30, "minute", minute],
  [1, "hour", hour], [6, "hour", hour], [24, "hour", hour],
  [7, "day", day], [30, "day", day], [90, "day", day],
];

const dialog = document.querySelector("#utilization-history");
const heading = document.querySelector("#utilization-history-heading");
const summary = document.querySelector("#utilization-history-selection");
const period = document.querySelector("#utilization-history-period");
const jobsMetric = document.querySelector("#queue-jobs-metric");
const jobsStats = document.querySelector("#queue-jobs-stats");
const mode = document.querySelector("#utilization-history-mode");
const linePages = document.querySelector("#utilization-history-line-pages");
const linePage = document.querySelector("#utilization-history-line-page");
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
let clusterItems;
function selectedNames() {
  return clusterItems?.names ?? selections[metric.kind];
}
const periods = new Map();
const metrics = {
  queue_jobs: { kind: "queue", heading: "queueJobsHistory" },
  queue_slots: { kind: "queue", heading: "queueHistoryHeading", counts: "queueOverviewSlotCount", used: "used_slots", total: "total_slots" },
  node_cpu: { kind: "node", heading: "nodeCPUHistoryHeading", counts: "nodeOverviewCPUCount", used: "used", total: "total" },
  node_ram: { kind: "node", heading: "nodeRAMHistoryHeading", counts: "nodeMemoryUsage", used: "used", total: "total" },
};
let opener;
let view;
let metric;
let request;
let eventData;
let range;
let history;
let nodeSnapshot;
const comparison = document.querySelector("#node-comparison");
let chart;
let statusKey;

function updateLinePages() {
  const count = selectedNames().length;
  linePages.hidden = mode.value !== "separate" || count <= linesPerPage;
  if (linePages.hidden) {
    linePage.replaceChildren();
    return;
  }
  const number = new Intl.NumberFormat(document.documentElement.lang);
  const current = Number(linePage.value);
  linePage.replaceChildren(...Array.from({ length: Math.ceil(count / linesPerPage) }, (_, index) => {
    const start = index * linesPerPage;
    return new Option(`${number.format(start + 1)}–${number.format(Math.min(count, start + linesPerPage))} / ${number.format(count)}`, index);
  }));
  linePage.value = Math.min(current, linePage.options.length - 1);
}

function translatePresets() {
  const language = document.documentElement.lang;
  for (const { option, value, unit } of options) {
    option.textContent = new Intl.NumberFormat(language, { style: "unit", unit, unitDisplay: "short" }).format(value);
  }
}

function renderSelection() {
  const language = document.documentElement.lang;
  const names = selectedNames();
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
  comparison.hidden = true;
  comparison.replaceChildren();
  jobsStats.hidden = true;
  jobsStats.replaceChildren();
  chart?.destroy();
  chart = undefined;
  plot.hidden = true;
}

function chartPoints(points, step, separate) {
  const values = [];
  for (const point of points) {
    const previous = values.at(-1);
    if (previous && point.at - previous.x > step) {
      values.push({ x: previous.x + step, y: null });
    }
    const used = separate ? point.used : point[metric.used];
    const total = separate ? point.total : point[metric.total];
    const y = total > 0 ? Math.min(100, 100 * used / total) : null;
    values.push({ x: point.at, y, used, total, peak: point.peak_percent });
  }
  return values;
}

function seriesLabels() {
  const names = selectedNames();
  if (metric.kind !== "node") return new Map(names.map(name => [name, name]));
  const short = names.map(shortNode);
  const seen = new Set();
  const duplicates = new Set();
  for (const name of short) {
    if (seen.has(name)) duplicates.add(name);
    seen.add(name);
  }
  return new Map(names.map((name, index) => [name, duplicates.has(short[index]) ? name : short[index]]));
}

let focusedQueue = "";

const darkQueueColors = [...darkColors, "#ff8080", "#b8d663", "#9d97f7", "#ffcb62", "#7ee6ed", "#d4a688"];
const lightQueueColors = [...lightColors, "#bd2727", "#657a13", "#4842a2", "#976c00", "#007f93", "#81573b"];

function queueColor(name) {
  const palette = document.documentElement.dataset.theme === "dark" ? darkQueueColors : lightQueueColors;
  const index = selectedNames().indexOf(name) % linesPerPage;
  return palette[index];
}

// Keep paired bars wide enough to compare. Weight partial intervals by actual measurements.
function barSeries(series, step) {
  const points = series.flatMap(item => item.points);
  if (!points.length) return { series, step };
  const first = Math.min(...points.map(point => point.at));
  const last = Math.max(...points.map(point => point.at));
  const queues = focusedQueue ? 1 : series.length;
  const limit = Math.max(3, Math.floor(Math.min(36, dialog.clientWidth / 20) / queues));
  const width = step * Math.ceil(((last - first) / step + 1) / limit);
  if (width === step) return { series, step };
  const grouped = series.map(({ name, points }) => {
    const buckets = new Map();
    for (const point of points) {
      const at = first + Math.floor((point.at - first) / width) * width;
      const bucket = buckets.get(at) ?? { at, jobs: 0, used_slots: 0, samples: 0, peak_jobs: 0 };
      bucket.samples += point.samples;
      bucket.jobs += point.jobs * point.samples;
      bucket.used_slots += point.used_slots * point.samples;
      bucket.peak_jobs = Math.max(bucket.peak_jobs, point.peak_jobs);
      buckets.set(at, bucket);
    }
    return { name, points: Array.from(buckets.values(), bucket => ({
      ...bucket, jobs: bucket.jobs / bucket.samples, used_slots: bucket.used_slots / bucket.samples,
    })) };
  });
  return { series: grouped, step: width };
}

function jobLines(series, step, separate, number) {
  const lines = [];
  if (separate && series.length && jobsMetric.value === "combined") {
    const key = document.createElement("p");
    key.className = "queue-bars-key";
    for (const label of ["queueJobCount", "queueDetailsUsedSlots"]) {
      const item = document.createElement("span");
      item.textContent = t(label);
      key.append(item);
    }
    jobsStats.append(key);
  }
  const fields = jobsMetric.value === "combined" ? ["jobs", "used_slots"] : [jobsMetric.value];
  const titles = { jobs: "queueJobCount", used_slots: "queueDetailsUsedSlots", average_slots: "queueAverageSlots" };
  for (const { name, points } of series) {
    if (!points.length) continue;
    let peak = 0, sum = 0, samples = 0;
    for (const point of points) {
      peak = Math.max(peak, point.peak_jobs);
      sum += point.jobs * point.samples;
      samples += point.samples;
    }
    const row = document.createElement(separate ? "button" : "p");
    if (separate) {
      row.type = "button";
      row.dataset.queue = name;
      row.setAttribute("aria-pressed", String(focusedQueue === name));
      row.style.setProperty("--queue-color", queueColor(name));
      row.addEventListener("click", () => {
        focusedQueue = focusedQueue === name ? "" : name;
        renderChart();
        Array.from(jobsStats.children).find(button => button.dataset.queue === name)?.focus({ preventScroll: true });
      });
    }
    const stats = t("queueJobsStats", { average: number.format(sum / samples), peak: number.format(peak) });
    row.textContent = separate ? name + " · " + stats : stats;
    jobsStats.append(row);
    if (focusedQueue && name !== focusedQueue) continue;
    for (const field of fields) {
      const data = [];
      for (const point of points) {
        const previous = data.at(-1);
        if (previous && point.at - previous.x > step) data.push({ x: previous.x + step, y: null });
        data.push({ x: point.at, y: point[field] ?? null, peak: field === "jobs" ? point.peak_jobs : null });
      }
      const label = t(titles[field]);
      lines.push({ name, data, field, title: separate ? (fields.length > 1 ? name + " · " + label : name) : label });
    }
  }
  jobsStats.hidden = !jobsStats.childElementCount;
  return lines.filter(line => line.data.some(point => point.y != null));
}

function pageNames() {
  const selected = selectedNames();
  const start = Number(linePage.value) * linesPerPage;
  return mode.value === "separate" ? selected.slice(start, start + linesPerPage) : selected;
}

function updateComparison(currentChart) {
  if (!history || metric.kind !== "node" || mode.value !== "separate") return;
  renderComparison(comparison, {
    names: pageNames(), labels: seriesLabels(), snapshot: clusterItems?.snapshot ?? nodeSnapshot,
    series: history.series ?? [], metric: view === "node_cpu" ? "CPU" : "RAM", chart: currentChart,
  });
}

function renderChart() {
  clearChart();
  let step = history.step_seconds;
  const jobs = view === "queue_jobs";
  const separate = mode.value === "separate";
  let series = history.series ?? [{ points: history.points }];
  const bars = jobs && jobsMetric.value === "combined";
  if (bars) ({ series, step } = barSeries(series, step));
  const language = document.documentElement.lang;
  const counts = new Intl.NumberFormat(language, { maximumFractionDigits: 2 });
  const lines = jobs ? jobLines(series, step, separate, counts)
    : series.map(({ name, points }) => ({ name, data: chartPoints(points, step, separate) }))
      .filter(({ data }) => data.some(point => point.y !== null));
  if (!lines.length) {
    updateComparison();
    setStatus(!jobs && series.some(({ points }) => points.length) ? "queueHistoryZeroCapacity" : "utilizationHistoryEmpty");
    return;
  }
  setStatus(history.compacted ? "queueJobsCompacted" : step > minute ? "utilizationHistoryAverage" : undefined);
  const styles = getComputedStyle(canvas);
  const color = name => styles.getPropertyValue(name).trim();
  const formatCount = view === "node_ram" ? value => formatMemory(value, counts) : value => counts.format(value);
  const percent = new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 });
  const time = dateFormat(language, { dateStyle: "medium", timeStyle: "short" });
  const first = Math.min(...lines.map(({ data }) => data[0].x));
  const last = Math.max(...lines.map(({ data }) => data.at(-1).x));
  const axisDates = dateFormat(language, last - first > day
    ? { month: "short", day: "numeric" }
    : { hour: "numeric", minute: "2-digit" });
  const padding = bars || first === last ? step / 2 : Math.min(step / 2, (last - first) * .03);
  const tickColor = color("--muted");
  const gridColor = color("--divider");
  const labels = seriesLabels();
  const colors = document.documentElement.dataset.theme === "dark" ? darkColors : lightColors;
  const names = selectedNames();
  const datasets = lines.map(({ name, data, title, field }) => {
    const position = separate ? names.indexOf(name) % linesPerPage : 0;
    const lineColor = separate ? (jobs ? queueColor(name) : colors[position % colors.length])
      : field === "used_slots" ? colors[1] : color("--utilization-history-line");
    const visiblePoints = data.filter(point => point.y !== null).length;
    return {
      nodeName: name,
      label: title ?? (separate ? labels.get(name) ?? name : t("utilizationHistorySum")),
      data,
      borderColor: lineColor,
      backgroundColor: bars && separate && field === "used_slots" ? lineColor + "80" : lineColor,
      maxBarThickness: 36,
      borderDash: separate && position >= colors.length ? [5, 3] : [],
      borderWidth: bars ? 0 : 2,
      pointRadius: data.length < 60 || visiblePoints === 1 ? 2 : 0,
      pointHoverRadius: 4,
      spanGaps: false,
    };
  });
  const plugins = jobs ? [timeZoom()] : [usageBands, timeZoom()];
  if (metric.kind === "node" && separate) {
    plugins.push({ id: "nodeComparison", afterUpdate: updateComparison });
  }
  plugins.push(chartEvents(metric.kind, separate ? null : new Set(pageNames()), selectedNames(), () => eventData));
  plot.hidden = false;
  chart = new globalThis.Chart(canvas, {
    type: bars ? "bar" : "line",
    plugins,
    data: { datasets },
    options: {
      animation: false,
      layout: { padding: { top: 26 } },
      parsing: false,
      normalized: !separate,
      maintainAspectRatio: false,
      interaction: { mode: "nearest", axis: separate ? "xy" : "x", intersect: false },
      scales: {
        x: {
          type: "linear", offset: false, min: first - padding, max: last + padding,
          grid: { display: false },
          ticks: {
            color: tickColor, maxTicksLimit: 6, maxRotation: 0,
            callback(value, index, ticks) {
              const label = axisDates.format(value * 1000);
              return index > 0 && axisDates.format(ticks[index - 1].value * 1000) === label ? null : label;
            },
          },
        },
        y: jobs ? {
          min: 0, suggestedMax: 1, grid: { color: gridColor },
          ticks: { color: tickColor, precision: 2, callback: value => counts.format(value) },
        } : usageAxis(tickColor, gridColor, value => percent.format(value / 100)),
      },
      plugins: {
        legend: {
          display: jobs ? !separate : separate,
          position: "bottom",
          labels: {
            color: tickColor,
            usePointStyle: true,
            pointStyle: bars ? "rect" : "line",
            pointStyleWidth: 24,
            generateLabels(chart) {
              return globalThis.Chart.defaults.plugins.legend.labels.generateLabels(chart).map(item => {
                const line = chart.data.datasets[item.datasetIndex];
                // With point-style samples, Chart.js reads the marker style instead of the line style.
                return { ...item, strokeStyle: line.borderColor, lineWidth: line.borderWidth, lineDash: line.borderDash };
              });
            },
          },
        },
        tooltip: {
          displayColors: separate || jobs,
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
            label({ raw, dataset }) {
              if (jobs) {
                const lines = [dataset.label + " · " + formatCount(raw.y)];
                if (raw.peak > raw.y) lines.push(t("utilizationHistoryPeak", { value: formatCount(raw.peak) }));
                return lines;
              }
              const counts = t(metric.counts, { used: formatCount(raw.used), total: formatCount(raw.total) });
              const lines = [
                separate ? `${dataset.label} · ${counts}` : counts,
                percent.format(raw.y / 100),
              ];
              if (raw.peak > raw.y) lines.push(t("utilizationHistoryPeak", { value: percent.format(raw.peak / 100) }));
              return lines;
            },
          },
        },
      },
    },
  });
}

async function loadHistory(from, to) {
  focusedQueue = "";
  request?.abort();
  eventData = undefined;
  request = undefined;
  range = { from, to };
  history = undefined;
  clearChart();
  const separate = mode.value === "separate";
  const names = pageNames();
  if (!names.length) {
    setStatus(metric.kind === "node" ? "nodeHistoryNoNodes" : "queueHistoryNoQueues");
    return;
  }
  const controller = new AbortController();
  request = controller;
  setStatus("historyLoading");
  try {
    const body = new URLSearchParams({ kind: metric.kind, view, from, to });
    if (separate) body.set("mode", "separate");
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
        mode.closest("label").hidden = true;
        jobsMetric.closest("label").hidden = true;
        linePages.hidden = true;
        dates.hidden = true;
        setStatus("utilizationHistoryDisabled");
        return;
      }
      throw new Error("Could not load utilization history");
    }
    history = result;
    renderChart();
    if (chart) void loadChartEvents(range, controller.signal).then(data => {
      if (request !== controller) return;
      eventData = data;
      chart?.update("none");
    });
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
  return wallTime(seconds * 1000).slice(0, 16);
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

jobsMetric.addEventListener("change", () => {
  if (history && view === "queue_jobs") renderChart();
});
mode.addEventListener("change", () => {
  updateLinePages();
  void loadHistory(range.from, range.to);
});
linePage.addEventListener("change", () => {
  void loadHistory(range.from, range.to);
});

dates.addEventListener("submit", event => {
  event.preventDefault();
  const from = wallSeconds(dates.elements.from.value);
  const to = wallSeconds(dates.elements.to.value);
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

export function updateUtilizationSelection(kind, names, snapshot) {
  if (kind === "node") nodeSnapshot = snapshot;
  const next = [...names].sort();
  const previous = selections[kind];
  if (next.length === previous.length && next.every((name, index) => name === previous[index])) {
    if (kind === "node" && dialog.open) updateComparison(chart);
    return;
  }
  selections[kind] = next;
  if (dialog.open && !clusterItems && metric.kind === kind) {
    renderSelection();
    updateLinePages();
    loadSelectedRange();
  }
}

export function openClusterHistory(trigger, type, items, snapshot) {
  if (dialog.open) return;
  clusterItems = { names: items.map(item => item.name).sort(), snapshot };
  openHistory(trigger, type);
}

function openHistory(trigger, type) {
  if (dialog.open) return;
  opener = trigger;
  view = type ?? opener.dataset.compare ?? opener.dataset.utilizationHistory;
  metric = metrics[view];
  jobsMetric.closest("label").hidden = view !== "queue_jobs";
  const saved = periods.get(view);
  period.value = saved?.value ?? day;
  mode.value = opener.dataset.compare ? "separate" : saved?.mode ?? "sum";
  linePage.replaceChildren();
  range = saved?.range;
  period.closest("label").hidden = false;
  mode.closest("label").hidden = false;
  updateLinePages();
  updateDates();
  renderSelection();
  dialog.showModal();
  loadSelectedRange();
}

for (const trigger of document.querySelectorAll("[data-utilization-history], [data-compare]")) {
  trigger.addEventListener("click", () => openHistory(trigger));
}

function closeHistory(event) {
  event.preventDefault();
  periods.set(view, { value: period.value, mode: mode.value, range });
  dialog.close();
  clusterItems = undefined;
  request?.abort();
  eventData = undefined;
  request = undefined;
  history = undefined;
  clearChart();
  opener.focus();
}

dialog.querySelector("form[method='dialog']").addEventListener("submit", closeHistory);
dismissOnBackdrop(dialog, closeHistory);
dialog.addEventListener("cancel", closeHistory);

translatePresets();
document.addEventListener("languagechange", () => {
  translatePresets();
  if (!dialog.open) return;
  renderSelection();
  if (!mode.closest("label").hidden) updateLinePages();
  if (history) renderChart();
  else setStatus(statusKey);
});
document.addEventListener("themechange", () => {
  if (history) renderChart();
});
