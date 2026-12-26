import { allowed, canView } from "./permissions.js";
import { attachTooltip } from "./tooltip.js";
import { dismissOnBackdrop } from "./dialog-backdrop.js";
import { copyText } from "./clipboard.js";
import { isFavorite } from "./favorites.js";
import { savedFilters } from "./filter-sets.js";
import { clearRecentViews, recentViews } from "./recent-views.js";
import { queueStatus } from "./node-cards.js";
import { jobsError, allJobs, showJobDetails } from "./jobs.js";
import { historyEndpoint } from "./history.js";
import { loadLimits, saveLimits, recentQueries, pinnedQueries, rememberQuery, isPinnedQuery, toggleQuery } from "./search-memory.js";
import { defaultLimits, jobProblems, problemResults, similarNames, completions, freeSlots, parseSearch, searchFields } from "./search-query.js";
import { loadEvents, eventLabel, openSearchEvent, searchEventRows } from "./events.js";
import { loadCatalog, searchNodeInfo, searchCatalog, openCatalogResult } from "./cluster-views.js";
import { memoryBytes } from "./memory-size.js";
import { shortNode } from "./host-name.js";
import { calendarDate, dateFormat, dayStart } from "./time-zone.js";
import { t } from "./i18n.js";

const trigger = document.querySelector("#open-search");
const dialog = document.querySelector("#global-search");
const input = document.querySelector("#search-query");
const scopes = document.querySelectorAll("#search-scopes button");
trigger.hidden = !allowed("search.read");
function searchable(kind) {
  if (kind === "jobs") return allowed("jobs.read.own");
  if (["nodes", "queues", "events", "reports", "history"].includes(kind)) return canView(kind);
  return true;
}
for (const button of scopes) button.hidden = !searchable(button.dataset.scope);
const results = document.querySelector("#search-results");
const status = document.querySelector("#search-status");
const range = document.querySelector("#search-range");
const clearRecent = document.querySelector("#search-clear-recent");
const shortcuts = { favorites: "searchFavorites", recent: "searchRecent", filters: "savedFilters" };
const labels = { jobs: "activeJobs", nodes: "nodesTab", queues: "queuesTab", history: "historyTitle" };
const icons = { jobs: "tasks", history: "archive", nodes: "server", queues: "list" };
const catalogs = new Map();
const tokens = document.querySelector("#search-tokens");
const suggestions = document.querySelector("#search-suggestions");
const pinQuery = document.querySelector("#search-pin");
const clearQueries = document.querySelector("#search-clear-queries");
const actions = document.querySelector("#search-actions");
const help = document.querySelector("#search-help");
for (const button of [pinQuery, actions, help, ...scopes]) {
  if (button === pinQuery || button.dataset.i18nAria) attachTooltip(button);
}
let selectedScope, query, nodeInfo, beforeHelp;
let scope, fullRange, timer, request, page, historyMessage, target;
let eventTimer, eventRequest, eventMessage, eventPage, eventCache;
let options = [];
let selected = -1;
let localLimit;
let moved = false;

function openSearch() {
  if (trigger.hidden || dialog.open || document.querySelector("dialog[open]")) return;
  target = document.activeElement === document.body ? trigger : document.activeElement;
  beforeHelp = undefined;
  selectedScope = "all";
  fullRange = false;
  input.value = "";
  dialog.showModal();
  input.focus();
  catalogs.clear();
  search();
  for (const kind of ["nodes", "queues"]) {
    if (searchable(kind)) void refreshCatalog(kind);
  }
}

async function refreshCatalog(kind) {
  try {
    catalogs.set(kind, await searchCatalog(kind));
  } catch {
    catalogs.set(kind, null);
  }
  if (dialog.open) {
    readQuery();
    render();
  }
}

function cancelRequest() {
  clearTimeout(eventTimer);
  eventRequest?.abort();
  eventRequest = undefined;
  clearTimeout(timer);
  request?.abort();
  request = undefined;
}

function readQuery() {
  nodeInfo = searchNodeInfo();
  query = parseSearch(input.value, selectedScope, nodeInfo.complexes, nodeInfo.stale);
  scope = query.scope;
}

function search() {
  readQuery();
  cancelRequest();
  page = undefined;
  historyMessage = "";
  localLimit = 20;
  selected = -1;
  moved = false;
  results.scrollTop = 0;
  for (const button of scopes) {
    button.setAttribute("aria-pressed", String(button.dataset.scope === scope));
  }
  const { q } = query;
  if (!query.invalid && q !== "?" && (q || Object.keys(query.history).length) &&
      !/^0+$/.test(q) && (scope === "all" || scope === "history")) {
    historyMessage = "historyLoading";
    timer = setTimeout(() => loadHistory(q), 300);
  }
  prepareEvents();
  render();
}

function prepareEvents() {
  eventPage = undefined;
  eventMessage = "";
  if (!searchable("events") || query.invalid || query.q === "?" || !(scope === "events" || (scope === "all" && query.q))) return;
  const start = calendarDate();
  const end = calendarDate();
  start.setDate(start.getDate() - Number(query.events.days ?? 7) + 1);
  end.setDate(end.getDate() + 1);
  const params = new URLSearchParams({ view: "search", from: Math.max(0, dayStart(start)), to: dayStart(end) });
  if (eventCache?.range === params.toString() && Date.now() - eventCache.time < 30000) {
    eventPage = eventCache;
    return;
  }
  eventMessage = "catalogLoading";
  eventTimer = setTimeout(() => loadEventPage(params), 150);
}

async function loadEventPage(params, cursor) {
  const controller = new AbortController();
  eventRequest = controller;
  eventMessage = "catalogLoading";
  const range = params.toString();
  if (cursor) params.set("cursor", cursor);
  render();
  try {
    const response = await fetch("/api/events?" + params, {
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
    });
    if (controller.signal.aborted) return;
    if (response.status === 401) return location.replace("/login");
    if (!response.ok) throw new Error();
    const next = await response.json();
    if (controller.signal.aborted) return;
    if (cursor) next.events = eventPage.events.concat(next.events);
    eventPage = eventCache = { ...next, range, time: cursor ? eventPage.time : Date.now() };
    eventMessage = "";
  } catch {
    if (!controller.signal.aborted) eventMessage = "eventsLoadFailed";
  } finally {
    if (eventRequest === controller) {
      eventRequest = undefined;
      render();
    }
  }
}

function renderEventResults(limit, format, messages) {
  if (eventMessage) messages.push(t("eventsTab") + " · " + t(eventMessage));
  if (!eventPage) return;
  const group = element("div", "", "search-group");
  group.setAttribute("role", "group");
  group.setAttribute("aria-label", t("eventsTab"));
  const days = new Intl.NumberFormat(document.documentElement.lang, { style: "unit", unit: "day" });
  group.append(element("strong", t("eventsTab") + " · " + days.format(Number(query.events.days ?? 7))));
  let count = 0;
  for (const item of searchEventRows(eventPage.events, query.events, query.q)) {
    if (++count > limit) continue;
    const row = option(group, "events/" + item.key, () => {
      saveSearch();
      dialog.close();
      openSearchEvent(item);
    });
    const { matched, target } = item;
    const [icon, description] = eventLabel(matched);
    const name = target.kind === "node" ? shortNode(target.name) : target.name;
    row.append(icon, element("span", name), element("small", format.format(new Date(matched.at)) + " · " + description));
    highlight(row);
  }
  group.firstChild.append(" · " + count + (eventPage.next_cursor ? "+" : ""));
  if (scope === "events" && eventPage.memory_only) messages.push(t("eventsMemory"));
  if (count > limit || (eventPage.next_cursor && !eventRequest)) {
    const more = option(group, "events/more", () => {
      if (scope === "all") return changeScope("events");
      localLimit += 20;
      if (count > limit) { render(); select(limit, true); }
      else loadEventPage(new URLSearchParams(eventPage.range), eventPage.next_cursor);
    });
    more.classList.add("search-more");
    more.textContent = t("searchMore");
  } else if (!count) {
    if (scope === "events" && !eventMessage) messages.push(t("searchEmpty"));
    return;
  }
  results.append(group);
}

async function loadHistory(q, cursor) {
  const previousCount = cursor ? page.jobs.length : 0;
  const controller = new AbortController();
  request = controller;
  const params = new URLSearchParams({ ...query.history, q, scope: "history", limit: scope === "all" ? 5 : 20 });
  if (fullRange && !query.history.days) params.set("range", "all");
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

function currentQuery() {
  const text = input.value.trim();
  if (!text || text === "?" || text === ">" || query.invalid) return;
  return { text, scope: query.fields.length || scope === "actions" ? "all" : selectedScope, allTime: !!fullRange };
}

function saveSearch() {
  const item = currentQuery();
  if (item) rememberQuery(item);
}

function showQueries() {
  const names = { ...labels, ...shortcuts, events: "eventsTab", all: "searchAll" };
  clearQueries.hidden = !recentQueries.length;
  for (const [label, items] of [["pinnedQueries", pinnedQueries], ["recentQueries", recentQueries.filter(item => !isPinnedQuery(item))]]) {
    if (!items.length) continue;
    const group = element("div", "", "search-group");
    group.setAttribute("role", "group");
    group.setAttribute("aria-label", t(label));
    group.append(element("strong", t(label) + " · " + items.length));
    for (const [index, item] of items.entries()) {
      if (!Object.hasOwn(names, item.scope)) continue;
      const row = option(group, label + "/" + index, () => {
        selectedScope = item.scope;
        setQuery(item.text, item.allTime);
      });
      const icon = element("span", "", "semantic-icon " + (label === "pinnedQueries" ? "icon-star" : "icon-clock"));
      icon.setAttribute("aria-hidden", "true");
      row.append(icon, element("span", item.text), element("small", t(names[item.scope]) + (item.allTime ? " · " + t("searchAllTime") : "")));
    }
    results.append(group);
  }
}

function highlight(row) {
  const term = query.q.trim();
  if (!term) return;
  const pattern = new RegExp("(" + term.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + ")", "gi");
  for (const node of row.querySelectorAll("span:nth-child(2), small")) {
    const parts = node.textContent.split(pattern);
    if (parts.length > 1) node.replaceChildren(...parts.map((part, i) => i % 2 ? element("mark", part) : part));
  }
}

function copyButton(value) {
  const button = queryButton("", async event => {
    event.stopPropagation();
    const copied = await copyText(button, value);
    if (copied === undefined) return;
    if (copied) {
      status.textContent = t("searchCopied") + " · " + value;
    } else {
      const field = element("input", "");
      field.readOnly = true;
      field.value = value;
      field.setAttribute("aria-label", t("searchManual"));
      status.replaceChildren(t("searchManual") + " ", field);
      field.focus();
      field.select();
    }
  });
  button.className = "search-copy";
  button.setAttribute("aria-label", t("searchCopy") + " · " + value);
  attachTooltip(button);
  button.append(element("span", "", "semantic-icon icon-copy"));
  return button;
}

function ranked(items, kind, query, allowSimilar = true) {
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
  const exact = buckets.flat();
  if (exact.length || !allowSimilar) return { items: exact };
  const similar = similarNames(items, query, item => {
    if (kind === "nodes") return [shortNode(item.name), item.name];
    if (kind === "jobs" && item.name && !query.includes(" ")) return [item.name, ...item.name.split(/\s+/)];
    return [item.name];
  }, kind === "nodes");
  return { items: similar, fuzzy: similar.length > 0 };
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
  if (scroll) {
    moved = true;
    row.scrollIntoView({ block: "nearest" });
  }
}

function openResult(kind, item, cursor) {
  saveSearch();
  dialog.close();
  if (kind === "history") {
    showJobDetails({ ...item, status: "historyLastRecord" }, target, historyEndpoint(item, cursor));
  } else if (kind === "jobs") {
    showJobDetails(item, target, "/api/jobs/" + encodeURIComponent(item.id));
  } else {
    openCatalogResult(kind, item, target);
  }
}

function changeScope(next) {
  if (input.value.trim() === "?") input.value = "";
  else if (scope === "actions") input.value = "";
  else if (query.fields.length && next !== scope) input.value = query.q;
  selectedScope = next;
  input.focus();
  search();
}

function pinned(kind, item) {
  return (kind === "nodes" || kind === "queues") && isFavorite(kind === "nodes" ? "node" : "queue", item.name);
}

function objectRow(group, kind, item, format, cursor, problem) {
  const history = kind === "history";
  const jobs = history || kind === "jobs";
  const key = kind + "/" + (jobs ? [item.id, item.submission_time, item.task_number].join("/") : item.name);
  const row = option(group, key, () => openResult(kind, item, cursor));
  const title = jobs ? [item.id, item.name].filter(Boolean).join(" · ") : kind === "nodes" ? shortNode(item.name) : item.name;
  let info;
  if (jobs) {
    info = [item.queue, shortNode(item.node), history ? format.format(item.end_time * 1000) : t(item.status),
      !history && item.slots ? t("slots") + " " + item.slots : ""].filter(Boolean).join(" · ");
  } else if (kind === "nodes") {
    const used = memoryBytes(item.memory_used);
    const total = memoryBytes(item.memory_total);
    const showFree = query.fields.some(field => field.key === "free" || field.token === "node:free");
    const free = showFree ? freeSlots(item, query.queue, nodeInfo.stale) : undefined;
    info = [free != null ? t("searchFree", { count: free }) : item.name !== title && item.name, item.cpu_percent != null && "CPU " + Math.round(item.cpu_percent) + "%",
      total > 0 && used != null && "RAM " + Math.round(100 * used / total) + "%"].filter(Boolean).join(" · ");
  } else if (item.slots) {
    info = t("slots") + " " + item.slots.used_slots + " / " + item.slots.total_slots;
  }
  const icon = element("span", "", "semantic-icon icon-" + (pinned(kind, item) ? "star" : icons[kind]));
  icon.setAttribute("aria-hidden", "true");
  if (problem) {
    icon.className = "event-indicator semantic-icon " + (problem.error ? "icon-times-circle" : "icon-exclamation-triangle");
    icon.dataset.level = problem.error ? "error" : "warning";
    info = problem.reason;
  }
  const name = element("span", title);
  attachTooltip(name, { label: title, onlyWhenClipped: true });
  row.classList.add("search-copyable");
  row.append(icon, name, element("small", info ?? ""), copyButton(jobs ? String(item.id) : item.name));
  highlight(row);
}

function renderShortcuts(q, format) {
  const home = !q && scope === "all";
  clearRecent.hidden = true;
  if (q && scope === "all") {
    // Matching objects already have their own groups. Show each object once.
    renderFilters(q);
    return;
  }
  if (home || scope === "favorites") {
    const favorites = [];
    for (const kind of ["nodes", "queues"]) {
      const items = (catalogs.get(kind) ?? []).filter(item => pinned(kind, item));
      for (const item of q ? ranked(items, kind, q).items : items) favorites.push({ kind, item });
    }
    shortcutGroup("favorites", favorites, (group, entry) => objectRow(group, entry.kind, entry.item, format));
  }
  if (home || scope === "recent") {
    const recent = recentViews(allJobs, catalogs);
    clearRecent.hidden = scope !== "recent" || !recent.length;
    const visible = recent.filter(({ kind, item }) => {
      if (home && pinned(kind, item)) return false;
      if (!q) return true;
      return ranked([item], kind === "history" ? "jobs" : kind, q, false).items.length;
    });
    shortcutGroup("recent", visible, (group, entry) => objectRow(group, entry.kind, entry.item, format, entry.cursor));
  }
  if (home || scope === "filters") renderFilters(q);
}

function shortcutGroup(kind, items, append, fuzzy = false) {
  if (!items.length) return;
  const group = element("div", "", "search-group");
  group.setAttribute("role", "group");
  group.setAttribute("aria-label", t(shortcuts[kind]));
  group.append(element("strong", t(shortcuts[kind]) + " · " + items.length + (fuzzy ? " · " + t("searchSimilar") : "")));
  const limit = scope === "all" ? 5 : items.length;
  for (const item of items.slice(0, limit)) append(group, item);
  if (items.length > limit) {
    const more = option(group, kind + "/more", () => changeScope(kind));
    more.textContent = t("searchMore");
    more.classList.add("search-more");
  }
  results.append(group);
}

function renderFilters(q) {
  const sets = savedFilters().filter(set => searchable(set.scope)).sort((a, b) => Number(!!b.isDefault) - Number(!!a.isDefault));
  const names = { ...labels, reports: "reportsTab", events: "eventsTab" };
  const match = q ? ranked(sets, "filters", q) : { items: sets };
  shortcutGroup("filters", match.items, (group, set) => {
    const row = option(group, "filters/" + set.scope + "/" + set.name, () => {
      saveSearch();
      dialog.close();
      set.activate();
    });
    const icon = element("span", "", "semantic-icon icon-bookmark");
    icon.setAttribute("aria-hidden", "true");
    row.append(icon, element("span", set.name), element("small", t(names[set.scope])));
    highlight(row);
  }, match.fuzzy);
}

function setQuery(text, allTime = false) {
  input.value = text;
  input.focus();
  input.setSelectionRange(text.length, text.length);
  fullRange = allTime;
  search();
}

function queryButton(text, action) {
  const button = element("button", text);
  button.type = "button";
  button.addEventListener("click", action);
  return button;
}

function refreshView() {
  const panel = document.querySelector(".cluster-view:not([hidden])");
  if (panel.id === "overview-view") return panel.querySelector("#overview-refresh").click();
  if (panel.dataset.catalog) return loadCatalog(panel);
  if (panel.id === "events-view") return loadEvents();
  if (panel.id === "reports-view") return panel.querySelector('[type="submit"]').click();
  document.querySelector("#refresh-jobs").click();
}

function resetView() {
  const panel = document.querySelector(".cluster-view:not([hidden])");
  const view = panel.id === "my-jobs-view"
    ? panel.querySelector("#active-jobs-view:not([hidden]), #job-history:not([hidden])")
    : panel;
  view.querySelector('.filter-set-actions .filter-reset, [type="reset"]').click();
}

function openTab(name) {
  const tab = document.querySelector('[aria-controls="' + name + '-view"]');
  tab.click();
  tab.focus();
}

const commands = [
  ["overview", "overviewTab", "overview", () => openTab("overview")],
  ["nodes", "nodesTab", "server", () => openTab("nodes")],
  ["events", "eventsTab", "clock", () => openTab("events")],
  ["reports", "reportsTab", "report", () => openTab("reports")],
  ["theme", "toggleTheme", "adjust", () => document.querySelector(".theme-toggle").click()],
  ["refresh", "refreshNow", "sync", refreshView],
  ["reset", "resetFilters", "eraser", resetView],
  ["settings", "settings", "user", () => document.querySelector("#open-settings").click()],
].filter(([name]) => searchable(name));

function renderActions() {
  const term = query.q.toLowerCase();
  const group = element("div", "", "search-group");
  group.setAttribute("role", "group");
  group.setAttribute("aria-label", t("searchActions"));
  group.append(element("strong", t("searchActions")));
  const available = document.querySelector("#overview-view").hidden ? commands : commands.filter(([name]) => name !== "reset");
  const direct = available.filter(([name, label]) => name.startsWith(term) || t(label).toLowerCase().includes(term));
  const matches = direct.length ? direct : similarNames(available, term, ([name, label]) => [name, t(label)]);
  group.firstChild.append(" · " + matches.length + (!direct.length && matches.length ? " · " + t("searchSimilar") : ""));
  for (const [name, label, icon, run] of matches) {
    const row = option(group, "actions/" + name, () => {
      saveSearch();
      dialog.close();
      run();
    });
    const symbol = element("span", "", "semantic-icon icon-" + icon);
    symbol.setAttribute("aria-hidden", "true");
    row.append(symbol, element("span", t(label)), element("small", ">" + name));
    highlight(row);
  }
  results.append(group);
}

function renderQuery() {
  tokens.replaceChildren();
  suggestions.replaceChildren();
  for (const field of query.fields) {
    const chip = queryButton(field.token + " ×", () => setQuery(query.tokens.filter((_, i) => i !== field.index).join(" ")));
    chip.classList.toggle("invalid", query.invalid === field);
    tokens.append(chip);
  }
  actions.setAttribute("aria-pressed", String(scope === "actions"));
  if (scope === "actions") return renderActions();
  const { complexes } = nodeInfo;
  if (input.value.trim() === "?") {
    const examples = [">", "problem:", "problem:cpu", "problem:ram", "problem:queue", "problem:jobs", "problem:waiting",
      "problem:swap", "problem:load", "problem:offline", "problem:slots", "problem:held", "problem:failed days:7",
      "node:node-c*", "node:node-c[01-10]", "cpu:70..90", "queue:all.q,gpu.q", "!status:running", "problem:cpu queue:all.q",
      "job: status:running slots:>=8", "history: result:error days:7",
      "node:down", "node: queue:all.q free:>=32 mem_free:>=256G cpu:<50", "queue:gpu", "filter:GPU", "event:active", "event:error node:c03 days:7", "event:slots queue:all.q", "event:load"];
    for (const example of examples) {
      const row = option(results, "example/" + example, () => setQuery(example));
      row.classList.add("search-example");
      row.textContent = example;
    }
    const fields = element("div", "", "search-fields");
    for (const name of searchFields(complexes)) fields.append(queryButton(name + ":", () => setQuery(name + ":")));
    results.append(fields);
    return;
  }
  const choices = completions(input.value, complexes, catalogs.get("nodes") ?? [], catalogs.get("queues") ?? []);
  for (const value of choices) {
    suggestions.append(queryButton(value, () => setQuery(input.value.replace(/[^\s]+$/, () => value))));
  }
}

const limitsPanel = document.querySelector("#problem-limits");
const limitsForm = limitsPanel.querySelector("form");
let limits = { ...defaultLimits };
const savedLimits = loadLimits();
for (const key of Object.keys(defaultLimits)) {
  const field = limitsForm.elements.namedItem(key);
  field.value = savedLimits?.[key] ?? "";
  if (field.validity.valid) limits[key] = field.valueAsNumber;
  field.value = limits[key];
}

function updateLimits(next) {
  limits = next;
  saveLimits(limits);
  for (const [key, value] of Object.entries(limits)) limitsForm.elements.namedItem(key).value = value;
  limitsPanel.open = false;
  input.focus();
  render();
}

limitsForm.addEventListener("submit", event => {
  event.preventDefault();
  updateLimits(Object.fromEntries([...new FormData(limitsForm)].map(([key, value]) => [key, Number(value)])));
});
limitsForm.addEventListener("reset", event => {
  event.preventDefault();
  updateLimits({ ...defaultLimits });
});

function renderProblems(format, messages) {
  const mode = query.problem;
  const needsNodes = searchable("nodes") && !jobProblems.includes(mode);
  const needsJobs = !mode || jobProblems.includes(mode);
  const nodes = catalogs.get("nodes");
  if (needsNodes && !nodes) messages.push(t("nodesTab") + " · " + t(nodes === null ? "catalogUnavailable" : "catalogLoading"));
  else if (needsNodes && nodeInfo.stale) messages.push(t("nodesTab") + " · " + t("queueResourceStale"));
  if (needsJobs && jobsError) messages.push(t(jobsError));
  const groups = problemResults(mode, jobsError ? [] : allJobs, nodeInfo.stale ? [] : nodes ?? [], catalogs.get("queues") ?? [],
    Date.now() / 1000, limits, query);
  const language = document.documentElement.lang;
  const percent = new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 });
  const minutes = new Intl.NumberFormat(language, { style: "unit", unit: "minute", unitDisplay: "short" });
  const term = query.q.toLowerCase();
  for (const [kind, entries] of Object.entries(groups)) {
    const matches = term ? entries.filter(({ item, instances }) =>
      [item.name, item.id, item.queue, item.node].some(value => value != null && String(value).toLowerCase().includes(term)) ||
      instances?.some(instance => instance.host.toLowerCase().includes(term))) : entries;
    if (!matches.length) continue;
    const group = element("div", "", "search-group");
    group.setAttribute("role", "group");
    group.setAttribute("aria-label", t(labels[kind]));
    group.append(element("strong", t(labels[kind]) + " · " + matches.length));
    for (const problem of matches.slice(0, localLimit)) {
      let error = problem.error;
      let reason = t("error");
      if (problem.minutes) reason = t("pending") + " · " + minutes.format(problem.minutes);
      if (problem.held) reason = t("held");
      if (problem.metrics) {
        const reasons = problem.metrics.map(([name, value]) => name + " " + percent.format(value / 100));
        if (problem.load) reasons.push("LA " + Number(problem.item.load).toFixed(2) + " / " + problem.item.processors);
        if (problem.offline) reasons.push(t("nodeQueueUnreachable"));
        if (problem.full) reasons.push(t("noFreeSlots"));
        reason = reasons.join(" · ");
      }
      if (problem.instances) {
        const instance = problem.instances.find(i => i.host.toLowerCase().includes(term)) ?? problem.instances[0];
        const { host, state } = instance;
        error = instance.error;
        reason = shortNode(host) + " · " + state + " · " + queueStatus(state);
        if (problem.instances.length > 1) reason += " +" + (problem.instances.length - 1);
      }
      objectRow(group, kind, problem.item, format, undefined, { reason, error });
    }
    if (matches.length > localLimit) {
      const more = option(group, kind + "/more", () => { localLimit += 20; render(); });
      more.textContent = t("searchMore");
      more.classList.add("search-more");
    }
    results.append(group);
  }
  if (!messages.length && !options.length) messages.push(t("searchEmpty"));
}

function render() {
  const q = query.q.toLowerCase();
  const previous = moved ? options[selected]?.dataset.key : undefined;
  const scroll = results.scrollTop;
  options = [];
  results.replaceChildren();
  const messages = [];
  const limit = scope === "all" ? 5 : localLimit;
  const format = dateFormat(document.documentElement.lang, { dateStyle: "short", timeStyle: "short" });
  const helpOpen = input.value.trim() === "?";
  help.setAttribute("aria-pressed", String(helpOpen));
  const blocked = helpOpen || !!query.invalid;
  const hasTerms = !!q || query.fields.length > 0;
  range.hidden = blocked || (!q && !Object.keys(query.history).length) || !!query.history.days ||
    /^\d+$/.test(q) || !["history", "all"].includes(scope);
  range.textContent = t("searchAllTime");
  range.setAttribute("aria-pressed", String(fullRange));
  limitsPanel.hidden = blocked || scope !== "problems";
  if (limitsPanel.hidden && limitsPanel.open) {
    limitsPanel.open = false;
    for (const [key, value] of Object.entries(limits)) limitsForm.elements.namedItem(key).value = value;
  }
  clearRecent.hidden = clearQueries.hidden = true;
  const item = currentQuery();
  pinQuery.hidden = !item;
  if (item) {
    const saved = isPinnedQuery(item);
    pinQuery.setAttribute("aria-pressed", String(saved));
    pinQuery.setAttribute("aria-label", t(saved ? "favoriteRemove" : "favoriteAdd"));
  }
  renderQuery();
  if (helpOpen) messages.push(t("searchGuide"));
  else if (query.invalid) messages.push(t("searchInvalid", { term: query.invalid.token }));
  if (!blocked && scope === "problems") renderProblems(format, messages);
  for (const kind of Object.keys(labels)) {
    if (!searchable(kind) || blocked || !hasTerms || (scope !== "all" && scope !== kind)) continue;
    const history = kind === "history";
    const source = kind === "jobs" ? allJobs : history ? page?.jobs : catalogs.get(kind);
    if (!source && !history) messages.push(t(labels[kind]) + " · " + t(source === null ? "catalogUnavailable" : "catalogLoading"));
    const items = source ?? [];
    const filtered = !history && query.fields.length ? items.filter(query.matches) : items;
    const { items: matches, fuzzy } = history || !q ? { items: filtered } : ranked(filtered, kind, q);
    if (!matches.length) continue;
    const group = element("div", "", "search-group");
    group.setAttribute("role", "group");
    group.setAttribute("aria-label", t(labels[kind]));
    const period = history && query.history.days ? " · " + new Intl.NumberFormat(document.documentElement.lang, { style: "unit", unit: "day" }).format(Number(query.history.days))
      : history && !range.hidden ? " · " + t(fullRange ? "searchAllTime" : "eventsLast30Days") : "";
    group.append(element("strong", t(labels[kind]) + period + " · " + matches.length +
      (history && (page?.next_cursor || page?.truncated) ? "+" : "") + (fuzzy ? " · " + t("searchSimilar") : "")));
    for (const item of history ? matches : matches.slice(0, limit)) {
      objectRow(group, kind, item, format, page?.snapshot_cursor);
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
  if (!blocked) renderEventResults(limit, format, messages);
  if (!blocked) renderShortcuts(q, format);
  if (!blocked && !hasTerms && scope === "all") showQueries();
  if (!blocked && scope === "nodes" && nodeInfo.stale && catalogs.get("nodes")) messages.push(t("searchStale"));
  if (scope === "favorites" || scope === "recent") {
    if (catalogs.size < 2) messages.push(t("catalogLoading"));
    else if ([...catalogs.values()].includes(null)) messages.push(t("catalogUnavailable"));
  }
  if (historyMessage) messages.push(t(historyMessage));
  if (!options.length && !messages.length && q && !range.hidden) {
    messages.push(t("searchEmpty") + " · " + t(fullRange ? "searchAllTime" : "eventsLast30Days"));
  }
  status.textContent = messages.join(" · ") || (options.length ? "" : t(!hasTerms && !shortcuts[scope] ? "searchHint" : "searchEmpty"));
  const index = options.findIndex(row => row.dataset.key === previous);
  select(options.length ? Math.max(0, index) : -1);
  results.scrollTop = scroll;
}

function toggleHelp() {
  if (input.value.trim() === "?") {
    setQuery(beforeHelp?.text ?? "", beforeHelp?.allTime);
    beforeHelp = undefined;
  } else {
    beforeHelp = { text: input.value, allTime: fullRange };
    setQuery("?");
  }
}
pinQuery.addEventListener("click", () => {
  const item = currentQuery();
  if (item) toggleQuery(item);
  input.focus();
  render();
});
clearQueries.addEventListener("click", () => {
  rememberQuery(null);
  input.focus();
  render();
});
actions.addEventListener("click", () => setQuery(scope === "actions" ? "" : ">"));
help.addEventListener("click", toggleHelp);
clearRecent.addEventListener("click", () => {
  clearRecentViews();
  input.focus();
  render();
});
dismissOnBackdrop(dialog);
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
  eventCache = eventPage = undefined;
  options = [];
  results.replaceChildren();
  target = undefined;
});
input.addEventListener("input", () => { beforeHelp = undefined; fullRange = false; search(); });
for (const button of scopes) button.addEventListener("click", () => changeScope(button.dataset.scope));
range.addEventListener("click", () => { fullRange = !fullRange; input.focus(); search(); });
input.addEventListener("keydown", event => {
  if (event.isComposing) return;
  if (event.key === "Escape") {
    event.preventDefault();
    if (input.value.trim() === "?" && beforeHelp) toggleHelp();
    else dialog.close();
    return;
  }
  if (event.key === "Tab" && !event.shiftKey && input.selectionStart === input.value.length && suggestions.firstChild) {
    event.preventDefault();
    suggestions.firstChild.click();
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
