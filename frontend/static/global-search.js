import { allJobs, showJobDetails } from "./jobs.js";
import { historyEndpoint } from "./history.js";
import { searchCatalog, openCatalogResult } from "./cluster-views.js";
import { memoryBytes } from "./memory-size.js";
import { shortNode } from "./host-name.js";
import { dateFormat } from "./time-zone.js";
import { t } from "./i18n.js";

const trigger = document.querySelector("#open-search");
const dialog = document.querySelector("#global-search");
const input = document.querySelector("#search-query");
const scopes = document.querySelectorAll("#search-scopes button");
const results = document.querySelector("#search-results");
const status = document.querySelector("#search-status");
const range = document.querySelector("#search-range");
const labels = { jobs: "activeJobs", nodes: "nodesTab", queues: "queuesTab", history: "historyTitle" };
const icons = { jobs: "tasks", history: "archive", nodes: "server", queues: "list" };
const catalogs = new Map();
let scope, fullRange, timer, request, page, historyMessage, target;
let options = [];
let selected = -1;
let localLimit;

function openSearch() {
  if (dialog.open || document.querySelector("dialog[open]")) return;
  target = document.activeElement === document.body ? trigger : document.activeElement;
  document.querySelector("#settings").open = false;
  scope = "all";
  fullRange = false;
  input.value = "";
  dialog.showModal();
  input.focus();
  catalogs.clear();
  search();
  for (const kind of ["nodes", "queues"]) {
    void refreshCatalog(kind);
  }
}

async function refreshCatalog(kind) {
  try {
    catalogs.set(kind, await searchCatalog(kind));
  } catch {
    catalogs.set(kind, null);
  }
  if (dialog.open) render();
}

function cancelRequest() {
  clearTimeout(timer);
  request?.abort();
  request = undefined;
}

function search() {
  cancelRequest();
  page = undefined;
  historyMessage = "";
  localLimit = 20;
  selected = -1;
  results.scrollTop = 0;
  for (const button of scopes) button.setAttribute("aria-pressed", String(button.dataset.scope === scope));
  const q = input.value.trim();
  if (q && !/^0+$/.test(q) && (scope === "all" || scope === "history")) {
    historyMessage = "historyLoading";
    timer = setTimeout(() => loadHistory(q), 300);
  }
  render();
}

async function loadHistory(q, cursor) {
  const previousCount = cursor ? page.jobs.length : 0;
  const controller = new AbortController();
  request = controller;
  const params = new URLSearchParams({ q, scope: "history", limit: scope === "all" ? 5 : 20 });
  if (fullRange) params.set("range", "all");
  if (cursor) params.set("cursor", cursor);
  historyMessage = "historyLoading";
  render();
  try {
    const response = await fetch("/api/search?" + params, {
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(12000)]),
    });
    if (controller.signal.aborted) return;
    if (response.status === 401) return location.replace("/login");
    if (!response.ok) {
      historyMessage = response.status === 429 ? "historyRateLimited" :
        response.status === 504 ? "historyTimedOut" : "historyError";
      return;
    }
    const next = await response.json();
    if (controller.signal.aborted) return;
    if (cursor) next.jobs = page.jobs.concat(next.jobs);
    page = next;
    historyMessage = next.truncated ? "historyWindow" : "";
  } catch (error) {
    if (!controller.signal.aborted) historyMessage = error.name === "TimeoutError" ? "historyTimedOut" : "historyError";
  } finally {
    if (request === controller) {
      request = undefined;
      render();
      if (cursor && page.jobs.length > previousCount) select(previousCount, true);
    }
  }
}

function ranked(items, kind, query) {
  const buckets = [[], [], []];
  for (const item of items) {
    const fields = kind === "jobs" ? [String(item.id), item.name, item.queue, item.node]
      : kind === "nodes" ? [item.name, shortNode(item.name)] : [item.name];
    let best = 3;
    for (const field of fields) {
      const value = field?.toLowerCase();
      if (value === query) best = 0;
      else if (value?.startsWith(query)) best = Math.min(best, 1);
      else if (value?.includes(query)) best = Math.min(best, 2);
    }
    if (best < 3) buckets[best].push(item);
  }
  return buckets.flat();
}

function element(tag, text, className) {
  const node = document.createElement(tag);
  node.textContent = text;
  if (className) node.className = className;
  return node;
}

function option(group, key, run) {
  const row = element("div", "", "search-result");
  row.id = "search-result-" + options.length;
  row.setAttribute("role", "option");
  row.dataset.key = key;
  row.addEventListener("click", run);
  group.append(row);
  options.push(row);
  return row;
}

function select(index, scroll = false) {
  options[selected]?.setAttribute("aria-selected", "false");
  selected = index;
  const row = options[index];
  if (!row) {
    input.removeAttribute("aria-activedescendant");
    return;
  }
  row.setAttribute("aria-selected", "true");
  input.setAttribute("aria-activedescendant", row.id);
  if (scroll) row.scrollIntoView({ block: "nearest" });
}

function openResult(kind, item) {
  dialog.close();
  if (kind === "history") {
    showJobDetails({ ...item, status: "historyLastRecord" }, target, historyEndpoint(item, page.snapshot_cursor));
  } else if (kind === "jobs") {
    showJobDetails(item, target, "/api/jobs/" + encodeURIComponent(item.id));
  } else {
    openCatalogResult(kind, item, target);
  }
}

function changeScope(next) {
  scope = next;
  input.focus();
  search();
}

function render() {
  const q = input.value.trim().toLowerCase();
  const previous = options[selected]?.dataset.key;
  const scroll = results.scrollTop;
  options = [];
  results.replaceChildren();
  const messages = [];
  const limit = scope === "all" ? 5 : localLimit;
  const format = dateFormat(document.documentElement.lang, { dateStyle: "short", timeStyle: "short" });
  range.hidden = !q || /^\d+$/.test(q) || !["history", "all"].includes(scope);
  range.textContent = t("searchAllTime");
  range.setAttribute("aria-pressed", String(fullRange));
  for (const kind of Object.keys(labels)) {
    if (!q || (scope !== "all" && scope !== kind)) continue;
    const history = kind === "history";
    const source = kind === "jobs" ? allJobs : history ? page?.jobs : catalogs.get(kind);
    if (!source && !history) messages.push(t(labels[kind]) + " · " + t(source === null ? "catalogUnavailable" : "catalogLoading"));
    const matches = history ? source ?? [] : ranked(source ?? [], kind, q);
    if (!matches.length) continue;
    const group = element("div", "", "search-group");
    group.setAttribute("role", "group");
    group.setAttribute("aria-label", t(labels[kind]));
    const period = history && !range.hidden ? " · " + t(fullRange ? "searchAllTime" : "eventsLast30Days") : "";
    group.append(element("strong", t(labels[kind]) + period));
    const jobs = history || kind === "jobs";
    for (const item of history ? matches : matches.slice(0, limit)) {
      const key = kind + "/" + (jobs ? [item.id, item.submission_time, item.task_number].join("/") : item.name);
      const row = option(group, key, () => openResult(kind, item));
      const title = jobs ? [item.id, item.name].filter(Boolean).join(" · ") : kind === "nodes" ? shortNode(item.name) : item.name;
      let info;
      if (jobs) {
        info = [item.queue, shortNode(item.node), history ? format.format(item.end_time * 1000) : t(item.status),
          !history && item.slots ? t("slots") + " " + item.slots : ""].filter(Boolean).join(" · ");
      } else if (kind === "nodes") {
        const used = memoryBytes(item.memory_used);
        const total = memoryBytes(item.memory_total);
        info = [item.name !== title && item.name, item.cpu_percent != null && "CPU " + Math.round(item.cpu_percent) + "%",
          total > 0 && used != null && "RAM " + Math.round(100 * used / total) + "%"].filter(Boolean).join(" · ");
      } else if (item.slots) {
        info = t("slots") + " " + item.slots.used_slots + " / " + item.slots.total_slots;
      }
      const icon = element("span", "", "semantic-icon icon-" + icons[kind]);
      icon.setAttribute("aria-hidden", "true");
      const name = element("span", title);
      name.title = title;
      row.append(icon, name, element("small", info ?? ""));
    }
    if (history ? page.next_cursor && !request : matches.length > limit) {
      const more = option(group, kind + "/more", () => {
        if (scope === "all") changeScope(kind);
        else if (history) loadHistory(q, page.next_cursor);
        else { localLimit += 20; render(); select(limit, true); }
      });
      more.textContent = t("searchMore");
      more.classList.add("search-more");
    }
    results.append(group);
  }
  if (historyMessage) messages.push(t(historyMessage));
  if (!options.length && !messages.length && q && !range.hidden) {
    messages.push(t("searchEmpty") + " · " + t(fullRange ? "searchAllTime" : "eventsLast30Days"));
  }
  status.textContent = messages.join(" · ") || (!q ? t("searchHint") : !options.length ? t("searchEmpty") : "");
  const index = options.findIndex(row => row.dataset.key === previous);
  select(options.length ? Math.max(0, index) : -1);
  results.scrollTop = scroll;
}

trigger.addEventListener("click", openSearch);
if (/Mac|iPhone|iPad/.test(navigator.platform)) trigger.querySelector("kbd").textContent = "⌘ K";
document.addEventListener("keydown", event => {
  if ((event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey && event.code === "KeyK") {
    event.preventDefault();
    openSearch();
  }
});
document.addEventListener("jobsupdated", () => { if (dialog.open) render(); });
document.querySelector("#search-close").addEventListener("click", () => dialog.close());
dialog.addEventListener("close", () => {
  if (dialog.open) return;
  cancelRequest();
  page = undefined;
  options = [];
  results.replaceChildren();
  target = undefined;
});
input.addEventListener("input", () => { fullRange = false; search(); });
for (const button of scopes) button.addEventListener("click", () => changeScope(button.dataset.scope));
range.addEventListener("click", () => { fullRange = !fullRange; input.focus(); search(); });
input.addEventListener("keydown", event => {
  if (event.isComposing) return;
  if (event.key === "Escape") {
    event.preventDefault();
    dialog.close();
    return;
  }
  if (!options.length) return;
  if (event.key === "Enter") {
    event.preventDefault();
    options[selected]?.click();
  } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
    event.preventDefault();
    select((selected + (event.key === "ArrowDown" ? 1 : -1) + options.length) % options.length, true);
  }
});
