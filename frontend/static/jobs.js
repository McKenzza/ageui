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

async function loadJobs() {
  const response = await fetch("/api/jobs");
  if (response.status === 401) {
    location.replace("/login");
    return;
  }
  if (!response.ok) throw new Error("Cannot load jobs");
  allJobs = await response.json();
  render();
  document.querySelector("#jobs-screen").hidden = false;
}

document.querySelector("#logout").addEventListener("submit", async event => {
  event.preventDefault();
  try {
    const response = await fetch("/api/logout", { method: "POST" });
    if (!response.ok) throw new Error("Cannot log out");
    location.replace("/login");
  } catch {
    showError("logoutFailed");
  }
});

loadJobs().catch(() => {
  showError("loadFailed");
});

window.addEventListener("pageshow", event => {
  if (event.persisted) location.reload();
});
