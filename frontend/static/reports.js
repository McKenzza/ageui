import { t } from "./i18n.js";
import { jobCell } from "./jobs.js";
import { downloadReport } from "./report-pdf.js";

const tab = document.querySelector('[aria-controls="reports-view"]');
const form = document.querySelector("#report-form");
const status = document.querySelector("#report-status");
const results = document.querySelector("#report-results");
const download = document.querySelector("#report-download");
const columns = ["eventsMonth", "queue", "jobsTab", "historyReportExecutions", "reportHours", "historyReportCPU"];
const filterNames = { q: "historySearch", queue: "queue", node: "node", result: "historyResult" };
const today = new Date().toISOString().slice(0, 10);
form.elements.from.defaultValue = today.slice(0, 8) + "01";
form.elements.through.defaultValue = today;

let request;
let report;
let message = "";

function calendarDay(date) {
  return [date.getFullYear(), date.getMonth() + 1, date.getDate()].map(n => String(n).padStart(2, "0")).join("-");
}

export function openReport(range, values) {
  form.reset();
  form.elements.from.value = range.from ? calendarDay(range.from) : "1970-01-01";
  form.elements.through.value = range.to ? calendarDay(range.to) : today;
  for (const name of Object.keys(filterNames)) form.elements[name].value = values.get(name) || "";
  tab.click();
}

function invalidate() {
  request?.abort();
  request = undefined;
  report = undefined;
  message = "";
  render();
}

function presentation({ rows, filters }) {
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
  const labels = [];
  for (const [name, key] of Object.entries(filterNames)) {
    const value = filters[name];
    if (!value) continue;
    const label = name === "result" ? t(value === "error" ? "historyOnlyErrors" : "historyNoErrors") : value;
    labels.push(`${t(key)} · ${label}`);
  }
  return {
    title: t("historyUsageReport"),
    period: `${filters.from} — ${filters.through} UTC`,
    filters: labels,
    headers: columns.map(key => t(key)),
    totals: metrics(totals),
    rows: rows.map(row => [month.format(new Date(row.month + "-01T00:00:00Z")), row.queue || "—", ...metrics(row)]),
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
  document.querySelector("#report-period").textContent = [data.period, ...data.filters].join("  •  ");
  document.querySelector("#report-totals").replaceChildren(...data.totals.map((value, i) => {
    const item = document.createElement("div");
    const label = document.createElement("dt");
    label.textContent = data.headers[i + 2];
    const count = document.createElement("dd");
    count.textContent = value;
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
    values.forEach((value, i) => jobCell(tr, columns[i], value));
    body.append(tr);
  }
  results.querySelector("tbody").replaceChildren(body);
}

async function generate() {
  invalidate();
  const filters = Object.fromEntries([...new FormData(form)].map(([key, value]) => [key, value.trim()]));
  const { from, through, ...rest } = filters;
  if (from > through) {
    message = "historyInvalidDates";
    render();
    return;
  }
  const until = new Date(Date.parse(through + "T00:00:00Z") + 86400000).toISOString().slice(0, 10);
  const params = new URLSearchParams({ group: "month", from, until, ...rest });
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
      message = data.code === "history_archive_disabled" ? "reportDisabled"
        : data.code === "history_archive_importing" ? "reportImporting"
        : response.status === 429 ? "historyRateLimited" : response.status === 504 ? "historyTimedOut" : "historyError";
    } else {
      message = data.length ? "" : "reportEmpty";
      if (data.length) report = { rows: data, filters };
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
form.addEventListener("reset", invalidate);
form.addEventListener("submit", event => {
  event.preventDefault();
  void generate();
});
tab.addEventListener("click", () => {
  if (!report && !request) form.requestSubmit();
});
download.addEventListener("click", async () => {
  if (!report) return;
  const source = report;
  download.disabled = true;
  try {
    await downloadReport(presentation(source));
  } catch {
    if (source === report) status.textContent = t("reportPDFError");
  } finally {
    download.disabled = false;
  }
});
document.addEventListener("languagechange", render);
