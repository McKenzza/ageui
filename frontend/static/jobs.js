import { can, allowed, checkPermissions, refreshPermissions } from "./permissions.js";
import { loadJobWatch, resetJobWatch, refreshRowWatches } from "./job-watch.js";
import { jobSort, sortActiveJobs } from "./job-sort.js";
import { watchAuthStatus } from "./auth-status.js";
import { localDestination, loginPath } from "./job-share-link.js";
import { dismissOnBackdrop } from "./dialog-backdrop.js";
import { rememberView } from "./recent-views.js";
import { mountFilterSets, selection } from "./filter-sets.js";
import { dateFormat, profile, timeZone } from "./time-zone.js";
import { executionDownload } from "./execution-report.js";
import { shortNode } from "./host-name.js";
import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";
import { activeDurationStart, formatDuration } from "./duration.js";
import { t } from "./i18n.js";
import { renderJobContext, renderDependencies } from "./job-detail-context.js";
import { renderJobBinding, resetJobBinding } from "./job-binding.js";
import { formatJobTimestamp } from "./job-timestamp.js";
import { jobDetailLabel } from "./job-detail-help.js";
import { renderWaitingReasons } from "./job-waiting.js";
import { refreshInterval } from "./settings.js";
import { clearFilterState, readFilter, saveFilter, readSelection, saveSelection } from "./filter-state.js";
import { bindFilterReset, bindFilterSearch, createFilterPicker } from "./filter-picker.js";
import { createJobBatch } from "./job-batch.js";
import { createJobActions } from "./job-actions.js";
import { clearShareLinks, setShareTarget } from "./job-share-controls.js";

watchAuthStatus({ timeZone });

// Overview, queue shortcuts, notifications and search always use the owner's jobs.
export let allJobs = [];
let clusterRows;
const scopeControl = document.querySelector("#job-scope");
const scopeButtons = scopeControl.querySelectorAll("button");
scopeControl.hidden = !allowed("jobs.read.all");
let requestCluster = !scopeControl.hidden && readFilter("jobs-scope") === "all";

function useOwnJobs() {
  if (clusterRows) activePage = 1;
  requestCluster = false;
  clusterRows = undefined;
  saveFilter("jobs-scope", "");
}

for (const button of scopeButtons) {
  button.addEventListener("click", () => {
    if (button.dataset.jobScope === "own") {
      useOwnJobs();
      render();
    } else if (!requestCluster && !scopeControl.hidden) {
      requestCluster = true;
      void refreshJobs();
    }
  });
}
export let clusterActiveJobs;
let configuredQueues = [];
let queueCatalogLoaded = false;
export let jobsLoaded = false;
const statusOverview = document.querySelector("#job-status-overview");
const statusButtons = [...statusOverview.querySelectorAll("[data-job-status]")];
const selectedStatuses = readSelection("job-status");
const ownerControl = document.querySelector("#job-owner-filter");
const ownerFilter = createFilterPicker(ownerControl, restartList, {
  allLabel: "allOwners", selectedLabel: "ownersSelectedCount", numeric: true, searchable: true, storageName: "job-owner",
});
const queueControl = document.querySelector("#queue-filter");
const queueFilter = createFilterPicker(queueControl, restartList, { numeric: true, searchable: true, storageName: "job-queue" });
const nodeFilter = createFilterPicker(document.querySelector("#node-filter"), restartList, {
  allLabel: "allNodes", selectedLabel: "jobNodesSelectedCount", numeric: true,
  searchable: true, storageName: "job-node",
});
const jobSearch = document.querySelector("#job-name-search");
const setJobSearch = bindFilterSearch(jobSearch, restartList);
const slotsFilter = createFilterPicker(document.querySelector("#job-slots-filter"), restartList, {
  allLabel: "allSlots", selectedLabel: "jobSlotCountsSelected", numeric: true,
  storageName: "job-slots-filter",
});
const updateJobReset = bindFilterReset(document.querySelector("#reset-job-filters"), () => {
  sorting.reset();
  if (clusterRows) ownerFilter.reset();
  clearJobFilters();
  queueFilter.reset();
  restartList();
});
const body = document.querySelector("#jobs");
const sorting = jobSort(body, restartList);
const count = document.querySelector("#count");
const empty = document.querySelector("#empty");
const jobBatch = createJobBatch(refreshAfterJobAction);
const jobActions = createJobActions(refreshAfterJobAction, openPriority);

const jobDetails = document.querySelector("#job-details");
const jobDetailsStatus = document.querySelector("#job-details-status");
let jobDetailsTrigger;
let jobDetailsRegion;
let jobDetailsRequest;

export function historyRecordLabel(record) {
  return record.task_number > 0 ? t("historyArrayTask", { number: record.task_number }) : t("historyRunRecord");
}

const jobReport = document.querySelector("#job-report");
const executionSection = document.querySelector("#job-executions");
const executionList = document.querySelector("#job-execution-list");
const executionStatus = document.querySelector("#job-executions-status");

async function fetchJobDetails(endpoint, signal, status, dialog = jobDetails) {
  const response = await fetch(endpoint, { signal });
  if (signal.aborted || !dialog.open) return;
  if (response.status === 401) {
    location.replace(loginPath());
    return;
  }
  if (!response.ok) {
    status.textContent = t(response.status === 403 ? "accessDenied" : response.status === 409 ? "historyChanged" : response.status === 404 ? "jobDetailsMissing" : "jobDetailsFailed");
    return;
  }
  const data = await response.json();
  if (signal.aborted || !dialog.open) return;
  return { data, sharing: response.headers.get("X-AgeUI-Job-Sharing") === "true" };
}

function enableExecutionList(endpoint, signal, job) {
  const url = new URL(endpoint, location.href);
  url.searchParams.set("records", "1");
  executionSection.hidden = false;
  executionSection.parentElement.hidden = false;
  let loading = false;
  async function load() {
    if (!executionSection.open || loading) return;
    loading = true;
    executionStatus.textContent = t("jobDetailsLoading");
    executionStatus.hidden = false;
    try {
      const result = await fetchJobDetails(url, signal, executionStatus);
      if (!result || signal.aborted) return;
      renderExecutions(result.data.records, job, signal);
      executionSection.removeEventListener("toggle", load);
    } catch {
      if (!signal.aborted && jobDetails.open) executionStatus.textContent = t("jobDetailsFailed");
    } finally {
      loading = false;
    }
  }
  executionSection.addEventListener("toggle", load, { signal });
}

function renderExecutions(records, job, signal) {
  executionStatus.hidden = true;
  dismissTooltipWithin(executionList);
  executionSection.hidden = records.length === 0;
  if (records.length) executionSection.parentElement.hidden = false;
  const items = document.createDocumentFragment();
  const format = new Intl.NumberFormat(document.documentElement.lang, { style: "unit", unit: "second", maximumFractionDigits: 2 });
  for (const record of records) {
    const item = document.createElement("li");
    const title = document.createElement("h4");
    title.textContent = t("historyNumberedRecord", { task: historyRecordLabel(record), number: record.record_number });
    const details = document.createElement("dl");
    details.className = "job-details-fields";
    for (const [field, value] of [
      ["start_time", formatJobTimestamp(record.start_time) || "—"],
      ["end_time", formatJobTimestamp(record.end_time) || "—"],
      ["runtime_seconds", record.runtime_seconds == null ? "—" : format.format(record.runtime_seconds)],
      ["exit_status", record.exit_status],
      ["failed", record.failed],
    ]) {
      const term = document.createElement("dt");
      term.append(jobDetailLabel(field));
      const description = document.createElement("dd");
      description.textContent = value;
      details.append(term, description);
    }
    item.append(title, details, executionDownload(job, record, signal));
    items.append(item);
  }
  executionList.replaceChildren(items);
}

const waiting = document.querySelector("#job-waiting");
const waitingReasons = document.querySelector("#job-waiting-reasons");
const waitingNote = document.querySelector("#job-waiting-note");
const waitingDetails = document.querySelector("#job-waiting-details");
const waitingOutput = document.querySelector("#job-waiting-output");

function renderWaiting(job, fields) {
  waiting.hidden = !fields || !["pending", "held"].includes(job.status);
  if (waiting.hidden) {
    waitingDetails.open = false;
    return;
  }
  const output = fields.filter(field => field.name === "scheduling info").map(field => field.value).join("\n").trim();
  const reasons = fields.find(field => field.waiting_reasons)?.waiting_reasons ?? [];
  renderWaitingReasons(waitingReasons, reasons);
  const hasDependencies = renderDependencies(fields);
  waitingNote.hidden = reasons.length !== 0 || hasDependencies;
  waitingNote.textContent = t(output ? "jobWaitingUnclassified" : "jobWaitingNoInfo");
  waitingDetails.hidden = !output;
  waitingOutput.textContent = output;
}

const priorityForm = document.querySelector("#job-priority");
document.addEventListener("permissionschange", () => {
  if (!priorityForm.hidden && !can("jobs.manage.all")) jobDetails.close();
});

async function openPriority(job, trigger, preview) {
  if (!can("jobs.manage.all")) return;
  const { signal } = openJobCard(job, trigger);
  const input = priorityForm.querySelector("input");
  const button = priorityForm.querySelector("button");
  priorityForm.hidden = false;
  input.value = "";
  input.disabled = button.disabled = true;
  try {
    const body = new URLSearchParams({action:"job-priority", id:job.id, name:job.name, owner:job.owner, submission_time:job.submission_time});
    const response = await fetch("/api/admin/actions/preview", {method:"POST", body, signal:AbortSignal.any([signal, AbortSignal.timeout(23000)])});
    if (signal.aborted) return;
    if (response.status === 401) return location.replace("/login");
    if (!response.ok) {
      jobDetailsStatus.textContent = t(response.status === 403 ? "accessDenied" : response.status === 409 ? "jobActionChanged" : "jobDetailsFailed", {id:job.id});
      return;
    }
    const { priority } = await response.json();
    if (signal.aborted || !jobDetails.open) return;
    if (!Number.isInteger(priority) || priority < -1023 || priority > 1024) throw new Error();
    jobDetailsStatus.textContent = "";
    input.value = priority;
    input.disabled = false;
    input.oninput = () => { button.disabled = !input.validity.valid || input.valueAsNumber === priority; };
    priorityForm.onsubmit = event => {
      event.preventDefault();
      if (!button.disabled && !signal.aborted) preview(priority, input.valueAsNumber);
    };
    input.focus();
    input.select();
  } catch {
    if (!signal.aborted) jobDetailsStatus.textContent = t("jobDetailsFailed");
  }
}

function openJobCard(job, trigger) {
  priorityForm.hidden = true;
  jobDetailsRequest?.abort();
  resetJobTools();
  resetJobBinding();
  const request = new AbortController();
  jobDetailsRequest = request;
  jobDetailsTrigger = trigger;
  jobDetailsRegion = trigger.closest(".table-wrap");

  for (const section of jobDetails.querySelectorAll("details")) {
    section.open = section.hasAttribute("data-open-by-default");
  }
  jobReport.replaceChildren();
  renderJobContext(job, [], job.owner || currentUser.textContent);
  renderWaiting(job);
  renderExecutions([]);
  jobDetailsStatus.textContent = t("jobDetailsLoading");
  jobDetails.showModal();
  return request;
}

export async function showJobDetails(job, trigger, endpoint) {
  const request = openJobCard(job, trigger);

  try {
    const result = await fetchJobDetails(endpoint, request.signal, jobDetailsStatus);
    if (!result || request.signal.aborted) return;
    const details = result.data;
    if (job.status === "historyLastRecord") {
      rememberView("history", job, new URL(endpoint, location.href).searchParams.get("cursor") ?? "");
    } else {
      rememberView("jobs", job);
    }
    renderJobContext(job, details, currentUser.textContent);
    if (job.status === "historyLastRecord") {
      enableExecutionList(endpoint, request.signal, job);
      const cpu = details.find(field => field.name === "cpu")?.value;
      jobReport.replaceChildren(executionDownload(job, {
        ...job, accounting: details, cpu_seconds: cpu ? Number(cpu) : null,
      }, request.signal));
    } else {
      if (allowed("jobs.watch.own")) void loadJobWatch(job, details, request.signal);
      renderWaiting(job, details);
      if (allowed("nodes.read") && (job.status === "running" || job.status === "suspended")) renderJobBinding(details, job.node);
    }
    if (result.sharing && allowed("jobs.share.own")) {
      const submitted = details.find(field => field.name === "submission_time")?.value ?? job.submission_time;
      if (submitted) setShareTarget({ id: job.id, submission_time: String(submitted) });
    }
    jobDetailsStatus.textContent = "";
  } catch {
    if (!request.signal.aborted && jobDetails.open) {
      jobDetailsStatus.textContent = t("jobDetailsFailed");
    }
  }
}

dismissOnBackdrop(jobDetails);
jobDetails.addEventListener("close", () => {
  if (jobDetails.open) return;
  jobDetailsRequest?.abort();
  if (!shortcutRequest) resetJobTools();
  resetJobBinding();
  const target = jobDetailsTrigger?.isConnected ? jobDetailsTrigger : jobDetailsRegion;
  priorityForm.hidden = true;
  jobDetailsRequest = undefined;
  jobDetailsTrigger = undefined;
  jobDetailsRegion = undefined;
  jobReport.replaceChildren();
  renderExecutions([]);
  if (!shortcutRequest) target?.focus({ preventScroll: true });
});

export function setJobName(element, job) {
  element.classList.add("job-name");
  element.textContent = job.name || String(job.id);
  attachTooltip(element, { label: t("jobName"), content: element.textContent, onlyWhenClipped: true });
  return element;
}

export function jobDetailsButton(row, job, endpoint) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "job-details-trigger";
  button.setAttribute("aria-haspopup", "dialog");
  setJobName(button, job);
  row.classList.add("job-details-row");
  row.addEventListener("click", () => showJobDetails(job, button, endpoint));
  return button;
}

export function jobCell(row, field, value) {
  const cell = row.insertCell();
  cell.setAttribute("role", "cell");
  cell.classList.add(`job-cell-${field}`);

  const label = document.createElement("span");
  label.className = "job-cell-label";
  label.setAttribute("aria-hidden", "true");
  label.textContent = t(field);

  const content = document.createElement("span");
  content.className = "job-cell-value";
  content.append(value);
  cell.append(label, content);
}

function updateJobDuration(value, now) {
  const started = Number(value.dataset.durationSince);
  const seconds = started > 0 ? now - started : NaN;
  const minute = String(Math.floor(seconds / 60));
  if (value.dataset.minute !== minute) {
    value.dataset.minute = minute;
    value.textContent = formatDuration(seconds);
  }
}

const watchDialog = document.querySelector("#job-watch-dialog");
const shareDialog = document.querySelector("#job-share");
dismissOnBackdrop(watchDialog);
dismissOnBackdrop(shareDialog);

let shortcutRequest;

function resetJobTools() {
  shortcutRequest?.abort();
  shortcutRequest = undefined;
  setShareTarget();
  resetJobWatch();
}

async function openJobShortcut(job, button, watch) {
  const dialog = watch ? watchDialog : shareDialog;
  const name = dialog.querySelector(".job-shortcut-name");
  const status = dialog.querySelector(".job-shortcut-status");
  resetJobTools();
  shortcutRequest = new AbortController();
  const { signal } = shortcutRequest;
  name.textContent = ["#" + job.id, job.name].filter(Boolean).join(" · ");
  status.textContent = t("jobDetailsLoading");
  button.focus({ preventScroll: true });
  dialog.showModal();
  signal.addEventListener("abort", () => {
    name.textContent = status.textContent = "";
  }, { once: true });
  dialog.addEventListener("close", () => {
    if (!dialog.open) resetJobTools();
  }, { signal });

  try {
    const result = await fetchJobDetails("/api/jobs/" + encodeURIComponent(job.id), signal, status, dialog);
    if (!result || signal.aborted) return;
    if (watch) {
      const loaded = await loadJobWatch(job, result.data, signal, dialog);
      if (!signal.aborted) status.textContent = loaded ? "" : t("inboxUnavailable");
    } else {
      const submitted = result.data.find(field => field.name === "submission_time")?.value ?? job.submission_time;
      if (!result.sharing || !submitted) {
        status.textContent = t("jobShareFailed");
        return;
      }
      status.textContent = "";
      setShareTarget({ id: job.id, submission_time: String(submitted) }, true);
    }
  } catch {
    if (!signal.aborted) status.textContent = t("jobDetailsFailed");
  }
}

function jobShortcut(job, kind) {
  const watch = kind === "watch";
  const button = document.createElement("button");
  button.type = "button";
  button.className = "icon-button job-row-" + kind;
  button.setAttribute("aria-haspopup", "dialog");
  button.setAttribute("aria-label", t(watch ? "watchTitle" : "jobShare") + " · #" + job.id);
  const source = document.querySelector("#job-" + kind + "-trigger");
  for (const icon of source.children) button.append(icon.cloneNode(true));
  if (watch) {
    button.dataset.watchId = job.id;
    button.dataset.submitted = job.submitted_at || "";
    button.dataset.active = "false";
  }
  attachTooltip(button);
  button.onclick = event => {
    event.stopPropagation();
    void openJobShortcut(job, button, watch);
  };
  return button;
}

function jobRow(job) {
  const row = document.createElement("tr");
  row.setAttribute("role", "row");

  const statuses = [job.status];
  if (job.on_hold && job.status !== "held") statuses.push("held");
  const badges = document.createElement("span");
  badges.className = "job-status-badges";
  for (const status of statuses) {
    const badge = document.createElement("span");
    badge.classList.add("badge", status);
    badge.textContent = t(status);
    badges.append(badge);
  }

  jobCell(row, "jobID", job.tasks ? job.id + "." + job.tasks : String(job.id));
  const own = !clusterRows || job.owner === currentUser.textContent;
  jobCell(row, "jobName", own ? jobDetailsButton(row, job, `/api/jobs/${encodeURIComponent(job.id)}`) : setJobName(document.createElement("span"), job));
  if (clusterRows) jobCell(row, "jobFieldOwner", job.owner);
  jobCell(row, "status", badges);
  jobCell(row, "queue", job.queue ?? "—");
  jobCell(row, "node", shortNode(job.node) || "—");
  jobCell(row, "slots", String(job.slots));
  const duration = document.createElement("span");
  const since = activeDurationStart(job);
  if (since > 0) duration.dataset.durationSince = since;
  updateJobDuration(duration, Date.now() / 1000);
  if (job.status === "pending" && since > 0) {
    const wait = document.createElement("span");
    wait.className = "job-wait-time";
    const clock = document.createElement("span");
    clock.className = "semantic-icon icon-clock";
    clock.setAttribute("role", "img");
    clock.setAttribute("aria-label", t("jobWaitTime"));
    wait.append(clock, duration);
    attachTooltip(wait, { label: t("jobWaitTime") });
    jobCell(row, "historyRuntime", wait);
  } else {
    jobCell(row, "historyRuntime", duration);
  }
  let actions = (own ? allowed("jobs.manage.own") : can("jobs.manage.all")) ? jobActions(job, own) : "";
  if (!own && actions) jobBatch.addCheckbox(actions, job);
  if (own && profile?.persistent && !job.deleting) {
    const shortcuts = [];
    if (!job.tasks && allowed("jobs.watch.own")) shortcuts.push(jobShortcut(job, "watch"));
    if (allowed("jobs.share.own")) shortcuts.push(jobShortcut(job, "share"));
    if (shortcuts.length) {
      if (!actions) {
        actions = document.createElement("div");
        actions.className = "job-actions";
      }
      actions.prepend(...shortcuts);
    }
  }
  jobCell(row, "jobActions", actions);
  return row;
}

// Reuse the history controls and translations, with independent IDs and state.
const pager = document.querySelector("#job-history .history-controls").cloneNode(true);
pager.id = "jobs-controls";
for (const element of pager.querySelectorAll("[id]")) {
  element.id = element.id.replace("history-", "jobs-");
}
pager.querySelector("label").htmlFor = "jobs-limit";
document.querySelector("#jobs-screen").append(pager);
const pageSize = pager.querySelector("select");
const pageInput = pager.querySelector("input");
const pageForm = pager.querySelector("form");
pageForm.hidden = false;
const savedSize = readFilter("jobs-limit");
if ([...pageSize.options].some(option => option.value === savedSize)) pageSize.value = savedSize;
let activePage = 1;
let filteredJobs = [];

function restartList() {
  activePage = 1;
  render();
}

function renderPage() {
  jobBatch.update(clusterRows ? filteredJobs : null);
  const size = Number(pageSize.value);
  const pages = Math.max(1, Math.ceil(filteredJobs.length / size));
  activePage = Math.min(activePage, pages);
  const start = (activePage - 1) * size;
  dismissTooltipWithin(body);
  const fragment = document.createDocumentFragment();
  for (const job of filteredJobs.slice(start, start + size)) fragment.append(jobRow(job));
  body.replaceChildren(fragment);
  void refreshRowWatches(body);

  const number = new Intl.NumberFormat(document.documentElement.lang);
  const total = number.format(pages);
  const [prefix, suffix] = t("historyPageNumber", { number: "\u0000", total }).split("\u0000");
  pager.querySelector("#jobs-page-prefix").textContent = prefix;
  pager.querySelector("#jobs-page-suffix").textContent = suffix;
  pageInput.setAttribute("aria-label", t("historyPageNumber", { number: number.format(activePage), total }));
  pageInput.max = String(pages);
  pageInput.style.setProperty("--page-digits", String(pages).length);
  pageInput.disabled = pages === 1;
  if (document.activeElement !== pageInput) pageInput.value = String(activePage);
  pager.querySelector("#jobs-first").disabled = pager.querySelector("#jobs-previous").disabled = activePage === 1;
  pager.querySelector("#jobs-last").disabled = pager.querySelector("#jobs-next").disabled = activePage === pages;
  pager.hidden = filteredJobs.length === 0;
}

function goToPage(target) {
  if (!Number.isInteger(target) || target < 1 || target > Number(pageInput.max)) target = activePage;
  pageInput.value = String(target);
  if (activePage === target) return;
  activePage = target;
  renderPage();
  const table = body.closest(".table-wrap");
  if (table.getBoundingClientRect().top < 0) table.scrollIntoView({ block: "start" });
}

pager.querySelector("#jobs-first").onclick = () => goToPage(1);
pager.querySelector("#jobs-previous").onclick = () => goToPage(activePage - 1);
pager.querySelector("#jobs-next").onclick = () => goToPage(activePage + 1);
pager.querySelector("#jobs-last").onclick = () => goToPage(Number(pageInput.max));
pageInput.addEventListener("change", () => goToPage(pageInput.valueAsNumber));
pageForm.addEventListener("submit", event => {
  event.preventDefault();
  goToPage(pageInput.valueAsNumber);
});
pageSize.addEventListener("change", () => {
  saveFilter("jobs-limit", pageSize.value);
  activePage = 1;
  renderPage();
});

function render() {
  const visibleJobs = clusterRows ?? allJobs;
  document.querySelector("#job-owner-column").hidden = !clusterRows;
  if (!clusterRows && !requestCluster && sorting.field === "owner") sorting.reset();
  else sorting.sync();
  for (const button of scopeButtons) {
    button.setAttribute("aria-pressed", String(button.dataset.jobScope === (clusterRows ? "all" : "own")));
  }
  if (clusterRows) ownerFilter.update(clusterRows.map(job => job.owner));
  else {
    ownerControl.open = false;
    ownerControl.hidden = true;
  }
  queueFilter.update([...configuredQueues, ...visibleJobs.map(job => job.queue)]);
  nodeFilter.update(visibleJobs.map(job => shortNode(job.node)));
  const language = document.documentElement.lang;
  slotsFilter.update(visibleJobs.map(job => String(job.slots)));

  const jobQuery = jobSearch.value.trim().toLowerCase();
  const matching = visibleJobs.filter(job =>
    (!clusterRows || !ownerFilter.selected.size || ownerFilter.selected.has(job.owner)) &&
    (!queueFilter.selected.size || queueFilter.selected.has(job.queue)) &&
    (!nodeFilter.selected.size || nodeFilter.selected.has(shortNode(job.node))) &&
    (!jobQuery || (job.tasks ? job.id + "." + job.tasks : String(job.id)).includes(jobQuery) || job.name?.toLowerCase().includes(jobQuery)) &&
    (!slotsFilter.selected.size || slotsFilter.selected.has(String(job.slots)))
  );
  const statusCounts = new Map();
  for (const { status } of matching) statusCounts.set(status, (statusCounts.get(status) ?? 0) + 1);
  const number = new Intl.NumberFormat(language);
  for (const button of statusButtons) {
    const status = button.dataset.jobStatus;
    button.setAttribute("aria-pressed", String(selectedStatuses.has(status)));
    button.querySelector("strong").textContent = number.format(statusCounts.get(status) ?? 0);
  }
  statusOverview.hidden = !jobsLoaded;
  updateJobReset(sorting.modified || (clusterRows && ownerFilter.selected.size > 0) || selectedStatuses.size > 0 || queueFilter.selected.size > 0 || nodeFilter.selected.size > 0 ||
    jobSearch.value !== "" || slotsFilter.selected.size > 0);

  filteredJobs = matching.filter(job =>
    !selectedStatuses.size || selectedStatuses.has(job.status)
  );
  sortActiveJobs(filteredJobs, sorting);
  count.value = t("count", { shown: filteredJobs.length, total: visibleJobs.length });
  empty.hidden = filteredJobs.length > 0;
  renderPage();
}

export function countOwnQueueJobs(name) {
  if (!jobsLoaded) return undefined;
  return new Set(allJobs.filter(job => job.queue === name).map(job => job.id)).size;
}

function clearJobFilters() {
  activePage = 1;
  selectedStatuses.clear();
  saveSelection("job-status", selectedStatuses);
  nodeFilter.reset();
  setJobSearch();
  slotsFilter.reset();
}

export function showClusterJobs() {
  openActiveJobs(true);
}

export function showUserJobs(name) {
  const own = name === profile.user;
  openActiveJobs(!own, own ? "" : name);
}

function openActiveJobs(cluster, owner = "") {
  if (cluster && scopeControl.hidden) return;
  if (!cluster) useOwnJobs();
  clearJobFilters();
  queueFilter.reset();
  ownerFilter.reset();
  if (owner) {
    ownerFilter.selected.add(owner);
    saveSelection("job-owner", ownerFilter.selected);
  }
  document.querySelector('.cluster-nav [aria-controls="my-jobs-view"]').click();
  document.querySelector("#show-active-jobs").click();
  render();
  if (cluster && !requestCluster) {
    requestCluster = true;
    if (!refreshing) void refreshJobs();
  }
}

export function showOwnStatus(status) {
  useOwnJobs();
  clearJobFilters();
  queueFilter.reset();
  selectedStatuses.add(status);
  saveSelection("job-status", selectedStatuses);
  document.querySelector('.cluster-nav [aria-controls="my-jobs-view"]').click();
  document.querySelector("#show-active-jobs").click();
  render();
  statusButtons.find(button => button.dataset.jobStatus === status)?.focus();
}

export function showOwnQueueJobs(name) {
  useOwnJobs();
  clearJobFilters();
  queueFilter.selected.clear();
  queueFilter.selected.add(name);
  saveSelection("job-queue", queueFilter.selected);
  const tab = document.querySelector('.cluster-nav [aria-controls="my-jobs-view"]');
  tab.click();
  document.querySelector("#show-active-jobs").click();
  render();
  (document.querySelector("#jobs-screen").hidden ? tab : queueControl.querySelector("summary")).focus();
}

for (const button of statusButtons) {
  button.addEventListener("click", () => {
    const status = button.dataset.jobStatus;
    if (!selectedStatuses.delete(status)) selectedStatuses.add(status);
    saveSelection("job-status", selectedStatuses);
    restartList();
  });
}

const error = document.querySelector("#request-error");
let errorKey = "";
export { errorKey as jobsError };

function showError(key) {
  errorKey = key;
  error.textContent = t(key);
}

document.addEventListener("languagechange", () => {
  render();
  showError(errorKey);
  renderRefreshStatus();
});

const refreshButton = document.querySelector("#refresh-jobs");
const lastRefresh = document.querySelector("#last-refresh");
let snapshotError = "";
const currentUser = document.querySelector("#current-user");
const buildLabel = document.querySelector("#build-id");
let nextRefresh = 0;
let scheduledRefresh;
let snapshotUpdatedAt;
let historyRefresh;
let statusTimer;
let timer;
let refreshing = false;
let jobsRefreshInFlight;
let manualCooldown = false;
let signedOut = false;

const updateRefreshTooltip = attachTooltip(refreshButton, {
  label: () => refreshButton.getAttribute("aria-label"),
  content: () => refreshButton.getAttribute("aria-description"),
});
const updateLastRefreshTooltip = attachTooltip(lastRefresh, {
  label: () => t(historyRefresh ? "historyTitle" : "activeJobs"),
  content: () => {
    const at = historyRefresh ? historyRefresh.updatedAt : snapshotUpdatedAt;
    const label = lastRefresh.getAttribute("aria-label");
    return at === undefined ? label : label + " · " + formatRefreshAge(at, document.documentElement.lang);
  },
});

export function formatRefreshAge(updatedAt, language) {
  const age = Math.max(0, Math.floor((Date.now() - updatedAt) / 1000));
  const [value, unit] = age < 3600 ? [Math.floor(age / 60), "minute"] :
    age < 86400 ? [Math.floor(age / 3600), "hour"] : [Math.floor(age / 86400), "day"];
  return age < 10 ? t("refreshJustNow") :
    age < 60 ? t("refreshLessThanMinute") : new Intl.RelativeTimeFormat(language).format(-value, unit);
}

function renderRefreshStatus() {
  if (!historyRefresh) {
    const now = Date.now() / 1000;
    for (const value of body.querySelectorAll("[data-duration-since]")) updateJobDuration(value, now);
  }
  const language = document.documentElement.lang;
  const updatedAt = historyRefresh ? historyRefresh.updatedAt : snapshotUpdatedAt;
  const lastUpdateLabel = historyRefresh ? "lastHistoryUpdate" : "lastJobsUpdate";
  const refreshLabel = historyRefresh ? "refreshHistory" : "refreshNow";
  refreshButton.setAttribute("aria-label", t(refreshLabel));
  const loading = historyRefresh ? historyRefresh.loading : refreshing;
  const error = historyRefresh ? historyRefresh.error : snapshotError;
  lastRefresh.dataset.state = loading ? "loading" : error === "jobsStale" ? "stale" :
    error ? "error" : updatedAt === undefined ? "unknown" : "ready";
  const time = updatedAt === undefined ? "—" :
    dateFormat(language, { dateStyle: "medium", timeStyle: "medium" }).format(updatedAt);
  const label = t(lastUpdateLabel, { time });
  const detail = loading ? t(historyRefresh ? "historyLoading" : "jobsRefreshing") : error ? t(error) : "";
  lastRefresh.setAttribute("aria-label", [detail, label].filter(Boolean).join(" "));
  let refreshDescription = "";
  if (loading) {
    refreshDescription = detail;
  } else if (!historyRefresh && scheduledRefresh !== undefined) {
    const seconds = Math.max(0, Math.ceil((scheduledRefresh - performance.now()) / 1000));
    const remaining = new Intl.NumberFormat(language, { style: "unit", unit: "second", unitDisplay: "narrow" }).format(seconds);
    refreshDescription = t("nextJobsUpdate", { time: remaining });
  }
  if (refreshDescription) refreshButton.setAttribute("aria-description", refreshDescription);
  else refreshButton.removeAttribute("aria-description");
  updateRefreshTooltip();
  updateLastRefreshTooltip();
}

function scheduleRefresh(spread = 0) {
  clearTimeout(timer);
  scheduledRefresh = undefined;
  if (allowed("jobs.read.own") && !document.hidden && !refreshing && !signedOut) {
    const now = performance.now();
    const delay = Math.max(spread, nextRefresh - now);
    scheduledRefresh = now + delay;
    timer = setTimeout(refreshJobs, delay);
  }
  renderRefreshStatus();
}

function updateRefreshClock() {
  clearInterval(statusTimer);
  if (!document.hidden && !signedOut) statusTimer = setInterval(renderRefreshStatus, 1000);
  renderRefreshStatus();
}

function resetRefreshInterval() {
  nextRefresh = performance.now() + refreshInterval() * 1000 + (Math.random() - .5) * 30000;
  scheduleRefresh();
}

function updateRefreshButton() {
  refreshButton.disabled = (!historyRefresh && !allowed("jobs.read.own")) || signedOut || (historyRefresh ? historyRefresh.loading : refreshing || manualCooldown);
}

export function setHistoryRefreshState(state) {
  historyRefresh = state;
  updateRefreshButton();
  renderRefreshStatus();
}

async function loadQueueCatalog() {
  queueCatalogLoaded = true;
  try {
    const response = await fetch("/api/queues", { signal: AbortSignal.timeout(10000) });
    if (!response.ok) return;
    configuredQueues = await response.json();
    render();
  } catch {
    // The filter can still use queues from the user's jobs.
  }
}

export function refreshJobs(manual = false) {
  if (!allowed("jobs.read.own")) return;
  if ((!manual && document.hidden) || refreshing || signedOut) return;
  jobsRefreshInFlight = loadJobs(manual);
  return jobsRefreshInFlight;
}

async function refreshAfterJobAction() {
  await jobsRefreshInFlight;
  await (refreshJobs(true) ?? jobsRefreshInFlight);
}

async function openNotificationJob() {
  const params = new URLSearchParams(localDestination(location.search));
  if (!params.has("job")) return;
  const id = Number(params.get("job"));
  const submitted = Number(params.get("submitted"));
  const url = new URL(location.href);
  for (const key of ["job", "submitted", "completed"]) url.searchParams.delete(key);
  history.replaceState(history.state, "", url);
  const trigger = document.querySelector("#open-settings");
  const active = allJobs.find(job => job.id === id && job.submitted_at === submitted);
  if (active && !params.has("completed")) {
    return showJobDetails(active, trigger, "/api/jobs/" + id);
  }
  if (!allowed("search.read") || !allowed("history.read.own")) {
    document.querySelector("#access-denied").hidden = false;
    return;
  }
  try {
    const response = await fetch("/api/search?scope=history&limit=20&q=" + id, { signal: AbortSignal.timeout(12000) });
    if (!response.ok) throw new Error();
    const page = await response.json();
    const job = page.jobs.find(item => item.id === id && item.submission_time === submitted);
    if (!job) throw new Error();
    if (document.querySelector("dialog[open]")) return;
    const query = new URLSearchParams({ submission_time: submitted, cursor: page.snapshot_cursor || "" });
    await showJobDetails({ ...job, status: "historyLastRecord" }, trigger, "/api/jobs/history/" + id + "?" + query);
  } catch {
    showError("jobDetailsFailed");
  }
}

async function loadJobs(manual) {
  clearTimeout(timer);
  refreshing = true;
  let clusterRequest = requestCluster;
  scopeButtons[1].disabled = true;
  updateRefreshButton();
  renderRefreshStatus();
  try {
    const path = manual ? "/api/jobs/refresh" : "/api/jobs";
    let response = await fetch(path + (clusterRequest ? "?scope=all" : ""), {
      method: manual ? "POST" : "GET",
      signal: AbortSignal.timeout(manual ? 18000 : 15000),
    });
    checkPermissions(response);
    if (clusterRequest && response.status === 403) {
      useOwnJobs();
      scopeControl.hidden = true;
      clusterRequest = false;
      render();
      response = await fetch("/api/jobs", { signal: AbortSignal.timeout(15000) });
    }
    if (response.status === 401) {
      clearShareLinks();
      signedOut = true;
      location.replace(loginPath());
      return;
    }
    if (!response.ok) {
      if (document.querySelector("#jobs-screen").hidden &&
          (response.status === 403 || response.status === 429 || response.status >= 500)) {
        location.replace(`/errors/${response.status}`);
        return;
      }
      throw new Error("Cannot load jobs");
    }
    const rows = await response.json();
    const total = response.headers.get("X-AgeUI-Cluster-Active-Jobs");
    clusterActiveJobs = /^\d+$/.test(total) ? Number(total) : undefined;
    const initialLoad = !jobsLoaded;
    jobsLoaded = true;
    const username = response.headers.get("X-AgeUI-Username");
    if (username) {
      currentUser.textContent = decodeURIComponent(username);
      document.querySelector("#open-settings").hidden = false;
    }
    allJobs = clusterRequest ? rows.filter(job => job.owner === currentUser.textContent) : rows;
    if (clusterRequest && requestCluster) {
      if (!clusterRows) activePage = 1;
      clusterRows = rows;
      saveFilter("jobs-scope", "all");
    }
    buildLabel.dataset.cluster = decodeURIComponent(response.headers.get("X-AgeUI-Cluster") ?? "");
    buildLabel.textContent = response.headers.get("X-AgeUI-Build") ?? "—";
    render();
    const stale = response.headers.get("X-AgeUI-Jobs-Stale") === "true";
    const updatedAt = Date.parse(response.headers.get("X-AgeUI-Jobs-Updated-At"));
    if (Number.isFinite(updatedAt)) snapshotUpdatedAt = updatedAt;
    snapshotError = stale ? "jobsStale" : "";
    showError(snapshotError);
    document.querySelector("#jobs-screen").hidden = false;
    document.dispatchEvent(new Event("jobsupdated"));
    if (initialLoad) void openNotificationJob();
    if (allowed("queues.read") && !queueCatalogLoaded) void loadQueueCatalog();
  } catch {
    if (!clusterRows) requestCluster = false;
    snapshotError = "loadFailed";
    showError(snapshotError);
    document.dispatchEvent(new Event("jobsupdated"));
  } finally {
    refreshing = false;
    scopeButtons[1].disabled = false;
    updateRefreshButton();
    resetRefreshInterval();
    // The overview shortcut can be used while a personal refresh is in flight.
    if (!clusterRequest && requestCluster && !signedOut) void refreshJobs();
  }
}

document.addEventListener("refreshintervalchange", resetRefreshInterval);

refreshButton.addEventListener("click", () => {
  if (refreshButton.disabled) return;
  if (historyRefresh) {
    void historyRefresh.reload();
    return;
  }
  manualCooldown = true;
  setTimeout(() => {
    manualCooldown = false;
    updateRefreshButton();
  }, 10000);
  refreshJobs(true);
});

document.addEventListener("visibilitychange", () => {
  scheduleRefresh(1000 + Math.random() * 4000);
  updateRefreshClock();
});

const logoutDialog = document.querySelector("#logout-confirmation");
const logoutForm = document.querySelector("#logout");
const logoutError = document.querySelector("#logout-error");
const cancelLogout = document.querySelector("#cancel-logout");
const confirmLogout = document.querySelector("#confirm-logout");

const forget = document.querySelector("#forget-me");
const optionalLogout = profile?.authMethod === "oidc" && profile.logoutMode === "optional";
function renderAuthMethod() {
  const caption = document.querySelector("#profile-auth");
  const provider = profile?.authProvider || "SSO";
  caption.hidden = !profile?.authMethod;
  const method = profile?.authMethod === "ldap" ? "LDAP" : provider + " (OIDC)";
  caption.textContent = t("authVia", { method });
  document.querySelector("#forget-option").hidden = !optionalLogout;
  const details = document.querySelector("#forget-details");
  details.hidden = !optionalLogout && profile?.logoutMode !== "always";
  details.textContent = t(optionalLogout ? "forgetDetails" : "logoutAlways", { provider });
}
renderAuthMethod();
document.addEventListener("languagechange", renderAuthMethod);

document.querySelector("#open-logout").addEventListener("click", () => {
  forget.checked = false;
  if (profile?.authMethod === "ldap") {
    void signOut();
    return;
  }
  logoutError.hidden = true;
  logoutDialog.showModal();
});
cancelLogout.addEventListener("click", () => logoutDialog.close());
logoutDialog.addEventListener("cancel", event => {
  if (confirmLogout.disabled) event.preventDefault();
});

logoutForm.addEventListener("submit", event => {
  event.preventDefault();
  if (logoutDialog.open) void signOut();
});

async function signOut() {
  if (confirmLogout.disabled) return;
  forget.disabled = true;
  confirmLogout.disabled = true;
  cancelLogout.disabled = true;
  logoutError.hidden = true;

  try {
    const url = new URL(logoutForm.action);
    if (optionalLogout && forget.checked) url.searchParams.set("forget", "1");
    const response = await fetch(url.href, { method: "POST", signal: AbortSignal.timeout(15000) });
    if (!response.ok) throw new Error("Cannot log out");
    clearFilterState();
    signedOut = true;
    clearTimeout(timer);
    updateRefreshClock();
    const result = response.status === 200 ? await response.json().catch(() => null) : null;
    location.replace(result?.redirect?.startsWith("https://") ? result.redirect : "/login?logout=1");
  } catch {
    logoutError.hidden = false;
    if (!logoutDialog.open) logoutDialog.showModal();
  } finally {
    forget.disabled = false;
    confirmLogout.disabled = false;
    cancelLogout.disabled = false;
  }
}

mountFilterSets("jobs", document.querySelector("#reset-job-filters"), {
  search: { read: () => [jobSearch.value], write: ([value]) => setJobSearch(value) },
  status: selection("job-status", selectedStatuses),
  owner: selection("job-owner", ownerFilter.selected),
  queue: selection("job-queue", queueFilter.selected),
  node: selection("job-node", nodeFilter.selected),
  slots: selection("job-slots-filter", slotsFilter.selected),
}, restartList);

updateRefreshClock();
if (allowed("jobs.read.own")) refreshJobs();
else {
  currentUser.textContent = profile.user;
  document.querySelector("#open-settings").hidden = false;
  updateRefreshButton();
  void openNotificationJob();
  // No job responses to carry the revision hint in this mode.
  setInterval(() => { if (!document.hidden) void refreshPermissions(); }, 60000);
}

window.addEventListener("pageshow", event => {
  if (event.persisted) location.reload();
});
