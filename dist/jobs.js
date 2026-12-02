"use strict";

const statuses = {
  running: "Выполняется",
  pending: "Ожидает",
  error: "Ошибка",
};

const demoJobs = [
  { id: 1042, name: "mesh-solve", status: "running", queue: "compute.q", slots: 16 },
  { id: 1041, name: "sample-analysis", status: "running", queue: "compute.q", slots: 4 },
  { id: 1040, name: "daily-report", status: "pending", queue: null, slots: 1 },
  { id: 1039, name: "preprocess", status: "error", queue: null, slots: 2 },
];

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
  badge.textContent = statuses[job.status];
  row.insertCell().append(badge);

  row.insertCell().textContent = job.queue ?? "—";
  row.insertCell().textContent = job.slots;
  return row;
}

function render() {
  const jobs = demoJobs.filter(job => filter.value === "all" || job.status === filter.value);
  body.replaceChildren(...jobs.map(jobRow));
  count.value = `Показано: ${jobs.length} из ${demoJobs.length}`;
  empty.hidden = jobs.length > 0;
}

filter.addEventListener("change", render);
render();
