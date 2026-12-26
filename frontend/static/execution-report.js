import { allowed } from "./permissions.js";
import { attachTooltip } from "./tooltip.js";
import { wallTime, timeZone } from "./time-zone.js";
import { eventTypes } from "./event-types.js";
import { completionText } from "./history-codes.js";
import { t } from "./i18n.js";
import { shortNode } from "./host-name.js";
import { cards, saveFile } from "./report-pdf.js";
import { pdfPage } from "./pdf-page.js";
import { choosePDF, pdfDefaults } from "./pdf-options.js";

const margin = 300;
const maxRange = 31 * 86400;

function timeWindow(record) {
  const { start_time: start, end_time: end } = record;
  if (!Number.isSafeInteger(start) || !Number.isSafeInteger(end) || start <= 0 || end < start || end > 253402300799) return null;
  return { from: Math.max(0, start - margin), to: end + margin, start, end };
}

// Request measurements only on export. Retain the plotted fields rather than
// the full list of queues for every sample of a long execution.
async function measurements(record, range, signal) {
  if (!allowed("metrics.read") || !range || !record.node) return { error: "utilizationHistoryEmpty" };
  const points = [];
  for (let from = Math.floor(range.from / 300) * 300; from <= range.to; from += maxRange) {
    const params = new URLSearchParams({
      kind: "node", name: record.node, from, to: Math.min(range.to + 1, from + maxRange),
    });
    const response = await fetch(`/api/metrics/history?${params}`, { signal });
    if (response.status === 401) {
      location.replace("/login");
      return null;
    }
    if (!response.ok) {
      const body = await response.json().catch(() => ({}));
      return { error: body.code === "metrics_disabled" ? "utilizationHistoryDisabled"
        : response.status === 429 ? "historyRateLimited" : "utilizationHistoryError" };
    }
    const { samples } = await response.json();
    for (const { sampled_at: at, data, resolution_seconds: step, peak_percent: peaks } of samples) {
      if (at < range.from && (!step || at + step <= range.from)) continue;
      const queue = data.queues?.find(item => item.name === record.queue);
      points.push({
        at, step: step || 60, end: step ? at + step - 1 : at,
        cpu: data.cpu_percent, cpuPeak: peaks?.node_cpu,
        ram: Number.isFinite(data.memory_used_bytes) && data.memory_total_bytes > 0
          ? 100 * data.memory_used_bytes / data.memory_total_bytes : null,
        ramPeak: peaks?.node_ram, load: data.load, slots: queue?.used_slots,
        normalized: Number.isFinite(data.load) && data.processors > 0 ? data.load / data.processors : null,
        swap: Number.isFinite(data.swap_used_bytes) && data.swap_total_bytes > 0
          ? 100 * data.swap_used_bytes / data.swap_total_bytes : null,
        occupancy: Number.isFinite(queue?.used_slots) && queue.total_slots > 0
          ? 100 * queue.used_slots / queue.total_slots : null,
      });
    }
  }
  return points.length ? { points } : { error: "utilizationHistoryEmpty" };
}

const stamp = seconds => Number.isSafeInteger(seconds) && seconds > 0 && seconds <= 253402300799
  ? wallTime(seconds * 1000).replace("T", " ") : "—";

function chart(page, top, range, points, field, title, color, number) {
  const { doc, text, rect } = page;
  const percent = ["cpu", "ram", "swap", "occupancy"].includes(field);
  const values = points.filter(p => Number.isFinite(p[field]));
  text(title, 30, top, 350, 11, "#14233d", true);
  if (!values.length) {
    text(t("utilizationHistoryEmpty"), 30, top + 44, 535, 10, "#64748b");
    return;
  }
  let max = 0;
  for (const p of values) max = Math.max(max, p[field], p[field + "Peak"] ?? 0);
  const ceiling = Math.max(percent ? 100 : 1, Math.ceil(max));
  const x = at => 66 + 495 * (at - range.from) / (range.to - range.from);
  const y = value => top + 92 - 76 * value / ceiling;
  const tick = value => number.format(value) + (percent ? "%" : "");
  const peak = t("utilizationHistoryPeak", { value: tick(max) });
  text(peak, 561, top, 175, 9, color, true, "right");
  rect(x(range.start), top + 16, Math.max(1, x(range.end) - x(range.start)), 76, "#eaf1ff");
  for (const value of [0, ceiling / 2, ceiling]) {
    rect(66, y(value), 495, 0.5, "#c8d3e2");
    text(tick(value), 61, y(value) + 3, 32, 8, "#475569", false, "right");
  }
  for (const at of [range.start, range.end]) rect(x(at), top + 16, 0.8, 76, "#718fc6");
  doc.save().rect(66, top + 14, 496, 80).clip().lineWidth(1.15).strokeColor(color);
  const markers = [];
  let previous;
  for (const p of points) {
    if (!Number.isFinite(p[field])) {
      previous = null;
      continue;
    }
    const px = x(p.at);
    const py = y(p[field]);
    if (previous && p.at - previous.at <= previous.step * 1.5) {
      doc.moveTo(x(previous.at), y(previous[field]));
      doc.lineTo(px, py);
    }
    if (Number.isFinite(p[field + "Peak"])) {
      doc.moveTo(px, py);
      doc.lineTo(px, y(p[field + "Peak"]));
    }
    if (points.length < 200 || !previous || p.at - previous.at > previous.step * 1.5) markers.push([px, py]);
    previous = p;
  }
  doc.stroke();
  for (const [px, py] of markers) rect(px - 1, py - 1, 2, 2, color);
  doc.restore();
  for (let i = 0; i <= 4; i++) {
    const at = Math.round(range.from + i * (range.to - range.from) / 4);
    const label = stamp(at).slice(range.to - range.from >= 86400 ? 5 : 11);
    text(label, x(at), top + 106, 92, 8, "#475569", false, i === 0 ? "left" : i === 4 ? "right" : "center");
  }
}

function details(page, title, rows) {
  const available = rows.filter(([, value]) => value != null && value !== "");
  page.heading(title, 28);
  if (!available.length) page.text("—", 30, page.reserve(23), 535);
  for (const [label, value, color = "#2154c5"] of available) {
    const width = label ? 365 : 535;
    const lines = page.lines(value, width);
    for (const [i, line] of lines.entries()) {
      const y = page.reserve(15);
      if (!i || y === page.contentTop) page.text(label, 30, y, 150, 10, color, true);
      page.text(line, label ? 190 : 30, y, width, 10);
    }
    page.rect(30, page.y - 6, 535, .5, "#dce4ef");
    page.reserve(10);
  }
}

function diagnostics(page, record, points, events) {
  const { findings, measured } = diagnose(record, points, events);
  const rows = findings.map(item => {
    const unit = item.field === "normalized" ? "" : "%";
    const interval = item.end > item.at ? " — " + stamp(item.end) : "";
    const detail = item.field
      ? `${format(item.value)}${unit} ≥ ${item.threshold}${unit}   ·   ${stamp(item.at)}${interval}`
      : (item.value == null ? "" : format(item.value) + "% · ") + item.detail;
    return [item.label, detail, item.field || item.value != null ? "#ad560c" : "#b42333"];
  });
  rows.push(["", t("diagScope")]);
  if (!measured || !findings.length) rows.push(["", t(measured ? "diagClear" : "diagMissing")]);
  details(page, t("diagTitle"), rows);
}

function timeline(page, events, record) {
  page.heading(t("eventsTab") + "   /   " + timeZone + " ±5 min");
  if (!events?.length) page.text(t(events ? "eventsEmpty" : "eventsLoadFailed"), 30, page.reserve(20), 535);
  if (events?.length === 500) page.text(t("diagLimit"), 30, page.reserve(20), 535, 10, "#ad560c");
  for (const event of events ?? []) {
    const y = page.reserve(18);
    const at = Math.floor(Date.parse(event.at) / 1000);
    if (at >= record.start_time && at <= record.end_time) page.rect(30, y - 11, 535, 16, "#eaf1ff");
    const change = (event.kind === "queue_changed" || event.kind.endsWith("slots_changed")) ? `   ${event.before || "—"} → ${event.after || "—"}` : "";
    page.text(stamp(at), 34, y, 108, 9);
    page.text(event.object, 150, y, 136, 9);
    page.text(t(eventTypes[event.kind]?.[1] ?? "eventsTab") + change, 294, y, 267, 9);
  }
}

function format(n) {
  return n.toLocaleString(document.documentElement.lang, { maximumFractionDigits: 3 });
}

function durationCard(key, value) {
  const label = t(key);
  if (!Number.isFinite(value) || value < 0) return [label, "—"];
  const unit = (n, unit) => n.toLocaleString(document.documentElement.lang, { style: "unit", unit });
  const seconds = +value.toFixed(3);
  if (seconds < 60) return [label, unit(seconds, "second")];
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor(seconds / 60) % 60;
  const primary = [hours && unit(hours, "hour"), unit(minutes, "minute")].filter(Boolean).join(" ");
  return [label, primary, undefined, unit(seconds % 60, "second")];
}

export async function executionPDF(job, record, signal, options = pdfDefaults("execution")) {
  const { sections, privateMode } = options;
  const has = key => sections.includes(key);
  const range = timeWindow(record);
  const timeout = AbortSignal.any([signal, AbortSignal.timeout(20000)]);
  const series = [
    ["cpu", "cpu", "nodeCPUUtilization", "#2154c5"],
    ["cpu", "ram", "nodeRAMUtilization", "#008578"],
    ["load", "swap", "nodeSwapUtilization", "#586982"],
    ["load", "load", "nodeLoad", "#ad560c"],
    ["load", "normalized", "diagLoad", "#ad560c"],
    ["slots", "slots", "queueDetailsUsedSlots", "#7045b8"],
    ["slots", "occupancy", "queueOverviewSlots", "#7045b8"],
  ].filter(([section]) => has(section));
  const [metrics, events] = await Promise.all([
    series.length || has("diagnosis")
      ? measurements(record, range, timeout).catch(() => ({ error: "utilizationHistoryError" })) : {},
    has("diagnosis") || (has("events") && !privateMode)
      ? executionEvents(record, range, timeout).catch(() => null) : [],
  ]);
  if (!metrics || signal.aborted) return;
  const task = record.task_number > 0 ? t("historyArrayTask", { number: record.task_number }) : t("historyRunRecord");
  const label = record.record_number ? t("historyNumberedRecord", { task, number: record.record_number }) : task;
  const title = privateMode ? t("historyRunRecord") : `#${job.id}`;
  const period = `${stamp(record.start_time)} — ${stamp(record.end_time)} ${timeZone}`;
  const page = await pdfPage(title, privateMode ? period : [label, shortNode(record.node), record.queue, period].join("   ·   "), privateMode, job.name);
  const fields = Object.fromEntries((record.accounting ?? []).map(f => [f.name, f.value]));
  const capacity = Number(fields.slots) * record.runtime_seconds;
  const [exit, failed] = completionText(record.exit_status, record.failed);
  if (has("overview")) {
    cards(page, [
      durationCard("historyRuntime", record.runtime_seconds),
      durationCard("jobFieldCPUTime", record.cpu_seconds),
      [t("historyExit"), record.exit_status ?? "—", record.exit_status ? "#b42333" : "#008578"],
      [t("historyFailedCode"), record.failed ?? "—", record.failed ? "#b42333" : "#008578"],
    ]);
  }
  if (has("resources")) {
    cards(page, [
      durationCard("reportWait", job.submission_time > 0 && record.start_time <= record.end_time ? record.start_time - job.submission_time : null),
      [t("slots"), fields.slots ?? "—"],
      [t("reportSlotHours"), fields.slots > 0 && record.runtime_seconds != null ? format(capacity / 3600) : "—"],
      [t("reportEfficiency"), capacity > 0 && record.cpu_seconds != null ? format(100 * record.cpu_seconds / capacity) : "—"],
    ]);
  }
  const points = metrics.points ?? [];
  if (has("diagnosis")) diagnostics(page, record, points, events);
  if (series.length) {
    page.heading(t("executionNodeScope"), metrics.error ? 25 : 186);
    if (metrics.error) page.text(t(metrics.error), 30, page.reserve(25), 535);
    else {
      for (const key of ["executionWindow", "executionSampling"]) page.text(t(key, { zone: timeZone }), 30, page.reserve(16), 535, 9);
      if (!points.some(p => p.end >= range.start && p.at <= range.end)) {
        page.text(t("executionNoOverlap"), 30, page.reserve(20), 535, 9, "#ad560c", true);
      }
      const number = new Intl.NumberFormat(document.documentElement.lang, { maximumFractionDigits: 2 });
      for (const [, field, key, color] of series) {
        chart(page, page.reserve(134) + 6, range, points, field, t(key), color, number);
      }
    }
  }
  if (!privateMode) {
    if (has("events")) timeline(page, events, record);
    if (has("accounting")) details(page, "Accounting", [
      [t("historyExit"), record.exit_status == null ? "—" : record.exit_status + " · " + exit],
      [t("historyFailedCode"), record.failed == null ? "—" : record.failed + " · " + failed],
      ["granted_pe", fields.granted_pe],
      ...["ram", "h_vmem"].map(key => [t("reportRequested") + " · " + key, fields["requested_" + key]]),
      ...["maxvmem", "ru_maxrss", "io", "iow", "ru_inblock", "ru_oublock"].map(key => [key, fields[key]]),
    ]);
    if (has("binding") && (fields.binding || fields.requested_binding || sections.length === 1)) {
      details(page, t("jobFieldBinding"), [[t("reportRequested"), fields.requested_binding], [t("jobFieldBinding"), fields.binding]]);
    }
    if (has("command")) details(page, t("pdfCommand"), [
      [t("jobFieldDirectory"), fields.cwd], [t("jobFieldSubmitCommand"), fields.submit_cmd],
    ]);
  }
  return { blob: await page.finish(), error: metrics.error };
}
export function executionDownload(job, record, signal) {
  if (!allowed("reports.read.own")) return document.createDocumentFragment();
  const box = document.createElement("div");
  box.className = "execution-download";
  const button = document.createElement("button");
  button.type = "button";
  if (record.record_number == null) {
    const icon = document.createElement("span");
    icon.className = "semantic-icon icon-report";
    icon.setAttribute("aria-hidden", "true");
    button.append(icon, " ", t("reportCreate"), " · PDF");
    button.setAttribute("aria-description", t("executionPDF"));
    attachTooltip(button, { label: () => t("executionPDF") });
  } else {
    button.textContent = t("executionPDF");
  }
  const status = document.createElement("span");
  status.setAttribute("role", "status");
  box.append(button, status);
  button.addEventListener("click", async () => {
    button.disabled = true;
    status.textContent = "";
    try {
      const options = await choosePDF("execution", signal);
      if (!options || signal.aborted) return;
      status.textContent = t("historyLoading");
      const result = await executionPDF(job, record, signal, options);
      if (!result || signal.aborted) return;
      const suffix = [job.id, record.task_number, record.record_number, record.end_time].filter(v => v != null).join("-");
      saveFile(result.blob, options.privateMode ? "AgeUI.pdf" : `AgeUI-job-${suffix}.pdf`);
      status.textContent = result.error ? t(result.error) : "";
    } catch {
      if (!signal.aborted) status.textContent = t("reportPDFError");
    } finally {
      button.disabled = false;
    }
  });
  return box;
}

async function executionEvents(record, range, signal) {
  if (!allowed("events.read") || !range || !record.node) return null;
  const params = new URLSearchParams({
    node: record.node, queue: record.queue ?? "", from: range.from, to: range.to + 1,
  });
  const response = await fetch(`/api/events?${params}`, {
    signal: AbortSignal.any([signal, AbortSignal.timeout(5500)]),
  });
  if (!response.ok) return null;
  return (await response.json()).reverse();
}

// Only samples fully inside the execution can support a finding. In particular,
// a five-minute peak straddling a boundary may belong to a different job.
export function diagnose(record, points, events) {
  const findings = [];
  const [exit, failed] = completionText(record.exit_status, record.failed);
  if (record.failed) findings.push({ label: t("historyFailedCode") + " " + record.failed, detail: failed });
  if (record.exit_status) findings.push({ label: t("historyExit") + " " + record.exit_status, detail: exit });
  const slots = Number(record.accounting?.find(f => f.name === "slots")?.value);
  const capacity = slots * record.runtime_seconds;
  if (slots > 0 && record.runtime_seconds >= 60 && Number.isFinite(record.cpu_seconds) &&
      record.cpu_seconds >= 0 && record.cpu_seconds < capacity * .25) {
    findings.push({ label: t("reportEfficiency"), detail: t("diagLowCPU"), value: 100 * record.cpu_seconds / capacity });
  }
  const inside = points.filter(p => p.at >= record.start_time && p.end <= record.end_time);
  for (const [field, threshold, key] of [
    ["cpu", 95, "nodeCPUUtilization"], ["ram", 95, "nodeRAMUtilization"],
    ["swap", 80, "nodeSwapUtilization"], ["normalized", 1, "diagLoad"],
    ["occupancy", 100, "queueOverviewSlots"],
  ]) {
    let peak;
    for (const p of inside) {
      const value = Math.max(p[field] ?? -1, p[field + "Peak"] ?? -1);
      if (value >= threshold && (!peak || value > peak.value)) peak = { value, at: p.at, end: p.end };
    }
    if (peak) findings.push({ field, label: t(key), threshold, ...peak });
  }
  const incident = events?.find(e => ["node_unreachable", "node_missing", "queue_removed"].includes(e.kind)
    && Date.parse(e.at) >= record.start_time * 1000 && Date.parse(e.at) < (record.end_time + 1) * 1000);
  if (incident) findings.push({ label: t("eventsTab"), detail: t(eventTypes[incident.kind][1]) + " · " + stamp(Math.floor(Date.parse(incident.at) / 1000)) });
  return { findings, measured: inside.some(p => [p.cpu, p.ram, p.load, p.slots, p.swap].some(Number.isFinite)) };
}
