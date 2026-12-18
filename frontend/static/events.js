import { dateFormat, calendarDate } from "./time-zone.js";
import { attachEventLoad } from "./event-load.js";
import { eventLevel, eventTypes, groupRecoveries } from "./event-types.js";
import { shortNode } from "./host-name.js";
import { queueStatus } from "./node-cards.js";
import { dateKey, mountDateRangeCalendar } from "./date-range-calendar.js";
import { t } from "./i18n.js";

const panel = document.querySelector("#events-view");
const grouping = document.querySelector("#events-group");
const eventType = document.querySelector("#events-type");
const eventObject = document.querySelector("#events-object");
const status = document.querySelector("#events-status");
const feed = document.querySelector("#events-feed");

let dateRange = {};
let events = [];
let statusKey = "";
let loading = false;
let refreshTimer;
let lifetime;

const recoveryEvents = new Set(["poll_recovered", "node_reachable", "history_import_recovered"]);
const capacityEvents = new Set(["slots_changed", "queue_slots_changed", "queue_added", "queue_removed"]);

function slotChange(event) {
  return `${event.before ?? "—"} → ${event.after ?? "—"}`;
}

function eventObjectLabel(kind, name) {
  if (kind === "node") return shortNode(name);
  if (kind === "queue") {
    const [queue, host] = name.split("@", 2);
    return host ? `${queue}@${shortNode(host)}` : queue;
  }
  return name;
}

function eventObjectLink(kind, name) {
  const label = eventObjectLabel(kind, name);
  if (kind !== "node" && kind !== "queue") return document.createTextNode(label);

  const link = document.createElement("a");
  const target = kind === "queue" ? name.split("@", 1)[0] : name;
  link.href = `/?${new URLSearchParams({ [kind]: target })}`;
  link.className = "job-details-trigger";
  link.textContent = label;
  return link;
}

function queueChangesByNode() {
  // Only fold queue changes into an actual host event. A redistribution
  // between queues can leave the host total unchanged.
  const changes = new Map();
  const folded = new Set();
  for (const event of events) {
    if (event.kind === "slots_changed") changes.set(`${event.at}/${event.object}`, []);
  }
  for (const event of events) {
    if (!capacityEvents.has(event.kind) || event.kind === "slots_changed" ||
        (event.before == null && event.after == null)) continue;
    const host = event.object.split("@")[1];
    if (!host) continue;
    const breakdown = changes.get(`${event.at}/${host}`);
    if (!breakdown) continue;
    breakdown.push(event);
    if (event.kind === "queue_slots_changed") folded.add(event);
  }
  return { changes, folded };
}

const indicators = {
  info: ["icon-info-circle", "eventInfo"],
  warning: ["icon-exclamation-triangle", "eventWarning"],
  error: ["icon-times-circle", "error"],
  recovery: ["icon-check-circle", "eventRecovery"],
};

function eventLabel(event) {
  const level = eventLevel(event);
  const [iconClass, key] = indicators[level];
  const icon = document.createElement("span");
  icon.className = "event-indicator semantic-icon " + iconClass;
  icon.dataset.level = level;
  icon.setAttribute("role", "img");
  icon.title = t(key);
  icon.setAttribute("aria-label", icon.title);
  const message = event.kind === "queue_changed"
    ? `${queueStatus(event.before ?? "")} → ${queueStatus(event.after ?? "")}`
    : t(eventTypes[event.kind][1]);
  return [icon, message];
}

function renderEvents() {
  const language = document.documentElement.lang;
  const dayFormat = dateFormat(language, { dateStyle: "long" });
  const timeFormat = dateFormat(language, { timeStyle: "medium" });
  const from = dateRange.from ? dateKey(dateRange.from) : -Infinity;
  const to = dateRange.to ? dateKey(dateRange.to) : Infinity;
  const query = eventObject.value.trim().toLowerCase();
  const expanded = new Set([...feed.querySelectorAll("details[open]")].map(row => row.dataset.eventKey));
  lifetime?.abort();
  lifetime = new AbortController();
  const { changes: capacityChanges, folded } = queueChangesByNode();
  const durationFormat = new Intl.NumberFormat(language, { style: "unit", unit: "second" });
  const content = document.createDocumentFragment();
  const visible = events.filter(event => {
    const key = dateKey(calendarDate(Date.parse(event.at)));
    return key >= from && key <= to;
  });
  const pairs = grouping.checked ? groupRecoveries(visible) : new Map();
  for (const problem of pairs.values()) folded.add(problem);
  const incidentTime = dateFormat(language, { dateStyle: "medium", timeStyle: "medium" });
  let day;
  let list;

  for (const event of visible) {
    const type = eventTypes[event.kind];
    if (!type || folded.has(event) || (eventType.value && eventType.value !== type[0])) continue;
    const changes = event.kind === "slots_changed" ? capacityChanges.get(`${event.at}/${event.object}`) : undefined;
    if (!event.object.toLowerCase().includes(query) &&
        !changes?.some(change => change.object.toLowerCase().includes(query))) continue;
    const at = new Date(event.at);
    const date = dayFormat.format(at);
    if (date !== day) {
      day = date;
      const heading = document.createElement("h2");
      heading.className = "events-date";
      heading.textContent = date;
      list = document.createElement("ul");
      list.className = "events-feed";
      content.append(heading, list);
    }

    const row = document.createElement("li");
    const time = document.createElement("time");
    time.dateTime = event.at;
    time.textContent = timeFormat.format(at);
    const object = document.createElement("code");
    object.append(eventObjectLink(type[0], event.object));
    const details = document.createElement("details");
    details.dataset.eventKey = JSON.stringify([event.at, event.object, event.kind]);
    details.open = expanded.has(details.dataset.eventKey);
    const title = document.createElement("summary");
    title.append(...eventLabel(event));
    const problem = pairs.get(event);
    if (problem) {
      const elapsed = Math.floor((at.getTime() - Date.parse(problem.at)) / 1000);
      title.append(" · " + durationFormat.format(elapsed));
    }
    const description = document.createElement("p");
    let values = "";
    if (!problem && recoveryEvents.has(event.kind)) {
      values = durationFormat.format(Number(event.after));
    } else if (event.kind === "queue_changed") {
      values = `${event.before || "—"} → ${event.after || "—"}`;
    } else if (capacityEvents.has(event.kind) && (event.before != null || event.after != null)) {
      values = slotChange(event);
    }
    description.textContent = [values, event.source].filter(Boolean).join(" · ");
    details.append(title);
    if (problem) {
      const start = document.createElement("p");
      start.className = "event-start";
      start.append(...eventLabel(problem), " · " + incidentTime.format(Date.parse(problem.at)));
      details.append(start);
    }
    details.append(description);
    if (changes?.length) {
      const breakdown = document.createElement("ul");
      for (const change of changes) {
        const item = document.createElement("li");
        item.append(eventObjectLink("queue", change.object), ` · ${slotChange(change)}`);
        breakdown.append(item);
      }
      details.append(breakdown);
    }
    attachEventLoad(details, problem ?? event, events, lifetime.signal);
    row.append(time, object, details);
    list.append(row);
  }

  status.textContent = statusKey ? t(statusKey) : list ? "" : t("eventsEmpty");
  feed.replaceChildren(content);
}

async function loadEvents() {
  if (loading || panel.hidden || document.hidden) return;
  loading = true;
  try {
    const response = await fetch("/api/events", { signal: AbortSignal.timeout(10000) });
    if (!response.ok) throw new Error("Events request failed");
    events = await response.json();
    statusKey = "";
  } catch {
    statusKey = "eventsLoadFailed";
  } finally {
    loading = false;
    renderEvents();
  }
}

function updateRefresh() {
  clearInterval(refreshTimer);
  if (panel.hidden || document.hidden) lifetime?.abort();
  if (!panel.hidden && !document.hidden) {
    void loadEvents();
    refreshTimer = setInterval(loadEvents, 30000);
  }
}

new MutationObserver(updateRefresh).observe(panel, { attributes: true, attributeFilter: ["hidden"] });
document.addEventListener("visibilitychange", updateRefresh);
document.addEventListener("languagechange", renderEvents);
document.addEventListener("themechange", renderEvents);
dateRange = mountDateRangeCalendar(document.querySelector("#events-calendar"),
  document.querySelector("#events-calendar-status"), "eventsDate", range => {
    dateRange = range;
    renderEvents();
  }, { preset: "week" });
grouping.addEventListener("change", renderEvents);
eventType.addEventListener("change", renderEvents);
eventObject.addEventListener("input", renderEvents);
updateRefresh();
