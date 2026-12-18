import { dateFormat } from "./time-zone.js";
import "./vendor/chart.js/chart.umd.min.js";
import { t } from "./i18n.js";

const windowSeconds = 15 * 60;
const cache = new Map();

function incident(event) {
  if (["node_unreachable", "node_missing"].includes(event.kind)) {
    return { node: event.object, label: event.kind === "node_missing" ? "eventNodeMissing" : "eventNodeUnreachable" };
  }
  if (event.kind !== "queue_changed") return;
  const [queue, node] = event.object.split("@");
  if (!node) return;
  for (const [flag, label] of [["a", "nodeQueueAlarm"], ["A", "nodeQueueSuspendAlarm"], ["u", "nodeQueueUnreachable"]]) {
    if (event.after?.includes(flag) && !event.before?.includes(flag)) return { node, queue, label };
  }
}

function snapshot(box, context, clock, format) {
  const data = context ?? {};
  const stats = document.createElement("dl");
  stats.className = "event-stats";
  function item(label, value) {
    const group = document.createElement("div");
    const name = document.createElement("dt");
    name.textContent = label;
    const count = document.createElement("dd");
    count.textContent = value;
    group.append(name, count);
    stats.append(group);
  }
  item(t("queueJobCount"), data.jobs == null ? "—" : format.format(data.jobs));
  if (data.jobs_at) item("qstat", clock.format(data.jobs_at * 1000));
  if (data.used_slots != null || data.total_slots != null) {
    item(t("slots"), `${data.used_slots ?? "—"} / ${data.total_slots ?? "—"}`);
  }
  if (data.load != null) item(t("nodeLoad"), format.format(data.load));
  if (data.processors) item(t("nodeProcessors"), format.format(data.processors));
  for (const [name, value] of [["CPU", data.cpu_percent], ["RAM", data.ram_percent], ["Swap", data.swap_percent]]) {
    if (value != null) item(name, format.format(value) + "%");
  }
  box.append(stats);
}

async function history(node, at, signal) {
  const from = Math.max(0, at - windowSeconds);
  const to = at + windowSeconds + 1;
  const params = new URLSearchParams({ kind: "node", name: node, from: Math.floor(from / 300) * 300, to });
  const key = params.toString();
  const cached = cache.get(key);
  if (cached && Date.now() < cached.expires) return cached;
  const response = await fetch("/api/metrics/history?" + key, { signal: AbortSignal.any([signal, AbortSignal.timeout(10000)]) });
  if (!response.ok) {
    const error = await response.json().catch(() => ({}));
    return { error: error.code === "metrics_disabled" ? "utilizationHistoryDisabled"
      : response.status === 429 ? "historyRateLimited" : "utilizationHistoryError" };
  }
  const { samples } = await response.json();
  const points = [];
  let previous;
  for (const { sampled_at: time, resolution_seconds: resolution, data } of samples) {
    if (time + (resolution || 1) <= from || time >= to) continue;
    if (previous && time - previous.time > previous.step * 1.5) {
      points.push({ x: previous.time + previous.step, cpu: null, ram: null });
    }
    points.push({ x: Math.max(time, from), cpu: data.cpu_percent ?? null,
      ram: Number.isFinite(data.memory_used_bytes) && data.memory_total_bytes > 0
        ? 100 * data.memory_used_bytes / data.memory_total_bytes : null });
    previous = { time, step: resolution || 60 };
  }
  if (!points.some(p => p.cpu != null || p.ram != null)) return { error: "utilizationHistoryEmpty" };
  const result = { points, from, to, averaged: samples.some(s => s.resolution_seconds),
    expires: Date.now() + (to * 1000 < Date.now() - 60000 ? 600000 : 30000) };
  if (cache.size >= 24) cache.delete(cache.keys().next().value);
  cache.set(key, result);
  return result;
}

function plot(canvas, data, markers, clock, format) {
  const dark = document.documentElement.dataset.theme === "dark";
  const color = dark ? "#c4d2ec" : "#43536d";
  const grid = dark ? "#354461" : "#dce4ef";
  const datasets = ["cpu", "ram"].map((key, index) => ({
    label: key.toUpperCase(), borderColor: index ? (dark ? "#5cdec2" : "#008578") : (dark ? "#87acff" : "#2154c5"),
    data: data.points.map(p => ({ x: p.x, y: p[key] })), borderWidth: 2, pointRadius: 2, spanGaps: false,
  }));
  return new globalThis.Chart(canvas, {
    type: "line", data: { datasets },
    options: {
      responsive: true, maintainAspectRatio: false, animation: false, parsing: false,
      interaction: { intersect: false, mode: "index" },
      scales: {
        x: { type: "linear", min: data.from, max: data.to - 1, grid: { color: grid },
          ticks: { color, stepSize: 300, maxRotation: 0, callback: n => clock.format(n * 1000).slice(0, 5) } },
        y: { min: 0, max: 100, grid: { color: grid }, ticks: { color, stepSize: 25, callback: n => n + "%" } },
      },
      plugins: {
        legend: { labels: { color, boxWidth: 14, boxHeight: 3 } },
        tooltip: { callbacks: {
          title: items => clock.format(items[0].parsed.x * 1000),
          label: item => item.dataset.label + " " + format.format(item.parsed.y) + "%",
        } },
      },
    },
    plugins: [{ id: "eventMarkers", afterDatasetsDraw({ ctx, scales, chartArea }) {
      ctx.save();
      for (const marker of markers) {
        const x = scales.x.getPixelForValue(marker.at);
        ctx.strokeStyle = ctx.fillStyle = marker.outage ? "#e44555" : "#df921b";
        ctx.lineWidth = 2;
        ctx.setLineDash([5, 3]);
        ctx.beginPath();
        ctx.moveTo(x, chartArea.top);
        ctx.lineTo(x, chartArea.bottom);
        ctx.stroke();
        ctx.beginPath();
        ctx.arc(x, chartArea.top + 4, 4, 0, 2 * Math.PI);
        ctx.fill();
      }
      ctx.restore();
    } }],
  });
}

export function attachEventLoad(details, event, events, lifetime) {
  const info = incident(event);
  if (!info) return;
  const at = Math.floor(Date.parse(event.at) / 1000);
  const box = document.createElement("div");
  box.className = "event-load";
  details.append(box);
  let request, chart;
  function clear() {
    request?.abort();
    chart?.destroy();
    chart = request = undefined;
    box.replaceChildren();
  }
  async function toggle() {
    if (!details.open) return clear();
    if (request || lifetime.aborted) return;
    request = new AbortController();
    const { signal } = request;
    const lang = document.documentElement.lang;
    const clock = dateFormat(lang, { hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" });
    const format = new Intl.NumberFormat(lang, { maximumFractionDigits: 2 });
    snapshot(box, event.context, clock, format);
    const markers = [{ at, label: info.label, outage: !info.queue || info.label === "nodeQueueUnreachable" }];
    for (const nearby of events) {
      const time = Math.floor(Date.parse(nearby.at) / 1000);
      if (nearby.kind !== "node_unreachable" || nearby.object !== info.node || Math.abs(time - at) > windowSeconds) continue;
      if (!markers.some(m => m.at === time && m.outage)) markers.push({ at: time, label: "eventNodeUnreachable", outage: true });
    }
    const legend = document.createElement("div");
    legend.className = "event-markers";
    for (const marker of markers) {
      const label = document.createElement("span");
      label.className = marker.outage ? "outage" : "alarm";
      label.textContent = clock.format(marker.at * 1000) + " · " + t(marker.label);
      legend.append(label);
    }
    const note = document.createElement("p");
    note.textContent = t("historyLoading");
    box.append(legend, note);
    try {
      const data = await history(info.node, at, signal);
      if (signal.aborted) return;
      if (data.error) {
        note.textContent = t(data.error);
        return;
      }
      const frame = document.createElement("div");
      frame.className = "event-plot";
      const canvas = document.createElement("canvas");
      canvas.setAttribute("role", "img");
      canvas.setAttribute("aria-label", "CPU / RAM (%) · " + legend.textContent);
      frame.append(canvas);
      note.before(frame);
      note.textContent = data.averaged ? t("utilizationHistoryAverage") : "";
      chart = plot(canvas, data, markers, clock, format);
    } catch {
      if (!signal.aborted) note.textContent = t("utilizationHistoryError");
    }
  }
  lifetime.addEventListener("abort", clear, { once: true });
  details.addEventListener("toggle", toggle, { signal: lifetime });
}
