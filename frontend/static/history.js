import { t } from "./i18n.js";
import { historyRecordLabel, jobCell, jobDetailsButton, setHistoryRefreshState, shortNode } from "./jobs.js";

const active = document.querySelector("#active-jobs-view");
const history = document.querySelector("#job-history");
const activeButton = document.querySelector("#show-active-jobs");
const historyButton = document.querySelector("#show-job-history");
const limit = document.querySelector("#history-limit");
const rows = document.querySelector("#history-rows");
const status = document.querySelector("#history-status");
const windowNote = document.querySelector("#history-window");
const previous = document.querySelector("#history-previous");
const next = document.querySelector("#history-next");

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
  next.disabled = Boolean(request) || !page?.next_cursor || Boolean(statusKey);
  updateFooter();
}

async function load(targetCursors, reset = false) {
  request?.abort();
  const controller = new AbortController();
  request = controller;
  if (reset) {
    cursors = [""];
    page = undefined;
  }
  statusKey = "historyLoading";
  render();

  const params = new URLSearchParams({ limit: limit.value });
  if (targetCursors.at(-1)) params.set("cursor", targetCursors.at(-1));
  try {
    const response = await fetch(`/api/jobs/history?${params}`, { signal: controller.signal });
    if (request !== controller) return;
    if (response.status === 401) {
      location.replace("/login");
      return;
    }
    if (!response.ok) {
      statusKey = response.status === 409 ? "historyChanged" : "historyError";
      return;
    }
    const result = await response.json();
    if (request !== controller) return;
    page = result;
    cursors = [result.snapshot_cursor, ...targetCursors.slice(1)];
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

activeButton.addEventListener("click", () => showHistory(false));
historyButton.addEventListener("click", () => showHistory(true));
limit.addEventListener("change", reloadHistory);
previous.addEventListener("click", () => load(cursors.slice(0, -1)));
next.addEventListener("click", () => load([...cursors, page.next_cursor]));
document.addEventListener("languagechange", render);
