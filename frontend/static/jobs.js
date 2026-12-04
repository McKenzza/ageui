import { t } from "./i18n.js";

let allJobs = [];

const filter = document.querySelector("#status");
const body = document.querySelector("#jobs");
const count = document.querySelector("#count");
const empty = document.querySelector("#empty");

function jobRow(job) {
  const row = document.createElement("tr");

  row.insertCell().textContent = job.id;
  row.insertCell().textContent = job.name;

  const badge = document.createElement("span");
  badge.classList.add("badge", job.status);
  badge.textContent = t(job.status);
  row.insertCell().append(badge);

  row.insertCell().textContent = job.queue ?? "—";
  row.insertCell().textContent = job.slots;
  return row;
}

function render() {
  const jobs = allJobs.filter(job => filter.value === "all" || job.status === filter.value);
  body.replaceChildren(...jobs.map(jobRow));
  count.value = t("count", { shown: jobs.length, total: allJobs.length });
  empty.hidden = jobs.length > 0;
}

filter.addEventListener("change", render);

const error = document.querySelector("#request-error");
let errorKey = "";

function showError(key) {
  errorKey = key;
  error.textContent = t(key);
}

document.addEventListener("languagechange", () => {
  render();
  showError(errorKey);
});

const minRefreshDelay = 45000;
let lastRefresh = -Infinity;
let timer;
let refreshing = false;
let signedOut = false;

function scheduleRefresh(delay) {
  clearTimeout(timer);
  if (!document.hidden && !refreshing && !signedOut) {
    timer = setTimeout(refreshJobs, Math.max(delay, minRefreshDelay - (performance.now() - lastRefresh)));
  }
}

async function refreshJobs() {
  if (document.hidden || refreshing || signedOut) return;
  refreshing = true;
  lastRefresh = performance.now();
  try {
    const response = await fetch("/api/jobs", { signal: AbortSignal.timeout(15000) });
    if (response.status === 401) {
      signedOut = true;
      location.replace("/login");
      return;
    }
    if (!response.ok) throw new Error("Cannot load jobs");
    allJobs = await response.json();
    render();
    showError(response.headers.get("X-AgeUI-Jobs-Stale") === "true" ? "jobsStale" : "");
    document.querySelector("#jobs-screen").hidden = false;
  } catch {
    showError("loadFailed");
  } finally {
    refreshing = false;
    scheduleRefresh(minRefreshDelay + Math.random() * 30000);
  }
}

document.addEventListener("visibilitychange", () => {
  scheduleRefresh(1000 + Math.random() * 4000);
});

document.querySelector("#logout").addEventListener("submit", async event => {
  event.preventDefault();
  try {
    const response = await fetch("/api/logout", { method: "POST" });
    if (!response.ok) throw new Error("Cannot log out");
    signedOut = true;
    clearTimeout(timer);
    location.replace("/login");
  } catch {
    showError("logoutFailed");
  }
});

refreshJobs();

window.addEventListener("pageshow", event => {
  if (event.persisted) location.reload();
});
