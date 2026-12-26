import { allowed } from "./permissions.js";
import { timeZoom } from "./chart-zoom.js";
import { usageAxis, usageBands } from "./usage-bands.js";
import { dateFormat } from "./time-zone.js";
import "./vendor/chart.js/chart.umd.min.js";
import { eventLevel, eventTypes } from "./event-types.js";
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

async function history(node, from, end, signal) {
  const key = JSON.stringify([node, from, end]);
  const cached = cache.get(key);
  if (cached && Date.now() < cached.expires) return cached;
  const until = Math.floor(end) + 1;
  const maxRange = 31 * 86400;
  let averaged = false;
  const points = [];
  let previous;
  // Include a five-minute rollup that straddles the start of the incident.
  for (let start = Math.floor(from / 300) * 300; start < until; start += maxRange) {
    const params = new URLSearchParams({ kind: "node", name: node, from: start, to: Math.min(start + maxRange, until) });
    const response = await fetch("/api/metrics/history?" + params, { signal: AbortSignal.any([signal, AbortSignal.timeout(10000)]) });
    if (!response.ok) {
      const error = await response.json().catch(() => ({}));
      return { error: error.code === "metrics_disabled" ? "utilizationHistoryDisabled"
        : response.status === 429 ? "historyRateLimited" : "utilizationHistoryError" };
    }
    const { samples } = await response.json();
    for (const { sampled_at: time, resolution_seconds: resolution, data } of samples) {
      if (time + (resolution || 1) <= from || time > end) continue;
      if (resolution) averaged = true;
      if (previous && time - previous.time > previous.step * 1.5) {
        points.push({ x: previous.time + previous.step, cpu: null, ram: null });
      }
      points.push({ x: Math.max(time, from), cpu: data.cpu_percent ?? null,
        ram: Number.isFinite(data.memory_used_bytes) && data.memory_total_bytes > 0
          ? 100 * data.memory_used_bytes / data.memory_total_bytes : null });
      previous = { time, step: resolution || 60 };
    }
  }
  const result = { points, from, end, averaged,
    expires: Date.now() + (end * 1000 < Date.now() - 60000 ? 600000 : 30000) };
  if (points.length > 2000) return result;
  if (cache.size >= 24) cache.delete(cache.keys().next().value);
  cache.set(key, result);
  return result;
}

function plot(canvas, data, markers, clock, format) {
  const dark = document.documentElement.dataset.theme === "dark";
  const color = dark ? "#c4d2ec" : "#43536d";
  const grid = dark ? "#354461" : "#dce4ef";
  const span = data.end - data.from;
  const tickTime = dateFormat(document.documentElement.lang, {
    ...(span >= 86400 ? { month: "short", day: "numeric" } : {}),
    hour: "2-digit", minute: "2-digit", hourCycle: "h23",
    ...(span < 300 ? { second: "2-digit" } : {}),
  });
  const datasets = ["cpu", "ram"].map((key, index) => ({
    label: key.toUpperCase(), borderColor: index ? (dark ? "#5cdec2" : "#008578") : (dark ? "#87acff" : "#2154c5"),
    data: data.points.map(p => ({ x: p.x, y: p[key] })), borderWidth: 2, pointRadius: data.points.length > 200 ? 0 : 2, spanGaps: false,
  }));
  return new globalThis.Chart(canvas, {
    type: "line", data: { datasets },
    options: {
      responsive: true, maintainAspectRatio: false, animation: false, parsing: false,
      interaction: { intersect: false, mode: "index" },
      scales: {
        x: { type: "linear", min: data.from, max: data.end, grid: { color: grid },
          ticks: { color, maxTicksLimit: 7, maxRotation: 0, callback: n => tickTime.format(n * 1000) } },
        y: usageAxis(color, grid, n => n + "%"),
      },
      plugins: {
        legend: { labels: { color, boxWidth: 14, boxHeight: 3 } },
        tooltip: { callbacks: {
          title: items => clock.format(items[0].parsed.x * 1000),
          label: item => item.dataset.label + " " + format.format(item.parsed.y) + "%",
        } },
      },
    },
    plugins: [usageBands, timeZoom(), { id: "eventMarkers", afterDatasetsDraw({ ctx, scales, chartArea }) {
      ctx.save();
      for (const marker of markers) {
        if (marker.at < scales.x.min || marker.at > scales.x.max) continue;
        const x = scales.x.getPixelForValue(marker.at);
        ctx.strokeStyle = ctx.fillStyle = marker.color;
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

export function attachEventLoad(details, event, events, lifetime, chain) {
  if (!allowed("metrics.read")) return;
  const first = chain?.[0] ?? event;
  const info = incident(first) ?? chain?.map(incident).find(Boolean);
  if (!info) return;
  const at = Date.parse(first.at) / 1000;
  const from = chain ? at : Math.max(0, Math.floor(at) - windowSeconds);
  const end = chain ? Date.parse(event.at) / 1000 : Math.floor(at) + windowSeconds;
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
    const clock = dateFormat(lang, {
      ...(end - from >= 86400 ? { month: "short", day: "numeric" } : {}),
      hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23",
    });
    const format = new Intl.NumberFormat(lang, { maximumFractionDigits: 2 });
    snapshot(box, first.context, clock, format);
    const markers = [];
    function mark(time, label, level) {
      const color = { outage: "#e44555", alarm: "#df921b", recovery: "#12834e" }[level];
      markers.push({ at: time, label, level, color });
    }
    if (chain) {
      for (const step of [...chain, event]) {
        const label = step.kind === "queue_changed"
          ? `${step.before || "-"} → ${step.after || "-"}` : t(eventTypes[step.kind][1]);
        const level = step === event ? "recovery" : eventLevel(step) === "warning" && info.queue ? "alarm" : "outage";
        mark(Date.parse(step.at) / 1000, label, level);
      }
    } else {
      mark(at, t(info.label), !info.queue || info.label === "nodeQueueUnreachable" ? "outage" : "alarm");
    }
    for (const nearby of events) {
      const time = Date.parse(nearby.at) / 1000;
      if (nearby.kind !== "node_unreachable" || nearby.object !== info.node || time < from || time > end) continue;
      if (!markers.some(m => m.at === time && m.level === "outage")) mark(time, t("eventNodeUnreachable"), "outage");
    }
    markers.sort((a, b) => a.at - b.at);
    const legend = document.createElement("div");
    legend.className = "event-markers";
    for (const marker of markers) {
      const label = document.createElement("span");
      label.className = marker.level;
      label.textContent = clock.format(marker.at * 1000) + " · " + marker.label;
      legend.append(label);
    }
    const note = document.createElement("p");
    note.textContent = t("historyLoading");
    box.append(legend, note);
    try {
      const data = await history(info.node, from, end, signal);
      if (signal.aborted) return;
      if (data.error) {
        note.textContent = t(data.error);
        return;
      }
      const empty = !data.points.some(p => p.cpu != null || p.ram != null);
      if (empty && !chain) {
        note.textContent = t("utilizationHistoryEmpty");
        return;
      }
      const frame = document.createElement("div");
      frame.className = "event-plot";
      const canvas = document.createElement("canvas");
      canvas.setAttribute("role", "img");
      canvas.setAttribute("aria-label", "CPU / RAM (%) · " + legend.textContent);
      frame.append(canvas);
      note.before(frame);
      note.textContent = empty ? t("utilizationHistoryEmpty") : data.averaged ? t("utilizationHistoryAverage") : "";
      chart = plot(canvas, data, markers, clock, format);
    } catch {
      if (!signal.aborted) note.textContent = t("utilizationHistoryError");
    }
  }
  lifetime.addEventListener("abort", clear, { once: true });
  details.addEventListener("toggle", toggle, { signal: lifetime });
}
