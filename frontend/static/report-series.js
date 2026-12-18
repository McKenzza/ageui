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
    const peak = "↑ " + number.format(max / (field === "jobs" ? 1 : 3600));
    charts.push({ label: t(label), color, peak, max, values, dates });
  }
  return charts;
}

export function usageCharts(series) {
  return series.map(({ label, color, peak, max, values, dates }) => {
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
    const step = 332 / dates.length;
    const width = Math.min(42, step * .8);
    values.forEach((v, i) => {
      if (v == null) return;
      const h = max ? v / max * 67 : 0;
      ctx.fillRect(14 + (i + .5) * step - width / 2, 102 - h, width, h);
    });
    ctx.fillStyle = "#8191a8";
    ctx.fillRect(14, 102, 332, 1);
    ctx.font = "12px sans-serif";
    if (dates.length > 1) ctx.fillText(dates.at(-1), 346, 122);
    ctx.textAlign = "left";
    ctx.fillText(dates[0], 14, 122);
    return canvas;
  });
}
