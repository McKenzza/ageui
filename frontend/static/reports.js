import { metricValue } from "./metric-value.js";
import { historyPickers } from "./history-pickers.js";
import { mountFilterSets, formFields } from "./filter-sets.js";
import { calendarDate, timeZone } from "./time-zone.js";
import { calendarField, mountDateRangeCalendar } from "./date-range-calendar.js";
import { choosePDF } from "./pdf-options.js";
import { t } from "./i18n.js";
import { jobCell } from "./jobs.js";
import { statistics, reportCSV, usageSeries, usageCharts } from "./report-series.js";
import { downloadReport, saveFile } from "./report-pdf.js";

const tab = document.querySelector('[aria-controls="reports-view"]');
const form = document.querySelector("#report-form");
const status = document.querySelector("#report-status");
const results = document.querySelector("#report-results");
const download = document.querySelector("#report-download");
const periods = { day: "reportDay", week: "reportWeek", month: "eventsMonth" };
const columns = ["queue", "jobsTab", "historyReportExecutions", "reportHours", "historyReportCPU"];
const filterNames = { q: "historySearch", queue_is: "queue", node_is: "node", result: "historyResult" };
document.querySelector("#report-zone").textContent = timeZone;
function defaultRange() {
  const to = calendarDate();
  return { from: new Date(to.getFullYear(), to.getMonth(), 1), to };
}

const calendar = mountDateRangeCalendar(document.querySelector("#report-calendar"),
  document.querySelector("#report-calendar-status"), "historyCalendarDates", range => {
    form.querySelector('[type="submit"]').disabled = !range.from;
    invalidate();
  }, defaultRange());

let request;
let report;
let message = "";

function calendarDay(date) {
  return [date.getFullYear(), date.getMonth() + 1, date.getDate()].map(n => String(n).padStart(2, "0")).join("-");
}

export function openReport(range, values) {
  form.reset();
  calendar.setRange({ from: range.from ?? new Date(1970, 0, 1), to: range.to ?? calendarDate() });
  for (const name of ["q", "result"]) form.elements[name].value = values.get(name) || "";
  picks.restore(values);
  tab.click();
}

function invalidate() {
  request?.abort();
  request = undefined;
  report = undefined;
  message = "";
  render();
}

function presentation({ rows, filters, stats }) {
  const fields = [periods[filters.group], ...columns];
  const language = document.documentElement.lang;
  const number = new Intl.NumberFormat(language, { maximumFractionDigits: 3 });
  const month = new Intl.DateTimeFormat(language, { month: "short", year: "numeric", timeZone: "UTC" });
  const hours = seconds => seconds == null ? "—" : number.format(seconds / 3600);
  const metrics = row => [number.format(row.jobs), number.format(row.executions), hours(row.runtime_seconds), hours(row.cpu_seconds)];
  const totals = {};
  for (const row of rows) {
    for (const key of ["jobs", "executions", "runtime_seconds", "cpu_seconds"]) {
      if (row[key] != null) totals[key] = (totals[key] ?? 0) + row[key];
    }
  }
  const labels = [t(periods[filters.group])];
  for (const [name, key] of Object.entries(filterNames)) {
    const value = filters[name];
    if (!value) continue;
    const label = name === "result" ? t(value === "error" ? "historyOnlyErrors" : "historyNoErrors") : value;
    labels.push(`${t(key)} · ${label}`);
  }
  return {
    title: t("historyUsageReport"),
    period: `${filters.from} — ${filters.through} ${timeZone}`,
    filters: labels,
    fields,
    headers: fields.map(key => t(key)),
    charts: usageSeries(rows, number),
    extra: stats ? Object.entries(statistics).map(([field, key]) =>
      [t(key), stats[field] == null ? "—" : number.format(stats[field])]) : [],
    totals: metrics(totals),
    rows: rows.map(row => [row.month ? month.format(new Date(row.month + "-01T00:00:00Z")) : row.period, row.queue || "—", ...metrics(row)]),
    note: t("reportNote"),
    filename: `AgeUI-${filters.from}-${filters.through}.pdf`,
  };
}

function render() {
  status.textContent = message ? t(message) : "";
  status.toggleAttribute("data-loading", message === "historyLoading");
  results.hidden = !report;
  if (!report) return;
  const data = presentation(report);
  document.querySelector("#report-period").textContent = data.filters.join("  •  ");
  document.querySelector("#report-charts").replaceChildren(...usageCharts(data.charts));
  const items = data.totals.map((value, i) => [data.headers[i + 2], value]);
  document.querySelector("#report-totals").replaceChildren(...items.concat(data.extra).map(([name, value]) => {
    const item = document.createElement("div");
    const label = document.createElement("dt");
    label.textContent = name;
    const count = document.createElement("dd");
    count.append(metricValue(value));
    item.append(label, count);
    return item;
  }));
  results.querySelector("thead tr").replaceChildren(...data.headers.map(text => {
    const th = document.createElement("th");
    th.scope = "col";
    th.textContent = text;
    return th;
  }));
  const body = document.createDocumentFragment();
  for (const values of data.rows) {
    const tr = document.createElement("tr");
    tr.setAttribute("role", "row");
    values.forEach((value, i) => jobCell(tr, data.fields[i], i >= 2 ? metricValue(value) : value));
    body.append(tr);
  }
  results.querySelector("tbody").replaceChildren(body);
}

async function generate() {
  invalidate();
  if (!calendar.from) return;
  const from = calendarDay(calendar.from);
  const through = calendarDay(calendar.to);
  const params = new URLSearchParams(new FormData(form));
  params.set("q", params.get("q").trim());
  const filters = { from, through, ...Object.fromEntries(params) };
  for (const name of ["queue", "node"]) {
    filters[name + "_is"] = params.getAll(name + "_is").join(", ") || params.get(name);
  }
  const until = new Date(Date.parse(through + "T00:00:00Z") + 86400000).toISOString().slice(0, 10);
  params.set("from", from);
  params.set("until", until);
  params.set("timezone", timeZone);
  const controller = new AbortController();
  request = controller;
  message = "historyLoading";
  render();
  try {
    const response = await fetch(`/api/jobs/history/report?${params}`, {
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(25000)]),
    });
    if (controller.signal.aborted) return;
    if (response.status === 401) {
      location.replace("/login");
      return;
    }
    const data = response.ok ? await response.json() : await response.json().catch(() => ({}));
    if (controller.signal.aborted) return;
    if (!response.ok) {
      message = response.status === 403 ? "accessDenied" : data.code === "history_archive_disabled" ? "reportDisabled"
        : data.code === "history_analysis_too_large" ? "reportTooLarge"
        : data.code === "history_archive_importing" ? "reportImporting"
        : response.status === 429 ? "historyRateLimited" : response.status === 504 ? "historyTimedOut" : "historyError";
    } else {
      const rows = data.rows ?? data;
      message = rows.length ? "" : "reportEmpty";
      if (rows.length) report = { rows, filters, stats: data.totals };
    }
  } catch (error) {
    if (controller.signal.aborted) return;
    message = error.name === "TimeoutError" ? "historyTimedOut" : "historyError";
  }
  if (request === controller) {
    request = undefined;
    render();
  }
}

form.addEventListener("input", invalidate);
form.addEventListener("reset", () => calendar.setRange(defaultRange()));
form.addEventListener("submit", event => {
  event.preventDefault();
  void generate();
});
tab.addEventListener("click", () => {
  if (!report && !request) form.requestSubmit();
});
document.querySelector("#report-csv").addEventListener("click", () => {
  if (!report) return;
  const { from, through, group } = report.filters;
  saveFile(new Blob([reportCSV(report.rows)], { type: "text/csv;charset=utf-8" }), `AgeUI-${group}-${from}-${through}.csv`);
});
download.addEventListener("click", async () => {
  if (!report) return;
  const source = report;
  download.disabled = true;
  try {
    const options = await choosePDF("report", undefined, !!source.stats);
    if (options && source === report) await downloadReport(presentation(source), options);
  } catch {
    if (source === report) status.textContent = t("reportPDFError");
  } finally {
    download.disabled = false;
  }
});
document.addEventListener("languagechange", render);

const picks = historyPickers(form, () => calendar, invalidate);
mountFilterSets("reports", form.querySelector('[type="reset"]'), {
  ...formFields(form),
  ...picks.fields,
  range: calendarField(calendar),
});
