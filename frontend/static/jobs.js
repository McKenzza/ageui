import { complexLabel, knownComplex } from "./complex-help.js";
import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";
import { formatDuration } from "./duration.js";
import { t } from "./i18n.js";
import { dependencyFields, renderJobContext, renderDependencies } from "./job-detail-context.js";
import { jobDetailLabel } from "./job-detail-help.js";
import { summarizeWaiting } from "./job-waiting.js";
import { refreshInterval } from "./settings.js";

let allJobs = [];
let configuredQueues = [];
let queueCatalogLoaded = false;
let jobsLoaded = false;
let queueFromDetails;

const filter = document.querySelector("#status");
const queueFilter = document.querySelector("#queue-filter");
const nodeFilter = document.querySelector("#node-filter");
const body = document.querySelector("#jobs");
const count = document.querySelector("#count");
const empty = document.querySelector("#empty");

const jobDetails = document.querySelector("#job-details");
const jobDetailsFields = document.querySelector("#job-details-fields");
const jobDetailsStatus = document.querySelector("#job-details-status");
let jobDetailsTrigger;
let jobDetailsRegion;
let jobDetailsRequest;

export function historyRecordLabel(record) {
  return record.task_number > 0 ? t("historyArrayTask", { number: record.task_number }) : t("historyRunRecord");
}

const executionSection = document.querySelector("#job-executions");
const executionList = document.querySelector("#job-execution-list");

function renderExecutions(records) {
  dismissTooltipWithin(executionList);
  executionSection.hidden = records.length === 0;
  const items = document.createDocumentFragment();
  const format = new Intl.NumberFormat(document.documentElement.lang, { style: "unit", unit: "second", maximumFractionDigits: 2 });
  const timestamps = new Intl.DateTimeFormat(document.documentElement.lang, { dateStyle: "medium", timeStyle: "short" });
  for (const record of records) {
    const item = document.createElement("li");
    const title = document.createElement("h4");
    title.textContent = t("historyNumberedRecord", { task: historyRecordLabel(record), number: record.record_number });
    const details = document.createElement("dl");
    details.className = "job-details-fields";
    for (const [field, value] of [
      ["start_time", record.start_time > 0 && record.start_time < 253402300800 ? timestamps.format(record.start_time * 1000) : "—"],
      ["end_time", timestamps.format(record.end_time * 1000)],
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
    item.append(title, details);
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
  waiting.hidden = job.status !== "pending" || !fields;
  if (waiting.hidden) {
    waitingDetails.open = false;
    return;
  }
  const output = fields.filter(field => field.name === "scheduling info").map(field => field.value).join("\n").trim();
  const reasons = summarizeWaiting(output);
  const number = new Intl.NumberFormat(document.documentElement.lang);
  dismissTooltipWithin(waitingReasons);
  waitingReasons.replaceChildren(...reasons.map(({ key, count, environment, values }) => {
    const item = document.createElement("li");
    if (knownComplex(values?.resource)) {
      const marker = "\u0000";
      const [before, after] = t(key, { ...values, resource: marker }).split(marker);
      item.append(before, complexLabel(values.resource, values.resource), after ?? "");
    } else {
      item.textContent = t(key, values ?? { environment });
    }
    if (count) item.textContent += ` · ${t("jobWaitingQueueCount", { count: number.format(count) })}`;
    return item;
  }));
  waitingReasons.hidden = reasons.length === 0;
  const hasDependencies = renderDependencies(fields);
  waitingNote.hidden = reasons.length !== 0 || hasDependencies;
  waitingNote.textContent = t(output ? "jobWaitingUnclassified" : "jobWaitingNoInfo");
  waitingDetails.hidden = !output;
  waitingOutput.textContent = output;
}

function jobResourceValues(value) {
  const fragment = document.createDocumentFragment();
  let end = 0;
  for (const match of value.matchAll(/(?:^|[,\s])([\w.]+)(?==)/g)) {
    const [, name] = match;
    if (!knownComplex(name)) continue;
    const start = match.index + match[0].length - name.length;
    fragment.append(value.slice(end, start), complexLabel(name, name));
    end = start + name.length;
  }
  fragment.append(value.slice(end));
  return fragment;
}

function renderJobDetails(job, fields = [], fromHistory = false) {
  const { remaining, showSlots } = renderJobContext(job, fields, fromHistory);
  const values = [
    { name: "job_number", value: job.id },
    { name: "job_name", value: job.name },
    { name: "status", value: t(job.status) },
    { name: "qname", value: job.queue },
    { name: "hostname", value: job.node },
    ...(showSlots ? [{ name: "slots", value: fields.find(field => field.name === "slots")?.value ?? job.slots }] : []),
  ];
  for (const [name, value] of Object.entries({
    owner: currentUser.textContent,
    start_time: job.start_time,
    submission_time: job.submission_time,
  })) {
    if (value && !fields.some(field => field.name === name)) values.push({ name, value });
  }
  dismissTooltipWithin(jobDetailsFields);
  jobDetailsFields.replaceChildren(...values.concat(remaining.filter(field => field.name !== "slots" &&
    (job.status !== "pending" || (field.name !== "scheduling info" && !dependencyFields.has(field.name))))).flatMap(({ name, value }) => {
    const label = document.createElement("dt");
    label.append(jobDetailLabel(name));
    const description = document.createElement("dd");
    if (typeof value === "string" && value && (name === "hard resource_list" || name === "soft resource_list")) {
      description.append(jobResourceValues(value));
    } else {
      description.textContent = value === "" ? "—" : (value ?? "—");
    }
    return [label, description];
  }));
}

async function showJobDetails(job, trigger, endpoint) {
  jobDetailsRequest?.abort();
  const request = new AbortController();
  jobDetailsRequest = request;
  jobDetailsTrigger = trigger;
  jobDetailsRegion = trigger.closest(".table-wrap");

  renderJobDetails(job);
  renderWaiting(job);
  renderExecutions([]);
  jobDetailsStatus.textContent = t("jobDetailsLoading");
  jobDetails.showModal();

  try {
    const response = await fetch(endpoint, { signal: request.signal });
    if (request.signal.aborted || !jobDetails.open) return;
    if (response.status === 401) {
      location.replace("/login");
      return;
    }
    if (!response.ok) {
      jobDetailsStatus.textContent = t(response.status === 409 ? "historyChanged" : response.status === 404 ? "jobDetailsMissing" : "jobDetailsFailed");
      return;
    }
    const details = await response.json();
    if (request.signal.aborted || !jobDetails.open) return;
    if (Array.isArray(details)) {
      renderJobDetails(job, details);
      renderWaiting(job, details);
    } else {
      renderJobDetails(job, details.fields, true);
      renderExecutions(details.records);
    }
    jobDetailsStatus.textContent = "";
  } catch {
    if (!request.signal.aborted && jobDetails.open) {
      jobDetailsStatus.textContent = t("jobDetailsFailed");
    }
  }
}

jobDetails.addEventListener("close", () => {
  if (jobDetails.open) return;
  jobDetailsRequest?.abort();
  const target = jobDetailsTrigger?.isConnected ? jobDetailsTrigger : jobDetailsRegion;
  target?.focus();
});

export function jobDetailsButton(row, job, endpoint) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "job-details-trigger";
  button.setAttribute("aria-haspopup", "dialog");
  button.textContent = job.name || String(job.id);
  attachTooltip(button, { label: t("jobName"), content: button.textContent, onlyWhenClipped: true });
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

export function shortNode(node) {
  if (!node || node.includes(":") || /^\d{1,3}(?:\.\d{1,3}){3}$/.test(node)) return node;
  return node.split(".", 1)[0];
}

function updateJobDuration(value, now) {
  const started = Number(value.dataset.startedAt);
  const seconds = started > 0 ? now - started : NaN;
  const minute = String(Math.floor(seconds / 60));
  if (value.dataset.minute !== minute) {
    value.dataset.minute = minute;
    value.textContent = formatDuration(seconds);
  }
}

function jobRow(job) {
  const row = document.createElement("tr");
  row.setAttribute("role", "row");

  const badge = document.createElement("span");
  badge.classList.add("badge", job.status);
  badge.textContent = t(job.status);

  jobCell(row, "jobID", String(job.id));
  jobCell(row, "jobName", jobDetailsButton(row, job, `/api/jobs/${encodeURIComponent(job.id)}`));
  jobCell(row, "status", badge);
  jobCell(row, "queue", job.queue ?? "—");
  jobCell(row, "node", shortNode(job.node) || "—");
  jobCell(row, "slots", String(job.slots));
  const duration = document.createElement("span");
  if (job.started_at) duration.dataset.startedAt = job.started_at;
  updateJobDuration(duration, Date.now() / 1000);
  jobCell(row, "historyRuntime", duration);
  return row;
}

function updateFilter(select, values) {
  const selection = select.value;
  const compare = new Intl.Collator(document.documentElement.lang, { numeric: true }).compare;
  const options = [...new Set(values.filter(Boolean))].sort(compare).map(value => new Option(value, value));
  select.replaceChildren(select.options[0], ...options);
  select.value = options.some(option => option.value === selection) ? selection : "";
}

function updateFilters() {
  updateFilter(queueFilter, [queueFromDetails, ...configuredQueues, ...allJobs.map(job => job.queue)]);
  updateFilter(nodeFilter, allJobs.map(job => shortNode(job.node)));
}

function render() {
  const jobs = allJobs.filter(job =>
    (filter.value === "all" || job.status === filter.value) &&
    (!queueFilter.value || job.queue === queueFilter.value) &&
    (!nodeFilter.value || shortNode(job.node) === nodeFilter.value)
  );
  dismissTooltipWithin(body);
  body.replaceChildren(...jobs.map(jobRow));
  count.value = t("count", { shown: jobs.length, total: allJobs.length });
  empty.hidden = jobs.length > 0;
}

export function countOwnQueueJobs(name) {
  if (!jobsLoaded) return undefined;
  return new Set(allJobs.filter(job => job.queue === name).map(job => job.id)).size;
}

export function showOwnQueueJobs(name) {
  queueFromDetails = name;
  updateFilters();
  filter.value = "all";
  nodeFilter.value = "";
  queueFilter.value = name;
  const tab = document.querySelector('.cluster-nav [aria-controls="my-jobs-view"]');
  tab.click();
  document.querySelector("#show-active-jobs").click();
  render();
  (document.querySelector("#jobs-screen").hidden ? tab : queueFilter).focus();
}

queueFilter.addEventListener("change", () => { queueFromDetails = undefined; });
for (const control of [filter, queueFilter, nodeFilter]) control.addEventListener("change", render);

const error = document.querySelector("#request-error");
let errorKey = "";

function showError(key) {
  errorKey = key;
  error.textContent = t(key);
}

document.addEventListener("languagechange", () => {
  updateFilters();
  render();
  showError(errorKey);
  renderRefreshStatus();
});

const refreshButton = document.querySelector("#refresh-jobs");
const lastRefresh = document.querySelector("#last-refresh");
const lastRefreshTime = document.querySelector("#last-refresh-time");
const countdown = document.querySelector("#refresh-countdown");
const currentUser = document.querySelector("#current-user");
const buildLabel = document.querySelector("#build-id");
let nextRefresh = 0;
let scheduledRefresh;
let snapshotUpdatedAt;
let historyRefresh;
let statusTimer;
let timer;
let refreshing = false;
let manualCooldown = false;
let signedOut = false;

const updateRefreshTooltip = attachTooltip(refreshButton, {
  label: () => refreshButton.getAttribute("aria-label"),
  content: () => refreshButton.getAttribute("aria-description"),
});
const updateLastRefreshTooltip = attachTooltip(lastRefresh, {
  label: () => t(historyRefresh ? "historyTitle" : "activeJobs"),
  content: () => lastRefresh.getAttribute("aria-label"),
});

function renderRefreshStatus() {
  if (!historyRefresh) {
    const now = Date.now() / 1000;
    for (const value of body.querySelectorAll("[data-started-at]")) updateJobDuration(value, now);
  }
  const language = document.documentElement.lang;
  const updatedAt = historyRefresh ? historyRefresh.updatedAt : snapshotUpdatedAt;
  const lastUpdateLabel = historyRefresh ? "lastHistoryUpdate" : "lastJobsUpdate";
  const refreshLabel = historyRefresh ? "refreshHistory" : "refreshNow";
  refreshButton.setAttribute("aria-label", t(refreshLabel));
  if (updatedAt !== undefined) {
    const age = Math.max(0, Math.floor((Date.now() - updatedAt) / 1000));
    const [value, unit] = age < 3600 ? [Math.floor(age / 60), "minute"] :
      age < 86400 ? [Math.floor(age / 3600), "hour"] : [Math.floor(age / 86400), "day"];
    const relative = age < 10 ? t("refreshJustNow") :
      age < 60 ? t("refreshLessThanMinute") : new Intl.RelativeTimeFormat(language).format(-value, unit);
    lastRefreshTime.textContent = relative;
    lastRefreshTime.dateTime = new Date(updatedAt).toISOString();
    lastRefresh.setAttribute("aria-label", t(lastUpdateLabel, {
      time: new Intl.DateTimeFormat(language, { dateStyle: "medium", timeStyle: "medium" }).format(updatedAt),
    }));
  } else {
    lastRefreshTime.textContent = "—";
    lastRefreshTime.removeAttribute("datetime");
    lastRefresh.setAttribute("aria-label", t(lastUpdateLabel, { time: "—" }));
  }
  countdown.hidden = Boolean(historyRefresh) && !historyRefresh.loading;
  let refreshDescription = "";
  if (historyRefresh) {
    countdown.textContent = historyRefresh.loading ? "…" : "";
    if (historyRefresh.loading) refreshDescription = t("historyLoading");
  } else if (refreshing) {
    countdown.textContent = "…";
    refreshDescription = t("jobsRefreshing");
  } else if (scheduledRefresh !== undefined) {
    const seconds = Math.max(0, Math.ceil((scheduledRefresh - performance.now()) / 1000));
    const remaining = new Intl.NumberFormat(language, { style: "unit", unit: "second", unitDisplay: "narrow" }).format(seconds);
    countdown.textContent = remaining;
    refreshDescription = t("nextJobsUpdate", { time: remaining });
  } else {
    countdown.textContent = "—";
  }
  if (refreshDescription) refreshButton.setAttribute("aria-description", refreshDescription);
  else refreshButton.removeAttribute("aria-description");
  updateRefreshTooltip();
  updateLastRefreshTooltip();
}

function scheduleRefresh(spread = 0) {
  clearTimeout(timer);
  scheduledRefresh = undefined;
  if (!document.hidden && !refreshing && !signedOut) {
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
  refreshButton.disabled = signedOut || (historyRefresh ? historyRefresh.loading : refreshing || manualCooldown);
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
    updateFilters();
    render();
  } catch {
    // The filter can still use queues from the user's jobs.
  }
}

async function refreshJobs(manual = false) {
  if (document.hidden || refreshing || signedOut) return;
  clearTimeout(timer);
  refreshing = true;
  updateRefreshButton();
  renderRefreshStatus();
  try {
    const response = await fetch(manual ? "/api/jobs/refresh" : "/api/jobs", {
      method: manual ? "POST" : "GET",
      signal: AbortSignal.timeout(manual ? 18000 : 15000),
    });
    if (response.status === 401) {
      signedOut = true;
      location.replace("/login");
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
    allJobs = await response.json();
    jobsLoaded = true;
    updateFilters();
    const username = response.headers.get("X-AgeUI-Username");
    if (username) {
      currentUser.textContent = decodeURIComponent(username);
      document.querySelector("#settings").hidden = false;
    }
    buildLabel.textContent = response.headers.get("X-AgeUI-Build") ?? "—";
    render();
    const stale = response.headers.get("X-AgeUI-Jobs-Stale") === "true";
    const updatedAt = Date.parse(response.headers.get("X-AgeUI-Jobs-Updated-At"));
    if (Number.isFinite(updatedAt)) snapshotUpdatedAt = updatedAt;
    showError(stale ? "jobsStale" : "");
    document.querySelector("#jobs-screen").hidden = false;
    document.dispatchEvent(new Event("jobsupdated"));
    if (!queueCatalogLoaded) void loadQueueCatalog();
  } catch {
    showError("loadFailed");
  } finally {
    refreshing = false;
    updateRefreshButton();
    resetRefreshInterval();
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

document.querySelector("#open-logout").addEventListener("click", () => {
  logoutError.hidden = true;
  logoutDialog.showModal();
});
cancelLogout.addEventListener("click", () => logoutDialog.close());
logoutDialog.addEventListener("cancel", event => {
  if (confirmLogout.disabled) event.preventDefault();
});

logoutForm.addEventListener("submit", async event => {
  event.preventDefault();
  if (!logoutDialog.open || confirmLogout.disabled) return;
  confirmLogout.disabled = true;
  cancelLogout.disabled = true;
  logoutError.hidden = true;

  try {
    const response = await fetch(logoutForm.action, { method: "POST", signal: AbortSignal.timeout(15000) });
    if (!response.ok) throw new Error("Cannot log out");
    signedOut = true;
    clearTimeout(timer);
    updateRefreshClock();
    location.replace("/login");
  } catch {
    logoutError.hidden = false;
  } finally {
    confirmLogout.disabled = false;
    cancelLogout.disabled = false;
  }
});

updateRefreshClock();
refreshJobs();

window.addEventListener("pageshow", event => {
  if (event.persisted) location.reload();
});
