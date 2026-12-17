import { completionText } from "./history-codes.js";
import { t } from "./i18n.js";
import { shortNode } from "./host-name.js";
import { pdfPage, saveFile } from "./report-pdf.js";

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
  if (!range || !record.node) return { error: "utilizationHistoryEmpty" };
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
      });
    }
  }
  return points.length ? { points } : { error: "utilizationHistoryEmpty" };
}

const stamp = seconds => Number.isSafeInteger(seconds) && seconds > 0 && seconds <= 253402300799
  ? new Date(seconds * 1000).toISOString().slice(0, 19).replace("T", " ") : "—";

function chart(page, top, range, points, field, title, color, number) {
  const { ctx, text, rect } = page;
  const percent = field === "cpu" || field === "ram";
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
  ctx.save();
  ctx.beginPath();
  ctx.rect(66, top + 14, 496, 80);
  ctx.clip();
  ctx.fillStyle = ctx.strokeStyle = color;
  ctx.lineWidth = 1.15;
  let previous;
  ctx.beginPath();
  for (const p of points) {
    if (!Number.isFinite(p[field])) {
      previous = null;
      continue;
    }
    const px = x(p.at);
    const py = y(p[field]);
    if (previous && p.at - previous.at <= previous.step * 1.5) {
      ctx.moveTo(x(previous.at), y(previous[field]));
      ctx.lineTo(px, py);
    }
    if (Number.isFinite(p[field + "Peak"])) {
      ctx.moveTo(px, py);
      ctx.lineTo(px, y(p[field + "Peak"]));
    }
    if (points.length < 200 || !previous || p.at - previous.at > previous.step * 1.5) rect(px - 1, py - 1, 2, 2, color);
    previous = p;
  }
  ctx.stroke();
  ctx.restore();
  for (let i = 0; i <= 4; i++) {
    const at = Math.round(range.from + i * (range.to - range.from) / 4);
    const label = stamp(at).slice(range.to - range.from >= 86400 ? 5 : 11);
    text(label, x(at), top + 106, 92, 8, "#475569", false, i === 0 ? "left" : i === 4 ? "right" : "center");
  }
}

async function accountingPages(page, job, record, duration, number) {
  const { text, rect } = page;
  const fields = Object.fromEntries((record.accounting ?? []).map(f => [f.name, f.value]));
  const wait = job.submission_time > 0 && record.start_time <= record.end_time
    ? record.start_time - job.submission_time : null;
  const capacity = Number(fields.slots) * record.runtime_seconds;
  const [exit, failed] = completionText(record.exit_status, record.failed);
  const items = [
    [t("historyExit"), record.exit_status == null ? "—" : record.exit_status + " · " + exit],
    [t("historyFailedCode"), record.failed == null ? "—" : record.failed + " · " + failed],
    [t("reportWait"), duration(wait)],
    [t("slots"), fields.slots ?? "—"],
    [t("reportSlotHours"), capacity >= 0 && fields.slots > 0 && record.runtime_seconds != null ? number.format(capacity / 3600) : "—"],
    [t("reportEfficiency"), capacity > 0 && record.cpu_seconds != null ? number.format(100 * record.cpu_seconds / capacity) : "—"],
    ["granted_pe", fields.granted_pe],
    ...["ram", "h_vmem", "binding"].map(key => [t("reportRequested") + " · " + key, fields["requested_" + key]]),
    [t("jobFieldBinding"), fields.binding],
    ...["maxvmem", "ru_maxrss", "io", "iow", "ru_inblock", "ru_oublock"].map(key => [key, fields[key]]),
    [t("jobFieldDirectory"), fields.cwd],
    [t("jobFieldSubmitCommand"), fields.submit_cmd],
  ];
  let y;
  function header() {
    rect(0, 0, 595, 842, "#fff");
    rect(0, 0, 595, 6, "#2154c5");
    text("AgeUI", 30, 39, 78, 19, "#2154c5", true);
    text(`#${job.id}   ${job.name}   /   accounting`, 108, 39, 455, 15, "#14233d", true);
    text([shortNode(record.node), record.queue, stamp(record.end_time) + " UTC"].join("   ·   "), 30, 61, 535, 10);
    y = 90;
  }
  header();
  for (const [label, value] of items) {
    if (!value) continue;
    const lines = String(value).match(/.{1,60}/gu) ?? [];
    for (const [i, line] of lines.entries()) {
      if (y > 800) {
        await page.savePage();
        header();
      }
      if (!i || y === 90) text(label, 30, y, 156, 10, "#2154c5", true);
      text(line, 196, y, 369, 10);
      y += 15;
    }
    rect(30, y - 5, 535, .5, "#dce4ef");
    y += 12;
  }
  await page.savePage();
}

export async function executionPDF(job, record, signal) {
  const range = timeWindow(record);
  const metrics = await measurements(record, range, AbortSignal.any([signal, AbortSignal.timeout(20000)]))
    .catch(() => ({ error: "utilizationHistoryError" }));
  if (!metrics || signal.aborted) return;
  const page = pdfPage();
  const { text, rect } = page;
  const number = new Intl.NumberFormat(document.documentElement.lang, { maximumFractionDigits: 2 });
  const seconds = new Intl.NumberFormat(document.documentElement.lang, { style: "unit", unit: "second", maximumFractionDigits: 3 });
  const duration = value => Number.isFinite(value) && value >= 0 ? seconds.format(value) : "—";
  const task = record.task_number > 0 ? t("historyArrayTask", { number: record.task_number }) : t("historyRunRecord");
  const label = record.record_number ? t("historyNumberedRecord", { task, number: record.record_number }) : task;
  rect(0, 0, 595, 842, "#fff");
  rect(0, 0, 595, 6, "#2154c5");
  text("AgeUI", 30, 39, 78, 19, "#2154c5", true);
  text(`#${job.id}   ${job.name}`, 108, 39, 455, 16, "#14233d", true);
  text([label, shortNode(record.node) || "—", record.queue || "—"].join("   ·   "), 30, 60, 535, 11);
  text(`${stamp(record.start_time)}  —  ${stamp(record.end_time)} UTC`, 30, 81, 535, 11);
  const summary = [
    ["historyRuntime", duration(record.runtime_seconds)],
    ["jobFieldCPUTime", duration(record.cpu_seconds)],
    ["historyExit", record.exit_status ?? "—"],
    ["historyFailedCode", record.failed ?? "—"],
  ];
  summary.forEach(([key, value], i) => {
    const x = 30 + 135 * i;
    rect(x, 96, 130, 48, "#eef3ff");
    text(t(key), x + 7, 111, 116, 9);
    text(String(value), x + 7, 132, 116, 13, "#2154c5", true);
  });
  text(t("executionNodeScope"), 30, 170, 535, 11, "#14233d", true);
  if (metrics.error) {
    text(t(metrics.error), 30, 200, 535, 11, "#475569");
  } else {
    text(t("executionWindow"), 30, 187, 535, 9);
    const series = [
      ["cpu", t("nodeCPUUtilization"), "#2154c5"],
      ["ram", t("nodeRAMUtilization"), "#008578"],
      ["load", t("nodeLoad"), "#ad560c"],
      ["slots", t("queueDetailsUsedSlots") + " · " + record.queue, "#7045b8"],
    ];
    series.forEach(([field, title, color], i) =>
      chart(page, 216 + i * 139, range, metrics.points, field, title, color, number));
    if (!metrics.points.some(p => p.end >= range.start && p.at <= range.end)) {
      text(t("executionNoOverlap"), 30, 773, 535, 9, "#ad560c", true);
    }
    text(t("executionSampling"), 30, 790, 535, 9);
  }
  rect(30, 803, 535, 0.6, "#c8d3e2");
  text("AgeUI   /   " + t("reportsTab") + "   /   UTC", 30, 821, 535, 9, "#475569");
  await page.savePage();
  await accountingPages(page, job, record, duration, number);
  return { blob: page.finish(), error: metrics.error };
}

export function executionDownload(job, record, signal) {
  const box = document.createElement("div");
  box.className = "execution-download";
  const button = document.createElement("button");
  button.type = "button";
  if (record.record_number == null) {
    const icon = document.createElement("span");
    icon.className = "semantic-icon icon-report";
    icon.setAttribute("aria-hidden", "true");
    button.append(icon, " ", t("reportCreate"), " · PDF");
    button.title = t("executionPDF");
  } else {
    button.textContent = t("executionPDF");
  }
  const status = document.createElement("span");
  status.setAttribute("role", "status");
  box.append(button, status);
  button.addEventListener("click", async () => {
    button.disabled = true;
    status.textContent = t("historyLoading");
    try {
      const result = await executionPDF(job, record, signal);
      if (!result || signal.aborted) return;
      const suffix = [job.id, record.task_number, record.record_number, record.end_time].filter(v => v != null).join("-");
      saveFile(result.blob, `AgeUI-job-${suffix}.pdf`);
      status.textContent = result.error ? t(result.error) : "";
    } catch {
      if (!signal.aborted) status.textContent = t("reportPDFError");
    } finally {
      button.disabled = false;
    }
  });
  return box;
}
