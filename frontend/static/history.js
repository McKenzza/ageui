import { readFilter, saveFilter } from "./filter-state.js";
import { bindFilterReset } from "./filter-picker.js";
import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";
import { exitCodeBadge, schedulerCodeBadge } from "./history-codes.js";
import { formatDuration } from "./duration.js";
import { t } from "./i18n.js";
import { formatRefreshAge, historyRecordLabel, jobCell, jobDetailsButton, setHistoryRefreshState, shortNode } from "./jobs.js";

const active = document.querySelector("#active-jobs-view");
const history = document.querySelector("#job-history");
const activeButton = document.querySelector("#show-active-jobs");
const historyButton = document.querySelector("#show-job-history");
const limit = document.querySelector("#history-limit");
const filtersForm = document.querySelector("#history-filters");
const rows = document.querySelector("#history-rows");
const status = document.querySelector("#history-status");
const windowNote = document.querySelector("#history-window");
const first = document.querySelector("#history-first");
const last = document.querySelector("#history-last");
const previous = document.querySelector("#history-previous");
const pageNumber = document.querySelector("#history-page-number");
const pageInput = document.querySelector("#history-page-input");
const pagePrefix = document.querySelector("#history-page-prefix");
const pageSuffix = document.querySelector("#history-page-suffix");
const pageCountSpinner = document.createElement("span");
pageCountSpinner.className = "history-page-spinner";
const next = document.querySelector("#history-next");
const archiveFooter = document.querySelector("#history-archive-footer");
const archiveStatusText = document.querySelector("#history-archive-status");
const archiveUpdated = document.querySelector("#history-archive-updated");
const archiveUpdatedTime = document.querySelector("#history-archive-updated-time");
const updateArchiveTooltip = attachTooltip(archiveUpdated, {
  label: () => t("historyTitle"),
  content: () => archiveUpdated.getAttribute("aria-label"),
});
const report = document.querySelector("#history-report");
const reportForm = document.querySelector("#history-report-form");
const reportStatus = document.querySelector("#history-report-status");
const reportResults = document.querySelector("#history-report-results");

let archiveStatus;
let archiveDisabled = false;
let archiveStatusPending = false;
let reportRows;
let reportMessage = "";
let reportRequest;

let appliedFilters = new URLSearchParams();
let page;
let loadedSnapshot = "";
let currentPage = 0;
let totalPages = 0;
let lastPageCursor;
let countRequest;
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
  status.toggleAttribute("data-loading", statusKey === "historyLoading");
  renderPagination();
  updateFooter();
}

function renderPagination(syncInput = true) {
  windowNote.hidden = !page?.truncated;
  pageNumber.hidden = !page;
  if (page) {
    const numberFormat = new Intl.NumberFormat(document.documentElement.lang);
    const countKnown = totalPages > 0;
    const label = countKnown ? "historyPageNumber" : "historyCurrentPage";
    const total = countKnown ? numberFormat.format(totalPages) : "";
    const counting = !countKnown && Boolean(countRequest);
    const [prefix, suffix] = t(counting ? "historyPageNumber" : label, {
      number: "\u0000", total: counting ? "\u0001" : total,
    }).split("\u0000");
    pagePrefix.textContent = prefix;
    if (counting) {
      const [before, after] = suffix.split("\u0001");
      pageSuffix.replaceChildren(before, pageCountSpinner, after);
    } else {
      pageSuffix.textContent = suffix;
    }
    if (syncInput || document.activeElement !== pageInput) pageInput.value = String(currentPage + 1);
    if (countKnown) pageInput.max = String(totalPages);
    else pageInput.removeAttribute("max");
    pageInput.disabled = countKnown && totalPages === 1;
    pageInput.readOnly = Boolean(request);
    const digits = countKnown ? String(totalPages).length : Math.max(5, String(currentPage + 1).length);
    pageInput.style.setProperty("--page-digits", digits);
    pageInput.setAttribute("aria-label", t(label, { number: numberFormat.format(currentPage + 1), total }));
  }
  const hasPreviousPage = page?.cursor_pagination ? Boolean(page.previous_cursor) : currentPage > 0;
  const hasNextPage = page?.cursor_pagination ? Boolean(page.next_cursor) : page && currentPage + 1 < totalPages;
  previous.disabled = Boolean(request) || !hasPreviousPage;
  next.disabled = Boolean(request) || !(hasNextPage || page?.truncated) ||
    Boolean(!page?.cursor_pagination && statusKey && statusKey !== "historyEmpty");
  first.disabled = Boolean(request) || !page || currentPage === 0;
  last.disabled = Boolean(request) || !page || totalPages <= currentPage + 1;
}

async function loadPageCount() {
  if (!page?.cursor_pagination || totalPages || countRequest) return;
  const controller = new AbortController();
  countRequest = controller;
  renderPagination(false);
  const params = new URLSearchParams(appliedFilters);
  params.set("limit", limit.value);
  params.set("cursor", loadedSnapshot);
  try {
    const response = await fetch(`/api/jobs/history?${params}`, { signal: controller.signal });
    if (!response.ok || countRequest !== controller) return;
    const result = await response.json();
    if (countRequest !== controller || !Number.isSafeInteger(result.total_pages) || result.total_pages <= 0) return;
    totalPages = result.total_pages;
    lastPageCursor = result.last_cursor;
  } catch {
    // Navigation by cursor remains available when the count cannot be read.
  } finally {
    if (countRequest === controller) {
      countRequest = undefined;
      renderPagination(false);
    }
  }
}

async function load(targetPage, cursor, { older = false, seek = false } = {}) {
  request?.abort();
  const controller = new AbortController();
  request = controller;
  statusKey = "historyLoading";
  render();

  const params = new URLSearchParams(appliedFilters);
  params.set("limit", limit.value);
  params.set("pagination", "cursor");
  if (older) params.set("older", "1");
  else if (!seek && targetPage > 0) params.set("page", String(targetPage + 1));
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
        if (response.status === 409) statusKey = "historyChanged";
        else if (response.status === 400) {
          statusKey = params.has("page") && page?.cursor_pagination ? "historyInvalidPage" : "historyInvalidFilters";
        } else statusKey = "historyError";
        return;
      }
      const result = await response.json();
      if (request !== controller) return;
      page = result;
      if (result.archive_import) {
        archiveStatus = result.archive_import;
        renderArchiveStatus();
      }
      currentPage = targetPage;
      if (!result.cursor_pagination) totalPages = result.total_pages;
      loadedSnapshot = result.snapshot_cursor;
      if (!cursor) updatedAt = Date.now();
      if (!older || !result.truncated || block + 1 === blocks) {
        statusKey = page.jobs.length ? "" : "historyEmpty";
        return true;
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
      if (!statusKey || statusKey === "historyEmpty") void loadPageCount();
    }
  }
}

function resetHistory(cursor) {
  countRequest?.abort();
  countRequest = undefined;
  totalPages = 0;
  lastPageCursor = undefined;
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

function historyFilterParams(values) {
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
  return filters;
}

const updateHistoryReset = bindFilterReset(document.querySelector("#history-clear-filters"), () => {
  filtersForm.reset();
  applyHistoryFilters(new FormData(filtersForm));
});

function syncHistoryReset() {
  updateHistoryReset(appliedFilters.size > 0 || [...new FormData(filtersForm).values()].some(Boolean));
}

attachTooltip(document.querySelector("#history-apply-filters"), { label: () => t("historyApplyFilters") });
filtersForm.addEventListener("input", syncHistoryReset);

function updateHistoryFilters(values) {
  appliedFilters = historyFilterParams(values);
  syncHistoryReset();
  for (const control of filtersForm.elements) {
    if (control.name) control.toggleAttribute("data-filter-active", appliedFilters.has(control.name));
  }
}

function applyHistoryFilters(values) {
  updateHistoryFilters(values);
  saveFilter("history-filters", new URLSearchParams([...values].filter(([, value]) => value.trim())).toString());
  void resetHistory(loadedSnapshot);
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
  applyHistoryFilters(values);
});

activeButton.addEventListener("click", () => {
  saveFilter("jobs-view", "");
  showHistory(false);
});
historyButton.addEventListener("click", () => {
  saveFilter("jobs-view", "history");
  showHistory(true);
});
limit.addEventListener("change", () => resetHistory(loadedSnapshot));
first.addEventListener("click", () => {
  void load(0, loadedSnapshot);
});
last.addEventListener("click", () => {
  if (totalPages <= currentPage + 1) return;
  if (lastPageCursor) void load(totalPages - 1, lastPageCursor, { seek: true });
  else void load(totalPages - 1, loadedSnapshot);
});
previous.addEventListener("click", () => {
  if (page?.cursor_pagination) {
    if (page.previous_cursor) void load(currentPage - 1, page.previous_cursor, { seek: true });
    return;
  }
  void load(currentPage - 1, loadedSnapshot);
});
next.addEventListener("click", async () => {
  const targetPage = currentPage + 1;
  if (page?.cursor_pagination) {
    if (page.next_cursor) void load(targetPage, page.next_cursor, { seek: true });
    return;
  }
  if (targetPage >= totalPages) {
    if (!page.truncated || !await load(currentPage, page.page_cursor, { older: true })) return;
  }
  if (targetPage < totalPages) void load(targetPage, loadedSnapshot);
});

function choosePage() {
  if (!page || request) return;
  const targetPage = pageInput.valueAsNumber - 1;
  if (!Number.isSafeInteger(targetPage) || targetPage < 0 || (totalPages > 0 && targetPage >= totalPages)) {
    pageInput.value = String(currentPage + 1);
    return;
  }
  if (targetPage !== currentPage) void load(targetPage, loadedSnapshot);
}

pageInput.addEventListener("change", choosePage);
pageNumber.addEventListener("submit", event => {
  event.preventDefault();
  choosePage();
});
function renderArchiveStatus() {
  archiveFooter.hidden = !archiveStatus;
  report.hidden = archiveStatus?.percent !== 100;
  if (!archiveStatus) return;
  const locale = document.documentElement.lang;
  const updatedAt = Date.parse(archiveStatus.updated_at);
  const ready = archiveStatus.state === "ready" && Number.isFinite(updatedAt);
  archiveUpdated.hidden = !ready;
  archiveStatusText.hidden = ready;
  if (ready) {
    const time = new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "medium" }).format(updatedAt);
    archiveUpdatedTime.textContent = formatRefreshAge(updatedAt, locale);
    archiveUpdatedTime.dateTime = new Date(updatedAt).toISOString();
    archiveUpdated.setAttribute("aria-label", t("historyArchiveReady", { time }));
    updateArchiveTooltip();
  } else {
    dismissTooltipWithin(archiveUpdated);
    const percent = new Intl.NumberFormat(locale, { style: "percent" }).format(archiveStatus.percent / 100);
    archiveStatusText.textContent = t(archiveStatus.state === "error" ? "historyArchiveError" : "historyArchiveImporting", { percent });
  }
}

async function refreshArchiveStatus() {
  if (archiveDisabled || archiveStatusPending) return;
  archiveStatusPending = true;
  try {
    const response = await fetch("/api/jobs/history/import", { signal: AbortSignal.timeout(10000) });
    if (response.ok) {
      archiveStatus = await response.json();
      renderArchiveStatus();
    } else if (response.status === 404) {
      archiveDisabled = true;
    }
  } catch {
    // Keep the last known progress until the next successful poll.
  } finally {
    archiveStatusPending = false;
  }
}

function renderReport() {
  reportStatus.textContent = reportMessage ? t(reportMessage) : "";
  reportStatus.toggleAttribute("data-loading", reportMessage === "historyLoading");
  reportResults.hidden = !reportRows?.length;
  const number = new Intl.NumberFormat(document.documentElement.lang, { maximumFractionDigits: 2 });
  reportResults.querySelector("tbody").replaceChildren(...(reportRows ?? []).map(item => {
    const row = document.createElement("tr");
    jobCell(row, "queue", item.queue || "—");
    jobCell(row, "historyReportExecutions", number.format(item.executions));
    jobCell(row, "historyRuntime", formatDuration(item.runtime_seconds));
    jobCell(row, "historyReportCPU", item.cpu_seconds == null ? "—" : number.format(item.cpu_seconds / 3600));
    return row;
  }));
}

const todayUTC = new Date().toISOString().slice(0, 10);
reportForm.elements.from.value = todayUTC.slice(0, 8) + "01";
reportForm.elements.through.value = todayUTC;
reportForm.addEventListener("submit", async event => {
  event.preventDefault();
  reportRequest?.abort();
  const values = new FormData(reportForm);
  const from = values.get("from");
  const through = values.get("through");
  reportRows = undefined;
  if (from > through) {
    reportMessage = "historyInvalidDates";
    renderReport();
    return;
  }
  const until = new Date(Date.parse(through + "T00:00:00Z") + 86400000).toISOString().slice(0, 10);
  const controller = new AbortController();
  reportRequest = controller;
  reportMessage = "historyLoading";
  renderReport();
  try {
    const response = await fetch(`/api/jobs/history/report?${new URLSearchParams({ from, until })}`, {
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]),
    });
    if (response.status === 401) {
      location.replace("/login");
      return;
    }
    if (!response.ok) throw new Error("Report unavailable");
    const rows = await response.json();
    if (reportRequest !== controller || controller.signal.aborted) return;
    reportRows = rows;
    reportMessage = rows.length ? "" : "historyEmpty";
  } catch {
    if (reportRequest !== controller || controller.signal.aborted) return;
    reportMessage = "historyError";
  }
  renderReport();
});

void refreshArchiveStatus();
setInterval(() => {
  if (!document.hidden) void refreshArchiveStatus();
}, 5000);

document.addEventListener("languagechange", () => {
  render();
  renderArchiveStatus();
  renderReport();
});

const savedFilters = new URLSearchParams(readFilter("history-filters"));
for (const control of filtersForm.elements) {
  if (control.name) control.value = savedFilters.get(control.name) ?? "";
}
updateHistoryFilters(new FormData(filtersForm));
if (readFilter("jobs-view") === "history") showHistory(true);
