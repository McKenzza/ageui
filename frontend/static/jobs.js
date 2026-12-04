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

const refreshButton = document.querySelector("#refresh-jobs");
const intervalSelect = document.querySelector("#refresh-interval");
const currentUser = document.querySelector("#current-user");
const buildLabel = document.querySelector("#build-id");
const intervalKey = "ageui.refreshInterval";
let nextRefresh = 0;
let timer;
let refreshing = false;
let manualCooldown = false;
let signedOut = false;

try {
  const saved = localStorage.getItem(intervalKey);
  if (Array.from(intervalSelect.options).some(option => option.value === saved)) {
    intervalSelect.value = saved;
  }
} catch {
  // The interval can still be changed for the current page.
}

function scheduleRefresh(spread = 0) {
  clearTimeout(timer);
  if (!document.hidden && !refreshing && !signedOut) {
    timer = setTimeout(refreshJobs, Math.max(spread, nextRefresh - performance.now()));
  }
}

function resetRefreshInterval() {
  nextRefresh = performance.now() + Number(intervalSelect.value) * 1000 + (Math.random() - .5) * 30000;
  scheduleRefresh();
}

function updateRefreshButton() {
  refreshButton.disabled = refreshing || manualCooldown;
}

async function refreshJobs(manual = false) {
  if (document.hidden || refreshing || signedOut) return;
  clearTimeout(timer);
  refreshing = true;
  updateRefreshButton();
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
    if (!response.ok) throw new Error("Cannot load jobs");
    allJobs = await response.json();
    const username = response.headers.get("X-AgeUI-Username");
    if (username) {
      currentUser.textContent = decodeURIComponent(username);
      currentUser.hidden = false;
    }
    buildLabel.textContent = response.headers.get("X-AgeUI-Build") ?? "—";
    render();
    showError(response.headers.get("X-AgeUI-Jobs-Stale") === "true" ? "jobsStale" : "");
    document.querySelector("#jobs-screen").hidden = false;
  } catch {
    showError("loadFailed");
  } finally {
    refreshing = false;
    updateRefreshButton();
    resetRefreshInterval();
  }
}

intervalSelect.addEventListener("change", () => {
  try {
    localStorage.setItem(intervalKey, intervalSelect.value);
  } catch {
    // The current selection still applies.
  }
  resetRefreshInterval();
});

refreshButton.addEventListener("click", () => {
  if (refreshing || manualCooldown || signedOut) return;
  manualCooldown = true;
  setTimeout(() => {
    manualCooldown = false;
    updateRefreshButton();
  }, 10000);
  refreshJobs(true);
});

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
