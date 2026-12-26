import { allowed } from "./permissions.js";
import { allJobs, clusterActiveJobs, jobsError, jobsLoaded, refreshJobs, showClusterJobs, showOwnStatus } from "./jobs.js";
import { historyDates, showTodayHistory } from "./history.js";
import { calendarDate, dateFormat, timeZone } from "./time-zone.js";
import { t } from "./i18n.js";

const overview = document.querySelector("#overview-view");
const cluster = document.querySelector(".overview-cluster-jobs");
const active = document.querySelector("#overview-active");
const today = document.querySelector("#overview-today");
cluster.hidden = !allowed("jobs.read.all");
active.hidden = overview.querySelector("#overview-jobs h3").hidden = !allowed("jobs.read.own");
today.hidden = document.querySelector("#overview-day").hidden = !allowed("history.read.own");
const rows = new Map();
let summary, pending, midnight;

for (const source of document.querySelectorAll("#job-status-overview [data-job-status]")) {
  const status = source.dataset.jobStatus;
  const row = document.createElement("button");
  row.type = "button";
  for (const child of source.children) row.append(child.cloneNode(true));
  row.addEventListener("click", () => showOwnStatus(status));
  rows.set(status, row);
  active.append(row);
}
cluster.addEventListener("click", showClusterJobs);
today.addEventListener("click", showTodayHistory);

function note(id, key) {
  const element = document.getElementById(id);
  element.hidden = !key;
  element.textContent = key ? t(key) : "";
}

function render() {
  if (overview.hidden) return;
  const lang = document.documentElement.lang;
  const number = new Intl.NumberFormat(lang);
  cluster.disabled = document.querySelector("#job-scope").hidden || !jobsLoaded;
  document.querySelector("#cluster-active-jobs").textContent =
    clusterActiveJobs == null ? "—" : number.format(clusterActiveJobs);
  const counts = new Map();
  for (const job of allJobs) counts.set(job.status, (counts.get(job.status) ?? 0) + 1);
  for (const [status, row] of rows) {
    const count = counts.get(status) ?? 0;
    row.disabled = !jobsLoaded;
    row.querySelector("strong").textContent = jobsLoaded ? number.format(count) : "—";
  }
  note("overview-active-note", jobsError);
  today.querySelector("strong").textContent = summary?.count == null ? "—" : number.format(summary.count);
  note("overview-today-note", summary?.note ?? (pending ? "historyLoading" : ""));
  document.querySelector("#overview-day").textContent =
    dateFormat(lang, { dateStyle: "medium" }).format(Date.now()) + " · " + timeZone;
}

export async function updateOverviewJobs(manual) {
  if (manual) void refreshJobs();
  if (today.hidden) return render();
  const date = calendarDate();
  const params = historyDates({ from: date, to: date });
  const start = params.get("ended_from");
  clearTimeout(midnight);
  midnight = setTimeout(() => {
    if (!document.hidden && !overview.hidden) void updateOverviewJobs(false);
  }, Math.max(1000, Number(params.get("ended_before")) * 1000 - Date.now() + 100));
  if (summary?.start !== start) summary = undefined;
  if (pending?.start === start || (!manual && summary && Date.now() - summary.at < 300000)) {
    render();
    return;
  }
  pending?.controller.abort();
  const controller = new AbortController();
  pending = { start, controller };
  render();
  params.set("pagination", "count");
  try {
    const response = await fetch("/api/jobs/history?" + params, {
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
    });
    if (response.status === 401) location.replace("/login");
    if (!response.ok) throw new Error("History unavailable");
    const page = await response.json();
    if (controller.signal.aborted) return;
    if (!Number.isSafeInteger(page.total_jobs)) throw new Error("Missing count");
    summary = { start, at: Date.now(), count: page.total_jobs, note: page.truncated ? "historyWindow" : "" };
  } catch {
    if (!controller.signal.aborted) summary = { start, at: Date.now(), note: "historyError" };
  } finally {
    if (pending?.controller === controller) {
      pending = undefined;
      render();
    }
  }
}

export function closeOverviewJobs() {
  clearTimeout(midnight);
  pending?.controller.abort();
  pending = undefined;
}

document.addEventListener("jobsupdated", render);
document.addEventListener("languagechange", render);
