import { dateKey, mountDateRangeCalendar } from "./date-range-calendar.js";
import { t } from "./i18n.js";

const panel = document.querySelector("#events-view");
const eventType = document.querySelector("#events-type");
const eventObject = document.querySelector("#events-object");
const status = document.querySelector("#events-status");
const feed = document.querySelector("#events-feed");

const eventTypes = {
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

function renderEvents() {
  const language = document.documentElement.lang;
  const dayFormat = new Intl.DateTimeFormat(language, { dateStyle: "long" });
  const timeFormat = new Intl.DateTimeFormat(language, { timeStyle: "medium" });
  const from = dateRange.from ? dateKey(dateRange.from) : -Infinity;
  const to = dateRange.to ? dateKey(dateRange.to) : Infinity;
  const query = eventObject.value.trim().toLowerCase();
  const expanded = new Set([...feed.querySelectorAll("details[open]")].map(row => row.dataset.eventKey));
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
    object.textContent = event.object;
    const details = document.createElement("details");
    details.dataset.eventKey = JSON.stringify([event.at, event.object, event.kind]);
    details.open = expanded.has(details.dataset.eventKey);
    const title = document.createElement("summary");
    title.textContent = t(type[1]);
    const description = document.createElement("p");
    const values = event.kind === "poll_recovered"
      ? new Intl.NumberFormat(language, { style: "unit", unit: "second" }).format(Number(event.after))
      : event.kind === "slots_changed" || event.kind === "queue_changed"
        ? `${event.before || "—"} → ${event.after || "—"}` : "";
    description.textContent = [values, event.source].filter(Boolean).join(" · ");
    details.append(title, description);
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
