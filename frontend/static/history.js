import { dismissTooltipWithin } from "./tooltip.js";
import { exitCodeBadge, schedulerCodeBadge } from "./history-codes.js";
import { formatDuration } from "./duration.js";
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
const pageNumber = document.querySelector("#history-page-number");
const next = document.querySelector("#history-next");

let appliedFilters = new URLSearchParams();
let page;
let loadedSnapshot = "";
let cursors = [];
let currentPage = 0;
let totalPages = 1;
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
  dismissTooltipWithin(rows);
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
    jobCell(row, "historyRuntime", formatDuration(job.runtime_seconds));
    jobCell(row, "historyExit", exitCodeBadge(job.exit_status, job.failed));
    jobCell(row, "historyFailedCode", schedulerCodeBadge(job.failed));
    return row;
  }));
  status.textContent = statusKey ? t(statusKey) : "";
  windowNote.hidden = !page?.truncated;
  pageNumber.hidden = !page;
  const numberFormat = new Intl.NumberFormat(document.documentElement.lang);
  pageNumber.textContent = page ? t("historyPageNumber", {
    number: numberFormat.format(currentPage + 1),
    total: numberFormat.format(totalPages),
  }) : "";
  previous.disabled = Boolean(request) || currentPage === 0;
  const hasNextPage = cursors[currentPage + 1] || page?.next_cursor;
  const older = page?.truncated && !hasNextPage;
  next.textContent = t(older ? "historyLoadOlder" : "historyNext");
  next.disabled = Boolean(request) || !(hasNextPage || older) || Boolean(statusKey && statusKey !== "historyEmpty");
  updateFooter();
}

async function load(targetPage, cursor, older = false) {
  request?.abort();
  const controller = new AbortController();
  request = controller;
  statusKey = "historyLoading";
  render();

  const params = new URLSearchParams(appliedFilters);
  params.set("limit", limit.value);
  if (older) params.set("older", "1");
  const blockBytes = page?.block_bytes || 32 * 2 ** 20;
  const blocks = older ? Math.max(1, Math.min(4, Math.floor(128 * 2 ** 20 / blockBytes))) : 1;
  try {
    for (let block = 0; block < blocks; block++) {
      if (cursor) params.set("cursor", cursor);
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
      currentPage = targetPage;
      cursors[targetPage] = result.page_cursor;
      if (!cursor || older || result.snapshot_cursor === loadedSnapshot) totalPages = result.total_pages;
      if (!cursor || older) loadedSnapshot = result.snapshot_cursor;
      if (!cursor) updatedAt = Date.now();
      if (!older || !result.truncated || block + 1 === blocks) {
        statusKey = page.jobs.length ? "" : "historyEmpty";
        break;
      }
      cursor = result.page_cursor;
      render();
    }
  } catch {
    if (request === controller) statusKey = "historyError";
  } finally {
    if (request === controller) {
      request = undefined;
      render();
    }
  }
}

function resetHistory(cursor) {
  cursors = [];
  currentPage = 0;
  page = undefined;
  return load(0, cursor);
}

function reloadHistory() {
  loadedSnapshot = "";
  return resetHistory("");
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
  void resetHistory(loadedSnapshot);
});

document.querySelector("#history-clear-filters").addEventListener("click", () => {
  filtersForm.reset();
  appliedFilters = new URLSearchParams();
  void resetHistory(loadedSnapshot);
});

activeButton.addEventListener("click", () => showHistory(false));
historyButton.addEventListener("click", () => showHistory(true));
limit.addEventListener("change", () => resetHistory(loadedSnapshot));
previous.addEventListener("click", () => {
  const targetPage = currentPage - 1;
  void load(targetPage, cursors[targetPage]);
});
next.addEventListener("click", () => {
  const targetPage = currentPage + 1;
  const cursor = cursors[targetPage] || page.next_cursor;
  if (cursor) void load(targetPage, cursor);
  else if (page.truncated) void load(currentPage, page.page_cursor, true);
});
document.addEventListener("languagechange", render);
