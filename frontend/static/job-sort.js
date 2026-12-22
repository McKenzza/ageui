import { activeDurationStart } from "./duration.js";
import { readFilter, saveFilter } from "./filter-state.js";
import { t } from "./i18n.js";
import { shortNode } from "./host-name.js";

const columns = {
  jobID: "id", jobName: "name", jobFieldOwner: "owner", status: "status",
  queue: "queue", node: "node", slots: "slots", historyRuntime: "runtime",
  historyFinished: "ended", historyLastRecord: "task", historyExit: "exit", historyFailedCode: "failed",
};

export function jobSort(body, onChange) {
  const table = body.closest("table");
  const storage = body.id + "-sort";
  const mobile = document.createElement("div");
  mobile.className = "job-sort-mobile";
  const select = document.createElement("select");
  const toggle = document.createElement("button");
  toggle.type = "button";
  mobile.append(select, toggle);
  table.closest(".table-wrap").before(mobile);
  const headers = new Map();
  for (const cell of table.tHead.rows[0].cells) {
    const label = cell.dataset.i18n;
    const field = columns[label];
    if (!field) continue;
    const button = document.createElement("button");
    button.type = "button";
    button.dataset.jobSort = field;
    button.dataset.i18n = label;
    button.textContent = t(label);
    delete cell.dataset.i18n;
    cell.replaceChildren(button);
    const option = new Option(t(label), field);
    option.dataset.i18n = label;
    select.add(option);
    headers.set(field, { cell, option });
    button.addEventListener("click", () => change(field));
  }
  const [saved, order] = readFilter(storage).split(":");
  let field = headers.has(saved) ? saved : "id";
  let asc = order === "asc";

  function change(next) {
    asc = next === field ? !asc : !["id", "ended", "runtime", "slots"].includes(next);
    field = next;
    saveFilter(storage, field + ":" + (asc ? "asc" : "desc"));
    sync();
    onChange();
  }

  function reset() {
    field = "id";
    asc = false;
    saveFilter(storage, "");
    sync();
  }

  function sync() {
    for (const [key, { cell, option }] of headers) {
      option.hidden = option.disabled = cell.hidden;
      if (key === field) cell.setAttribute("aria-sort", asc ? "ascending" : "descending");
      else cell.removeAttribute("aria-sort");
    }
    select.value = field;
    select.setAttribute("aria-label", t("queueSortBy"));
    toggle.textContent = asc ? "↑" : "↓";
    toggle.setAttribute("aria-label", t("queueSortOrder") + " · " + t(asc ? "queueSortAscending" : "queueSortDescending"));
  }

  select.addEventListener("change", () => change(select.value));
  toggle.addEventListener("click", () => change(field));
  document.addEventListener("languagechange", sync);
  sync();
  return {
    sync, reset,
    get field() { return field; },
    get order() { return asc ? "asc" : "desc"; },
    get modified() { return field !== "id" || asc; },
  };
}

export function sortActiveJobs(jobs, sort) {
  const direction = sort.order === "asc" ? 1 : -1;
  const collator = new Intl.Collator(document.documentElement.lang, { numeric: true, sensitivity: "base" });
  const value = job => {
    switch (sort.field) {
      case "runtime": {
        const since = activeDurationStart(job);
        return since > 0 ? -since : null;
      }
      case "status": return t(job.status);
      case "node": return shortNode(job.node);
      default: return job[sort.field];
    }
  };
  jobs.sort((a, b) => {
    const x = value(a), y = value(b);
    if (x == null || y == null) return Number(x == null) - Number(y == null) || b.id - a.id;
    const primary = typeof x === "number" ? x - y : collator.compare(x, y);
    return direction * (primary || a.id - b.id);
  });
}
