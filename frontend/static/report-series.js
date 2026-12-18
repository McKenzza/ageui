import { t } from "./i18n.js";

export const statistics = {
  slot_hours: "reportSlotHours", cpu_efficiency_pct: "reportEfficiency",
  success: "reportSuccess", errors: "reportErrors", repeats: "reportRepeats",
  wait_avg_seconds: "reportWaitAvg", wait_median_seconds: "reportWaitMedian",
  wait_p95_seconds: "reportWaitP95", wait_max_seconds: "reportWaitMax",
};

export function reportCSV(rows) {
  const keys = ["period", "queue", "jobs", "executions", "runtime_seconds", "cpu_seconds"];
  if (rows.some(row => row.stats)) keys.push(...Object.keys(statistics));
  const lines = [keys.join(",")];
  for (const row of rows) {
    lines.push(keys.map(key => {
      const value = row[key] ?? row.stats?.[key] ?? "";
      if (typeof value !== "string") return value;
      const prefix = /^\s*[=+@-]|^[\t\r\n]/.test(value) ? "'" : "";
      return '"' + prefix + value.replaceAll('"', '""') + '"';
    }).join(","));
  }
  return "\ufeff" + lines.join("\r\n") + "\r\n";
}

// Use the same scale in the browser and the PDF. Counts must use integer ticks.
function usageAxis(max, jobs, number) {
  const scale = jobs ? 1 : 3600;
  const target = Math.max(max / scale / 4, jobs ? 1 : 0);
  const magnitude = 10 ** Math.floor(Math.log10(target || 1));
  const step = [1, 2, 5, 10].find(n => n * magnitude >= target) * magnitude;
  const count = Math.max(1, Math.ceil(max / (step * scale)));
  const formatter = step < .001
    ? new Intl.NumberFormat(number.resolvedOptions().locale, { maximumSignificantDigits: 3 }) : number;
  const labels = Array.from({ length: count + 1 }, (_, i) => formatter.format(i * step));
  return { ceiling: count * step * scale, labels, format: value => formatter.format(value / scale) };
}

export function usageSeries(rows, number) {
  const periods = new Map();
  for (const row of rows) {
    const key = row.period ?? row.month;
    const point = periods.get(key) ?? {};
    for (const field of ["jobs", "runtime_seconds", "cpu_seconds"]) {
      if (row[field] != null) point[field] = (point[field] ?? 0) + row[field];
    }
    periods.set(key, point);
  }
  const dates = [...periods.keys()].sort();
  const charts = [];
  for (const [field, label, color] of [
    ["jobs", "jobsTab", "#477ddd"], ["runtime_seconds", "reportHours", "#139989"],
    ["cpu_seconds", "historyReportCPU", "#9960d9"],
  ]) {
    const values = dates.map(date => periods.get(date)[field]);
    if (values.every(v => v == null)) continue;
    const max = values.reduce((a, b) => Math.max(a, b ?? 0), 0);
    const axis = usageAxis(max, field === "jobs", number);
    const peak = "↑ " + axis.format(max);
    charts.push({ label: t(label), color, peak, axis, values, dates });
  }
  return charts;
}

export function usageCharts(series) {
  return series.map(({ label, color, peak, axis, values, dates }) => {
    const canvas = document.createElement("canvas");
    canvas.width = 1080;
    canvas.height = 402;
    canvas.setAttribute("role", "img");
    canvas.setAttribute("aria-label", label);
    const ctx = canvas.getContext("2d");
    ctx.scale(3, 3);
    ctx.font = "bold 13px sans-serif";
    ctx.fillStyle = color;
    ctx.fillText(label, 14, 21, 200);
    ctx.textAlign = "right";
    ctx.fillText(peak, 346, 21, 122);
    const left = 57;
    const step = (346 - left) / dates.length;
    ctx.font = "11px sans-serif";
    axis.labels.forEach((value, i) => {
      const top = 102 - 67 * i / (axis.labels.length - 1);
      ctx.fillStyle = "#8191a84d";
      ctx.fillRect(left, top, 346 - left, .75);
      ctx.fillStyle = "#8191a8";
      ctx.fillText(value, left - 6, top + 3, 43);
    });
    ctx.fillStyle = color;
    ctx.textAlign = "center";
    const width = Math.min(42, step * .8);
    values.forEach((v, i) => {
      if (v == null) return;
      const h = v / axis.ceiling * 67;
      const center = left + (i + .5) * step;
      ctx.fillRect(center - width / 2, 102 - h, width, h);
      if (step >= 44) ctx.fillText(axis.format(v), center, 99 - h, step - 4);
    });
    ctx.fillStyle = "#8191a8";
    ctx.fillRect(left, 102, 346 - left, 1);
    ctx.font = "12px sans-serif";
    if (step >= 58) {
      dates.forEach((date, i) => ctx.fillText(date, left + (i + .5) * step, 122, step - 4));
    } else {
      ctx.textAlign = "right";
      ctx.fillText(dates.at(-1), 346, 122);
      ctx.textAlign = "left";
      ctx.fillText(dates[0], left, 122);
    }
    return canvas;
  });
}
