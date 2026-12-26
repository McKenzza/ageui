import { allowed } from "./permissions.js";
import { syncHistoryCharts } from "./history-charts.js";
import { jobSort } from "./job-sort.js";
import { historyPickers } from "./history-pickers.js";
import { mountFilterSets, formFields, field } from "./filter-sets.js";
import { dateFormat, dayStart, profile, timeZone } from "./time-zone.js";
import { openReport } from "./reports.js";
import { shortNode } from "./host-name.js";
import { dateKey, savedCalendarDate, calendarField, mountDateRangeCalendar } from "./date-range-calendar.js";
import { readFilter, saveFilter } from "./filter-state.js";
import { bindFilterReset } from "./filter-picker.js";
import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";
import { exitCodeBadge, schedulerCodeBadge } from "./history-codes.js";
import { formatDuration } from "./duration.js";
import { t } from "./i18n.js";
import { formatRefreshAge, historyRecordLabel, jobCell, jobDetailsButton, setJobName, setHistoryRefreshState } from "./jobs.js";

const active = document.querySelector("#active-jobs-view");
const history = document.querySelector("#job-history");
const activeButton = document.querySelector("#show-active-jobs");
const historyButton = document.querySelector("#show-job-history");
const limit = document.querySelector("#history-limit");
const savedLimit = readFilter(limit.id);
if ([...limit.options].some(option => option.value === savedLimit)) limit.value = savedLimit;
const calendar = document.querySelector("#history-calendar");
const filtersForm = document.querySelector("#history-filters");
const historyScope = document.querySelector("#history-scope");
const ownerFilter = document.querySelector("#history-owner-filter");
historyScope.hidden = !allowed("history.read.all");
let clusterHistory = !historyScope.hidden && readFilter("history-scope") === "all";

function syncScope() {
  for (const button of historyScope.querySelectorAll("button")) {
    button.setAttribute("aria-pressed", String(button.dataset.historyScope === (clusterHistory ? "all" : "own")));
  }
  ownerFilter.hidden = !clusterHistory;
  document.querySelector("#history-owner-column").hidden = !clusterHistory;
  if (!clusterHistory && sorting.field === "owner") sorting.reset();
  else sorting.sync();
  document.querySelector("#history-report").hidden = clusterHistory || !allowed("reports.read.own");
}

function setScope(all) {
  const changed = clusterHistory !== all;
  clusterHistory = all;
  if (changed) {
    loadedSnapshot = "";
    dateRange.setYears([]);
    void loadYears();
  }
  saveFilter("history-scope", all ? "all" : "");
  syncScope();
  storeHistoryFilters();
}

historyScope.addEventListener("click", event => {
  const button = event.target.closest("button");
  if (!button || historyScope.hidden) return;
  const all = button.dataset.historyScope === "all";
  if (all === clusterHistory) return;
  setScope(all);
  void resetHistory("");
});

const rows = document.querySelector("#history-rows");
const sorting = jobSort(rows, applyHistoryFilters);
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
const updateArchiveTooltip = attachTooltip(archiveFooter, {
  label: () => t("historyTitle"),
  content: () => {
    const label = archiveFooter.getAttribute("aria-label");
    if (archiveFooter.dataset.state !== "ready") return label;
    return label + " · " + formatRefreshAge(Date.parse(archiveStatus.updated_at), document.documentElement.lang);
  },
});

let archiveStatus;
let archiveDisabled = false;
let archiveStatusPending = false;
let archiveStatusStale = false;

let historyFilterTimer;
let appliedFilters = new URLSearchParams();
let page;
let loadedSnapshot = "";
let currentPage = 0;
const outcomeSummary = document.querySelector("#history-outcomes");
let outcomes;
let totalPages = 0;
let lastPageCursor;
const pageCursors = new Map();
let countRequest;
let statusKey = "";
let request;
let updatedAt;

function updateFooter() {
  setHistoryRefreshState(history.hidden ? undefined : {
    reload: reloadHistory, updatedAt, loading: Boolean(request),
    error: statusKey === "historyEmpty" ? "" : statusKey,
  });
}

function render() {
  const format = dateFormat(document.documentElement.lang, {
    dateStyle: "medium", timeStyle: "short",
  });
  dismissTooltipWithin(rows);
  rows.replaceChildren(...(page?.jobs ?? []).map(job => {
    const row = document.createElement("tr");
    row.setAttribute("role", "row");
    const endpoint = historyEndpoint(job, page.details_cursor || page.snapshot_cursor);
    const own = !clusterHistory || job.owner === profile.user;
    const details = own ? jobDetailsButton(row, {
      ...job,
      status: "historyLastRecord",
    }, endpoint) : setJobName(document.createElement("span"), job);
    jobCell(row, "jobID", String(job.id));
    jobCell(row, "jobName", details);
    if (clusterHistory) jobCell(row, "jobFieldOwner", job.owner);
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
  syncHistoryCharts(page, page && historyRequestParams());
  renderPagination();
  updateFooter();
}

function renderPagination(syncInput = true) {
  windowNote.hidden = !page?.truncated;
  pageNumber.hidden = !page;
  outcomeSummary.hidden = !page || !outcomes;
  if (!outcomeSummary.hidden) {
    const format = new Intl.NumberFormat(document.documentElement.lang);
    outcomeSummary.firstElementChild.textContent = t("historySuccessfulCount", { count: format.format(outcomes.successful) });
    outcomeSummary.lastElementChild.textContent = t("historyErrorCount", { count: format.format(outcomes.failed) });
  }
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
  if (currentPage === 0 && !page.next_cursor) {
    // All matching jobs fit on this page, including the empty result.
    const failed = page.jobs.filter(job => job.failed || job.exit_status).length;
    outcomes = { successful: page.jobs.length - failed, failed };
    totalPages = 1;
    renderPagination(false);
    return;
  }
  const controller = new AbortController();
  countRequest = controller;
  renderPagination(false);
  const params = historyRequestParams();
  params.set("limit", limit.value);
  params.set("cursor", loadedSnapshot);
  params.set("pagination", "summary");
  try {
    const response = await fetch(`/api/jobs/history?${params}`, { signal: controller.signal });
    if (!response.ok || countRequest !== controller) return;
    const result = await response.json();
    if (countRequest !== controller || !Number.isSafeInteger(result.total_pages) || result.total_pages <= 0) return;
    totalPages = result.total_pages;
    outcomes = result.outcomes;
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

function historyFailure(status) {
  if (status === 403) return "accessDenied";
  if (status === 429) return "historyRateLimited";
  if (status === 504) return "historyTimedOut";
  return "historyError";
}

async function load(targetPage, cursor, { older = false, seek = false } = {}) {
  request?.abort();
  const controller = new AbortController();
  request = controller;
  statusKey = "historyLoading";
  render();

  const params = historyRequestParams();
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
        } else statusKey = historyFailure(response.status);
        return;
      }
      const result = await response.json();
      if (request !== controller) return;
      page = result;
      if (result.archive_import) {
        archiveStatusStale = false;
        archiveStatus = result.archive_import;
        renderArchiveStatus();
      }
      currentPage = targetPage;
      if (result.cursor_pagination) {
        for (const [index, token] of [[targetPage - 1, result.previous_cursor], [targetPage + 1, result.next_cursor]]) {
          if (!token || index <= 0) continue;
          pageCursors.set(index, token);
          if (pageCursors.size > 128) pageCursors.delete(pageCursors.keys().next().value);
        }
      }
      if (!result.cursor_pagination) {
        totalPages = result.total_pages;
        outcomes = result.outcomes;
      }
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
  outcomes = undefined;
  lastPageCursor = undefined;
  pageCursors.clear();
  currentPage = 0;
  page = undefined;
  return load(0, cursor);
}

let yearRequest;
let yearsExpire = 0;
async function loadYears() {
  yearRequest?.abort();
  const controller = new AbortController();
  yearRequest = controller;
  const params = new URLSearchParams({ options: "years", timezone: timeZone });
  if (clusterHistory) params.set("scope", "all");
  try {
    const response = await fetch("/api/jobs/history?" + params, {
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(20000)]),
    });
    if (!response.ok) throw new Error();
    const { years } = await response.json();
    if (yearRequest !== controller) return;
    if (!Array.isArray(years)) throw new Error();
    dateRange.setYears(years);
    yearsExpire = Date.now() + 60000;
  } catch {
    // A failed lookup must not prevent manual date selection.
    if (yearRequest === controller) dateRange.setYears();
  } finally {
    if (yearRequest === controller) yearRequest = undefined;
  }
}

function reloadHistory() {
  void loadYears();
  loadedSnapshot = "";
  return resetHistory("");
}

function showHistory(show) {
  if (show ? historyButton.hidden : activeButton.hidden) return;
  active.hidden = show;
  history.hidden = !show;
  calendar.hidden = !show;
  activeButton.setAttribute("aria-pressed", String(!show));
  historyButton.setAttribute("aria-pressed", String(show));
  if (show && !page && !request) void reloadHistory();
  else {
    if (show && !yearRequest && Date.now() >= yearsExpire) void loadYears();
    updateFooter();
  }
}

function historyRequestParams() {
  const params = historyDates(dateRange, new URLSearchParams(appliedFilters));
  params.set("sort", sorting.field);
  params.set("order", sorting.order);
  if (clusterHistory) params.set("scope", "all");
  return params;
}

export function historyDates(dateRange, params = new URLSearchParams()) {
  if (dateRange.from) params.set("ended_from", String(Math.max(1, dayStart(dateRange.from))));
  if (dateRange.to) {
    const end = new Date(dateRange.to);
    end.setDate(end.getDate() + 1);
    params.set("ended_before", String(dayStart(end)));
  }
  return params;
}

const updateHistoryReset = bindFilterReset(document.querySelector("#history-clear-filters"), () => {
  const named = document.querySelector("#history-clear-filters").hasAttribute("data-has-set");
  sorting.reset();
  filtersForm.reset();
  if (named) {
    storeHistoryFilters();
    dateRange.setRange({ preset: "days30" });
  } else {
    applyHistoryFilters();
  }
});

function syncHistoryReset() {
  updateHistoryReset(sorting.modified || appliedFilters.size > 0 || [...new FormData(filtersForm).values()].some(Boolean));
}

function updateHistoryFilters(values) {
  appliedFilters = new URLSearchParams([...values].map(([name, value]) => [name, value.trim()])
    .filter(([, value]) => value));
  syncHistoryReset();
  for (const control of filtersForm.elements) {
    if (control.name) control.toggleAttribute("data-filter-active", appliedFilters.has(control.name));
  }
}

function storeHistoryFilters() {
  clearTimeout(historyFilterTimer);
  updateHistoryFilters(new FormData(filtersForm));
  saveFilter("history-filters", appliedFilters.toString());
}

function applyHistoryFilters() {
  storeHistoryFilters();
  void resetHistory(loadedSnapshot);
}

filtersForm.addEventListener("input", event => {
  syncHistoryReset();
  clearTimeout(historyFilterTimer);
  if (event.target instanceof HTMLSelectElement) {
    applyHistoryFilters();
  } else {
    historyFilterTimer = setTimeout(applyHistoryFilters, 250);
  }
});

filtersForm.addEventListener("submit", event => {
  event.preventDefault();
  applyHistoryFilters();
});

activeButton.addEventListener("click", () => {
  saveFilter("jobs-view", "");
  showHistory(false);
});
historyButton.addEventListener("click", () => {
  saveFilter("jobs-view", "history");
  showHistory(true);
});
limit.addEventListener("change", () => {
  saveFilter(limit.id, limit.value);
  void resetHistory(loadedSnapshot);
});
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
  if (targetPage === currentPage) return;
  const cursor = targetPage === totalPages - 1 && lastPageCursor ? lastPageCursor : pageCursors.get(targetPage);
  if (cursor) void load(targetPage, cursor, { seek: true });
  else void load(targetPage, loadedSnapshot);
}

pageInput.addEventListener("change", choosePage);
pageNumber.addEventListener("submit", event => {
  event.preventDefault();
  choosePage();
});
function renderArchiveStatus() {
  archiveFooter.hidden = !archiveStatus;
  if (!archiveStatus) return;
  const locale = document.documentElement.lang;
  const updatedAt = Date.parse(archiveStatus.updated_at);
  let label;
  if (archiveStatus.state === "ready") {
    archiveFooter.dataset.state = Number.isFinite(updatedAt) ? "ready" : "unknown";
    const time = Number.isFinite(updatedAt)
      ? dateFormat(locale, { dateStyle: "medium", timeStyle: "medium" }).format(updatedAt) : "—";
    label = t("historyArchiveReady", { time });
  } else {
    const failed = archiveStatus.state === "error";
    archiveFooter.dataset.state = failed ? "error" : "loading";
    const percent = new Intl.NumberFormat(locale, { style: "percent" }).format(archiveStatus.percent / 100);
    label = t(failed ? "historyArchiveError" : "historyArchiveImporting", { percent });
  }
  if (archiveStatusStale) {
    archiveFooter.dataset.state = "stale";
    label = t("queueResourceStale") + " · " + label;
  }
  archiveFooter.setAttribute("aria-label", label);
  updateArchiveTooltip();
}

async function refreshArchiveStatus() {
  if (archiveDisabled || archiveStatusPending) return;
  archiveStatusPending = true;
  try {
    const response = await fetch("/api/jobs/history/import", { signal: AbortSignal.timeout(10000) });
    if (response.ok) {
      const previous = archiveStatus;
      archiveStatus = await response.json();
      if (previous?.state === "importing" && archiveStatus.state === "ready") {
        yearsExpire = 0;
        if (!history.hidden) void loadYears();
      }
      archiveStatusStale = false;
      renderArchiveStatus();
    } else if (response.status === 404) {
      archiveDisabled = true;
      archiveStatus = undefined;
      renderArchiveStatus();
    } else {
      throw new Error("Cannot load archive status");
    }
  } catch {
    archiveStatusStale = true;
    renderArchiveStatus();
  } finally {
    archiveStatusPending = false;
  }
}

document.querySelector("#history-report").addEventListener("click", () => {
  openReport(dateRange, new FormData(filtersForm));
});

void refreshArchiveStatus();
setInterval(() => {
  if (!document.hidden) void refreshArchiveStatus();
}, 5000);

document.addEventListener("languagechange", () => {
  render();
  renderArchiveStatus();
});

const storedRange = readFilter("history-date-range");
const savedRange = new URLSearchParams(storedRange);
const savedFrom = savedCalendarDate(savedRange.get("from"));
const savedTo = savedCalendarDate(savedRange.get("to"));
const initialRange = savedRange.has("preset")
  ? { preset: savedRange.get("preset") }
  : savedFrom && savedTo && savedFrom <= savedTo ? { from: savedFrom, to: savedTo }
  : storedRange === "all" ? {} : { preset: "days30" };
const dateRange = mountDateRangeCalendar(calendar, document.querySelector("#history-calendar-status"),
  "historyCalendarDates", range => {
    const saved = new URLSearchParams();
    if (range.preset) saved.set("preset", range.preset);
    else if (range.from && range.to) {
      saved.set("from", String(dateKey(range.from)));
      saved.set("to", String(dateKey(range.to)));
    }
    saveFilter("history-date-range", saved.toString() || "all");
    if (!history.hidden) void resetHistory(loadedSnapshot);
    else {
      // A set can be activated from another tab. Discard the old page before
      // showHistory loads the newly applied range and filters.
      request?.abort();
      countRequest?.abort();
      request = countRequest = page = undefined;
    }
  }, initialRange);

const picks = historyPickers(filtersForm, () => dateRange, applyHistoryFilters);
syncScope();
const savedFilters = new URLSearchParams(readFilter("history-filters"));
for (const control of filtersForm.elements) {
  if (control.name) control.value = savedFilters.get(control.name) ?? "";
}
picks.restore(savedFilters);
updateHistoryFilters(new FormData(filtersForm));
mountFilterSets("history", document.querySelector("#history-clear-filters"), {
  ...formFields(filtersForm),
  ...picks.fields,
  limit: field(limit, true),
  range: calendarField(dateRange, storeHistoryFilters),
});

activeButton.hidden = !allowed("jobs.read.own");
historyButton.hidden = !allowed("history.read.own");
if (!historyButton.hidden && (activeButton.hidden || readFilter("jobs-view") === "history")) showHistory(true);

export function showTodayHistory() {
  filtersForm.reset();
  setScope(false);
  loadedSnapshot = "";
  dateRange.setRange({ preset: "today" });
  document.querySelector('.cluster-nav [aria-controls="my-jobs-view"]').click();
  historyButton.click();
  historyButton.focus();
}

export function historyEndpoint(job, cursor) {
  const params = new URLSearchParams({ submission_time: job.submission_time, cursor });
  return `/api/jobs/history/${encodeURIComponent(job.id)}?${params}`;
}
