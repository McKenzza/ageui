import { shortNode } from "./host-name.js";
import { queueStatus } from "./node-cards.js";
import { dateKey, mountDateRangeCalendar } from "./date-range-calendar.js";
import { t } from "./i18n.js";

const panel = document.querySelector("#events-view");
const eventType = document.querySelector("#events-type");
const eventObject = document.querySelector("#events-object");
const status = document.querySelector("#events-status");
const feed = document.querySelector("#events-feed");

const eventTypes = {
  node_unreachable: ["node", "eventNodeUnreachable"],
  node_reachable: ["node", "eventNodeReachable"],
  queue_added: ["queue", "eventQueueAdded"],
  queue_removed: ["queue", "eventQueueRemoved"],
  queue_slots_changed: ["queue", "eventQueueSlotsChanged"],
  history_import_failed: ["poll", "eventHistoryImportFailed"],
  history_import_recovered: ["poll", "eventHistoryImportRecovered"],
  node_added: ["node", "eventNodeAdded"],
  node_missing: ["node", "eventNodeMissing"],
  node_returned: ["node", "eventNodeReturned"],
  slots_changed: ["node", "eventSlotsChanged"],
  queue_changed: ["queue", "eventQueueChanged"],
  poll_failed: ["poll", "eventPollFailed"],
  poll_recovered: ["poll", "eventPollRecovered"],
};

let dateRange = {};
let events = [];
let statusKey = "";
let loading = false;
let refreshTimer;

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
  const changes = new Map();
  for (const event of events) {
    if (!capacityEvents.has(event.kind) || event.kind === "slots_changed" ||
        (event.before == null && event.after == null)) continue;
    const host = event.object.split("@")[1];
    if (!host) continue;
    const key = `${event.at}/${host}`;
    if (!changes.has(key)) changes.set(key, []);
    changes.get(key).push(event);
  }
  return changes;
}

function renderEvents() {
  const language = document.documentElement.lang;
  const dayFormat = new Intl.DateTimeFormat(language, { dateStyle: "long" });
  const timeFormat = new Intl.DateTimeFormat(language, { timeStyle: "medium" });
  const from = dateRange.from ? dateKey(dateRange.from) : -Infinity;
  const to = dateRange.to ? dateKey(dateRange.to) : Infinity;
  const query = eventObject.value.trim().toLowerCase();
  const expanded = new Set([...feed.querySelectorAll("details[open]")].map(row => row.dataset.eventKey));
  const capacityChanges = queueChangesByNode();
  const durationFormat = new Intl.NumberFormat(language, { style: "unit", unit: "second" });
  const content = document.createDocumentFragment();
  let day;
  let list;

  for (const event of events) {
    const type = eventTypes[event.kind];
    if (!type || (eventType.value && eventType.value !== type[0]) ||
        !event.object.toLowerCase().includes(query)) continue;
    const at = new Date(event.at);
    const key = dateKey(at);
    if (key < from || key > to) continue;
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
    const stateChange = event.kind === "queue_changed"
      ? `${queueStatus(event.before ?? "")} → ${queueStatus(event.after ?? "")}`
      : "";
    title.textContent = stateChange || t(type[1]);
    const description = document.createElement("p");
    let values = "";
    if (recoveryEvents.has(event.kind)) {
      values = durationFormat.format(Number(event.after));
    } else if (stateChange) {
      values = `${event.before || "—"} → ${event.after || "—"}`;
    } else if (capacityEvents.has(event.kind) && (event.before != null || event.after != null)) {
      values = slotChange(event);
    }
    description.textContent = [values, event.source].filter(Boolean).join(" · ");
    details.append(title, description);
    const changes = event.kind === "slots_changed" && capacityChanges.get(`${event.at}/${event.object}`);
    if (changes?.length) {
      const breakdown = document.createElement("ul");
      for (const change of changes) {
        const item = document.createElement("li");
        item.append(eventObjectLink("queue", change.object), ` · ${slotChange(change)}`);
        breakdown.append(item);
      }
      details.append(breakdown);
    }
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
  if (!panel.hidden && !document.hidden) {
    void loadEvents();
    refreshTimer = setInterval(loadEvents, 30000);
  }
}

new MutationObserver(updateRefresh).observe(panel, { attributes: true, attributeFilter: ["hidden"] });
document.addEventListener("visibilitychange", updateRefresh);
document.addEventListener("languagechange", renderEvents);
dateRange = mountDateRangeCalendar(document.querySelector("#events-calendar"),
  document.querySelector("#events-calendar-status"), "eventsDate", range => {
    dateRange = range;
    renderEvents();
  }, { preset: "week" });
eventType.addEventListener("change", renderEvents);
eventObject.addEventListener("input", renderEvents);
updateRefresh();
