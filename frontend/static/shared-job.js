import { shortNode } from "./host-name.js";
import { t } from "./i18n.js";
import { formatDuration } from "./duration.js";
import { formatJobTimestamp } from "./job-timestamp.js";
import { renderWaitingReasons } from "./job-waiting.js";
import { shareToken } from "./job-share-link.js";

const status = document.querySelector("#shared-job-status");
const card = document.querySelector("#shared-job-card");
const fields = document.querySelector("#shared-job-fields");
const name = document.querySelector("#shared-job-name");
const refresh = document.querySelector("#shared-job-refresh");
const waiting = document.querySelector("#shared-job-waiting");
const waitingReasons = document.querySelector("#shared-job-waiting-reasons");
const waitingNote = document.querySelector("#shared-job-waiting-note");
const recordNote = document.querySelector(".job-share-record-note");
let job;
let deadline;
let request;
let statusKey = "";

function clusterDetailsLink(kind, name) {
  if (!name || name === "NONE" || name === "-") return undefined;
  const link = document.createElement("a");
  link.href = `/?${new URLSearchParams({ [kind]: name })}`;
  link.target = "_blank";
  link.rel = "noopener";
  link.className = "job-details-trigger";
  link.textContent = kind === "node" ? shortNode(name) : name;
  return link;
}

function render() {
  status.textContent = t(statusKey);
  card.hidden = !job;
  waiting.hidden = !["pending", "held"].includes(job?.status);
  renderWaitingReasons(waitingReasons, job?.waiting_reasons);
  waitingNote.hidden = !waitingReasons.hidden;
  if (!job) {
    name.textContent = "";
    fields.replaceChildren();
    return;
  }

  name.textContent = job.name || String(job.id);
  recordNote.hidden = job.status !== "completed";
  const values = [
    ["jobID", job.id],
    ["jobFieldOwner", job.owner],
    ["jobFieldSubmitCommand", job.submit_cmd],
    ["status", t(job.status === "completed" ? "jobShareCompleted" : job.status)],
    ["queue", clusterDetailsLink("queue", job.queue)],
    ["node", clusterDetailsLink("node", job.node)],
    ["slots", job.slots],
    ["jobFieldSubmitted", formatJobTimestamp(job.submission_time)],
    ["jobFieldStart", formatJobTimestamp(job.start_time)],
  ];
  if (job.status === "completed") {
    values.push(
      ["historyFinished", formatJobTimestamp(job.end_time)],
      ["historyRuntime", formatDuration(job.runtime_seconds)],
      ["historyExit", job.exit_status],
      ["historyFailedCode", job.failed],
    );
  } else if (job.start_time > 0) {
    values.push(["historyRuntime", formatDuration(Math.max(0, Date.now() / 1000 - job.start_time))]);
  }
  fields.replaceChildren(...values.flatMap(([label, value]) => {
    const term = document.createElement("dt");
    term.textContent = t(label);
    const description = document.createElement("dd");
    description.append(value == null || value === "" ? "—" : value);
    return [term, description];
  }));
}

async function load() {
  request?.abort();
  clearTimeout(deadline);
  job = undefined;
  const token = shareToken();
  if (!token) {
    statusKey = "jobShareMissing";
    render();
    return;
  }
  const controller = new AbortController();
  request = controller;
  statusKey = "jobDetailsLoading";
  render();
  try {
    const response = await fetch("/api/job-shares/resolve", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ token }),
      signal: controller.signal,
    });
    if (controller.signal.aborted) return;
    if (response.status === 401) {
      location.replace(`/login#${token}`);
      return;
    }
    if (!response.ok) {
      statusKey = response.status === 403 ? "accessDenied" : response.status === 404 ? "jobShareMissing" : "jobShareFailed";
    } else {
      const result = await response.json();
      if (controller.signal.aborted) return;
      job = result.job;
      statusKey = result.using_saved_data ? "jobShareSaved" : "";
      const serverTime = Date.parse(response.headers.get("Date"));
      const remaining = result.expires_at * 1000 - (Number.isFinite(serverTime) ? serverTime : Date.now());
      if (remaining > 0) {
        deadline = setTimeout(load, Math.min(remaining, 24 * 60 * 60 * 1000));
      } else {
        job = undefined;
        statusKey = "jobShareMissing";
      }
    }
  } catch {
    if (controller.signal.aborted) return;
    statusKey = "jobShareFailed";
  }
  render();
}

refresh.addEventListener("click", load);
window.addEventListener("hashchange", load);
window.addEventListener("pageshow", event => { if (event.persisted) load(); });
document.addEventListener("languagechange", render);
load();
