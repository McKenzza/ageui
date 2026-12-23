import { metricValue } from "./metric-value.js";
import { t } from "./i18n.js";
import { dateFormat } from "./time-zone.js";
import { usageLevel } from "./usage-meter.js";

function summarize(points, min, max) {
  let used = 0, capacity = 0, peak = 0, last;
  for (const point of points) {
    if (point.at < min || point.at > max || !(point.total > 0) || !Number.isFinite(point.used)) continue;
    // A rollup represents multiple observations, sometimes at different capacities.
    const weight = point.samples ?? 1;
    used += point.used * weight;
    capacity += point.total * weight;
    last = point.used / point.total;
    peak = Math.max(peak, last, (point.peak_percent ?? 0) / 100);
  }
  return capacity ? [used / capacity, peak, last] : [null, null, null];
}

function slots(queues, number) {
  if (!queues.length || queues.some(q => q.used_slots == null || q.total_slots == null)) return "—";
  const sum = field => number.format(queues.reduce((n, q) => n + q[field], 0));
  return t("nodeMemoryUsage", { used: sum("used_slots"), total: sum("total_slots") });
}

export function renderComparison(container, { names, labels, snapshot, series, metric, chart }) {
  const language = document.documentElement.lang;
  const percent = new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 });
  const number = new Intl.NumberFormat(language, { maximumFractionDigits: 2 });
  const table = document.createElement("table");
  const head = table.createTHead();
  const groups = head.insertRow();
  const columns = head.insertRow();
  function heading(row, text, span = 1) {
    const th = document.createElement("th");
    th.textContent = text;
    th.scope = span > 1 ? "colgroup" : "col";
    th.colSpan = span;
    row.append(th);
    return th;
  }
  heading(groups, t("nodeName")).rowSpan = 2;
  heading(groups, metric + " · " + t("comparisonInterval"), 3);
  const time = snapshot.updated_at && dateFormat(language, { dateStyle: "short", timeStyle: "short" })
    .format(Date.parse(snapshot.updated_at));
  const status = time ? t(snapshot.stale ? "nodeSnapshotStale" : "nodeSnapshotUpdated", { time }) : "";
  heading(groups, [t("comparisonSnapshot"), status].filter(Boolean).join(" · "), 5);
  for (const label of [t("comparisonAverage"), t("comparisonPeak"), t("comparisonLast"),
    t("nodeProcessors"), "CPU", "RAM", t("slots"), "LA"]) heading(columns, label);

  const body = table.createTBody();
  const bounds = chart?.scales.x;
  for (const name of names) {
    const node = snapshot.nodes.get(name);
    const row = body.insertRow();
    const host = heading(row, labels.get(name));
    host.scope = "row";
    const index = chart?.data.datasets.findIndex(dataset => dataset.nodeName === name);
    if (index >= 0) {
      const dataset = chart.data.datasets[index];
      const marker = document.createElement("span");
      marker.className = "comparison-line";
      marker.style.borderColor = dataset.borderColor;
      if (dataset.borderDash.length) marker.style.borderTopStyle = "dashed";
      host.prepend(marker);
      row.classList.toggle("line-hidden", !chart.isDatasetVisible(index));
    }
    if (node.architecture) {
      const arch = document.createElement("small");
      arch.textContent = node.architecture;
      host.append(arch);
    }
    const points = series.find(item => item.name === name)?.points ?? [];
    for (const ratio of summarize(points, bounds?.min ?? -Infinity, bounds?.max ?? Infinity)) {
      const cell = row.insertCell();
      cell.append(metricValue(ratio == null ? "—" : percent.format(ratio)));
      if (ratio != null) cell.dataset.usage = usageLevel(ratio);
    }
    row.insertCell().textContent = node.processors == null ? "—" : number.format(node.processors);
    row.insertCell().append(metricValue(node.cpu_percent == null ? "—" : percent.format(node.cpu_percent / 100)));
    row.insertCell().append(metricValue(node.memory_used == null && node.memory_total == null ? "—" :
      t("nodeMemoryUsage", { used: node.memory_used ?? "—", total: node.memory_total ?? "—" }), "en"));
    row.insertCell().textContent = slots(node.queues, number);
    row.insertCell().append(metricValue(node.load != null && node.load !== "" && Number.isFinite(Number(node.load)) ? number.format(node.load) : "—"));
  }
  container.replaceChildren(table);
  container.hidden = false;
}
