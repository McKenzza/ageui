import { t } from "./i18n.js";
import { historyRecordLabel, jobCell, jobDetailsButton, setHistoryRefreshState, shortNode } from "./jobs.js";

const active = document.querySelector("#active-jobs-view");
const history = document.querySelector("#job-history");
const activeButton = document.querySelector("#show-active-jobs");
const historyButton = document.querySelector("#show-job-history");
const limit = document.querySelector("#history-limit");
const filtersForm = document.querySelector("#history-filters");
const rows = document.querySelector("#history-rows");
const status = document.querySelector("#history-status");
const windowNote = document.querySelector("#history-window");
const previous = document.querySelector("#history-previous");
const next = document.querySelector("#history-next");

let appliedFilters = new URLSearchParams();
let page;
let cursors = [""];
let statusKey = "";
let request;
let updatedAt;

function updateFooter() {
  setHistoryRefreshState(history.hidden ? undefined : {
    reload: reloadHistory, updatedAt, loading: Boolean(request),
  });
}

function render() {
  const format = new Intl.DateTimeFormat(document.documentElement.lang, {
    dateStyle: "medium", timeStyle: "short",
  });
  rows.replaceChildren(...(page?.jobs ?? []).map(job => {
    const row = document.createElement("tr");
    row.setAttribute("role", "row");
    const params = new URLSearchParams({ submission_time: job.submission_time, cursor: page.snapshot_cursor, records: "1" });
    const endpoint = `/api/jobs/history/${encodeURIComponent(job.id)}?${params}`;
    const details = jobDetailsButton(row, {
      ...job,
      status: "historyLastRecord",
      start_time: job.start_time ? format.format(job.start_time * 1000) : "",
      submission_time: job.submission_time ? format.format(job.submission_time * 1000) : "",
    }, endpoint);
    jobCell(row, "jobID", String(job.id));
    jobCell(row, "jobName", details);
    jobCell(row, "queue", job.queue || "—");
    jobCell(row, "node", shortNode(job.node) || "—");
    jobCell(row, "historyLastRecord", historyRecordLabel(job));
    jobCell(row, "historyFinished", format.format(job.end_time * 1000));
    jobCell(row, "historyExit", String(job.exit_status));
    jobCell(row, "historyFailedCode", String(job.failed));
    return row;
  }));
  status.textContent = statusKey ? t(statusKey) : "";
  windowNote.hidden = !page?.truncated;
  previous.disabled = Boolean(request) || cursors.length < 2;
  const older = page?.truncated && !page.next_cursor;
  next.textContent = t(older ? "historyLoadOlder" : "historyNext");
  next.disabled = Boolean(request) || !(page?.next_cursor || older) || Boolean(statusKey && statusKey !== "historyEmpty");
  updateFooter();
}

async function load(targetCursors, reset = false, older = false) {
  request?.abort();
  const controller = new AbortController();
  request = controller;
  if (reset) {
    cursors = [""];
    page = undefined;
  }
  statusKey = "historyLoading";
  render();

  const params = new URLSearchParams(appliedFilters);
  params.set("limit", limit.value);
  if (targetCursors.at(-1)) params.set("cursor", targetCursors.at(-1));
  if (older) params.set("older", "1");
  try {
    const response = await fetch(`/api/jobs/history?${params}`, { signal: controller.signal });
    if (request !== controller) return;
    if (response.status === 401) {
      location.replace("/login");
      return;
    }
    if (!response.ok) {
      statusKey = response.status === 409 ? "historyChanged" :
        response.status === 400 ? "historyInvalidFilters" : "historyError";
      return;
    }
    const result = await response.json();
    if (request !== controller) return;
    page = result;
    cursors = [...targetCursors.slice(0, -1), result.page_cursor];
    if (!targetCursors.at(-1)) updatedAt = Date.now();
    statusKey = page.jobs.length ? "" : "historyEmpty";
  } catch {
    if (request === controller) statusKey = "historyError";
  } finally {
    if (request === controller) {
      request = undefined;
      render();
    }
  }
}

function reloadHistory() {
  return load([""], true);
}

function showHistory(show) {
  active.hidden = show;
  history.hidden = !show;
  activeButton.setAttribute("aria-pressed", String(!show));
  historyButton.setAttribute("aria-pressed", String(show));
  if (show && !page && !request) void reloadHistory();
  else updateFooter();
}

filtersForm.addEventListener("submit", event => {
  event.preventDefault();
  const values = new FormData(filtersForm);
  const from = values.get("ended_from");
  const through = values.get("ended_before");
  if (from && through && from > through) {
    statusKey = "historyInvalidDates";
    render();
    return;
  }
  const filters = new URLSearchParams();
  for (const [name, rawValue] of values) {
    const value = rawValue.trim();
    if (!value) continue;
    if (name === "ended_from" || name === "ended_before") {
      const date = new Date(`${value}T00:00:00`);
      if (name === "ended_before") date.setDate(date.getDate() + 1);
      filters.set(name, String(date.getTime() / 1000));
    } else {
      filters.set(name, value);
    }
  }
  appliedFilters = filters;
  void reloadHistory();
});

document.querySelector("#history-clear-filters").addEventListener("click", () => {
  filtersForm.reset();
  appliedFilters = new URLSearchParams();
  void reloadHistory();
});

activeButton.addEventListener("click", () => showHistory(false));
historyButton.addEventListener("click", () => showHistory(true));
limit.addEventListener("change", reloadHistory);
previous.addEventListener("click", () => load(cursors.slice(0, -1)));
next.addEventListener("click", () => {
  if (page.next_cursor) void load([...cursors, page.next_cursor]);
  else if (page.truncated) void load([...cursors, page.snapshot_cursor], false, true);
});
document.addEventListener("languagechange", render);
