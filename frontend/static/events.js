import { eventNodeNames } from "./cluster-views.js";
import { attachTooltip } from "./tooltip.js";
import { mountFilterSets, field } from "./filter-sets.js";
import { dateFormat, calendarDate } from "./time-zone.js";
import { attachEventLoad } from "./event-load.js";
import { activeProblems, eventLevel, eventTypes, groupRecoveries } from "./event-types.js";
import { shortNode } from "./host-name.js";
import { queueStatus } from "./node-cards.js";
import { dateKey, calendarField, mountDateRangeCalendar } from "./date-range-calendar.js";
import { t } from "./i18n.js";

const panel = document.querySelector("#events-view");
const overview = document.querySelector("#overview-view");
const grouping = document.querySelector("#events-group");
const scopeButton = document.querySelector("#events-node-selection");
let nodeScope;
let queueScope;
const eventType = document.querySelector("#events-type");
const eventObject = document.querySelector("#events-object");
const status = document.querySelector("#events-status");
const feed = document.querySelector("#events-feed");

let events = [];
let focused = [];
const active = document.querySelector("#events-active");
let statusKey = "";
let loading = false;
let refreshTimer;
let lifetime;

const recoveryEvents = new Set(["poll_recovered", "node_reachable", "history_import_recovered"]);
const capacityEvents = new Set(["slots_changed", "queue_slots_changed", "queue_added", "queue_removed"]);

function slotChange(event) {
  return `${event.before ?? "—"} → ${event.after ?? "—"}`;
}

function eventTarget(event, kind) {
  if (kind !== "queue") return { kind, name: event.object };
  const [queue, node] = event.object.split("@", 2);
  if (!node) return { kind, name: queue };
  // Grid Engine reports load alarms and unreachability on queue instances.
  // Keep the full instance as the pairing key, even when showing the host.
  if (event.kind === "queue_changed" && ["a", "A", "u"].some(flag =>
    (event.before ?? "").includes(flag) !== (event.after ?? "").includes(flag))) {
    return { kind: "node", name: node, related: { kind: "queue", name: queue } };
  }
  return { kind, name: queue, related: { kind: "node", name: node } };
}

function eventObjectLink(kind, name) {
  if (kind !== "node" && kind !== "queue") return document.createTextNode(name);
  const link = document.createElement("a");
  link.href = `/?${new URLSearchParams({ [kind]: name })}`;
  link.className = "job-details-trigger";
  link.textContent = kind === "node" ? shortNode(name) : name;
  return link;
}

function stateCodes(event) {
  return `${event.before || "-"} → ${event.after || "-"}`;
}

function queueChangesByNode(events) {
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

function queueTotal(event) {
  const before = event.context?.queue_slots_before;
  const after = event.context?.queue_slots_after;
  if (before == null && after == null) return "";
  const delta = before != null && after != null ? after - before : null;
  const diff = delta == null ? "" : ` (${delta > 0 ? "+" : ""}${delta})`;
  return `${t("queueDetailsTotalSlots")} · ${slotChange({ before, after })}${diff}`;
}

// Keep the original queue@host records for reports and host details. The
// queue view represents one snapshot, even if several hosts changed at once.
function queueSnapshots(visible, folded, showQueues) {
  const snapshots = new Map();
  const result = [];
  for (const event of visible) {
    if (event.kind !== "queue_slots_changed") {
      result.push(event);
      continue;
    }
    const [queue] = event.object.split("@");
    const key = JSON.stringify([event.at, event.source, queue]);
    if (!snapshots.has(key)) {
      const snapshot = { ...event, object: queue, instances: [] };
      snapshots.set(key, snapshot);
      result.push(snapshot);
    }
    snapshots.get(key).instances.push(event);
  }
  return result.filter(event => !event.instances || showQueues ||
    event.instances.some(instance => !folded.has(instance)));
}

const indicators = {
  info: ["icon-info-circle", "eventInfo"],
  warning: ["icon-exclamation-triangle", "eventWarning"],
  error: ["icon-times-circle", "error"],
  recovery: ["icon-check-circle", "eventRecovery"],
};

export function eventIndicator(level) {
  const [iconClass, key] = indicators[level];
  const icon = document.createElement("span");
  icon.className = "event-indicator semantic-icon " + iconClass;
  icon.dataset.level = level;
  icon.setAttribute("role", "img");
  icon.setAttribute("aria-label", t(key));
  attachTooltip(icon);
  return icon;
}

export function eventLabel(event) {
  return [eventIndicator(eventLevel(event)), eventMessage(event)];
}

function eventMessage(event) {
  return event.kind === "queue_changed"
    ? `${queueStatus(event.before ?? "")} → ${queueStatus(event.after ?? "")}`
    : t(eventTypes[event.kind][1]);
}

function eventKey(event) {
  return JSON.stringify([event.at, event.object, event.kind]);
}

export function* eventRows(visible, grouped, typeFilter, problems) {
  const { changes: capacityChanges, folded } = queueChangesByNode(visible);
  const groups = grouped ? groupRecoveries(visible) : new Map();
  for (const chain of groups.values()) {
    for (const transition of chain) folded.add(transition);
  }
  for (const event of queueSnapshots(visible, folded, !grouped || typeFilter === "queue")) {
    const type = eventTypes[event.kind];
    if (!type || folded.has(event)) continue;
    const target = eventTarget(event, type[0]);
    if (typeFilter && typeFilter !== target.kind) continue;
    const changes = event.kind === "slots_changed" ? capacityChanges.get(`${event.at}/${event.object}`) : event.instances;
    if (!problems || problems.has(event)) {
      const searchable = event.instances ? changes.filter(change => !folded.has(change)) : changes;
      yield { event, target, changes, searchable, chain: groups.get(event) };
    }
  }
}

function renderEvents() {
  const language = document.documentElement.lang;
  const dayFormat = dateFormat(language, { dateStyle: "long" });
  const timeFormat = dateFormat(language, { timeStyle: "medium" });
  const from = eventCalendar.from ? dateKey(eventCalendar.from) : -Infinity;
  const to = eventCalendar.to ? dateKey(eventCalendar.to) : Infinity;
  const query = eventObject.value.trim().toLowerCase();
  const expanded = new Set([...feed.querySelectorAll("details[open]")].map(row => row.dataset.eventKey));
  lifetime?.abort();
  lifetime = new AbortController();
  const entries = focused.length ? [...new Map([...events, ...focused].map(e => [eventKey(e), e])).values()]
    .sort((a, b) => Date.parse(b.at) - Date.parse(a.at)) : events;
  const units = ["hour", "minute", "second"].map(unit =>
    new Intl.NumberFormat(language, { style: "unit", unit, unitDisplay: "short" }));
  function duration(seconds) {
    if (!Number.isFinite(seconds) || seconds < 0) return "—";
    return [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
      .map((value, i) => units[i].format(value)).join(" ");
  }
  const content = document.createDocumentFragment();
  const hosts = nodeScope && eventNodeNames(nodeScope);
  if (queueScope) scopeButton.textContent = t("queue") + " · " + queueScope + " ×";
  else if (nodeScope?.size === 1) scopeButton.textContent = t("node") + " · " + shortNode([...nodeScope][0]) + " ×";
  else if (nodeScope) scopeButton.textContent = t("nodesSelected", { count: nodeScope.size }) + " ×";
  const visible = entries.filter(event => {
    const kind = eventTypes[event.kind]?.[0];
    if (queueScope && (kind !== "queue" || event.object.split("@", 1)[0] !== queueScope)) return false;
    if (hosts) {
      const host = kind === "node" ? event.object : kind === "queue" ? event.object.split("@")[1] : undefined;
      if (!host || !hosts.has(host.toLowerCase())) return false;
    }
    const key = dateKey(calendarDate(Date.parse(event.at)));
    return key >= from && key <= to;
  });
  const incidentTime = dateFormat(language, { dateStyle: "medium", timeStyle: "medium" });
  let day;
  let list;

  for (const { event, target, changes, chain } of eventRows(visible, grouping.checked, eventType.value,
    active.checked ? activeProblems(entries) : null)) {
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
    object.append(eventObjectLink(target.kind, target.name));
    const details = document.createElement("details");
    details.dataset.eventKey = eventKey(event);
    details.open = expanded.has(details.dataset.eventKey);
    const title = document.createElement("summary");
    title.append(...eventLabel(event));
    if (event.instances) {
      const { queue_slots_before: before, queue_slots_after: after } = event.context ?? {};
      if (before != null || after != null) title.append(" · " + slotChange({ before, after }));
    }
    const problem = chain?.[0];
    if (problem) {
      const elapsed = Math.floor((at.getTime() - Date.parse(problem.at)) / 1000);
      title.append(" · " + duration(elapsed));
    }
    const description = document.createElement("p");
    let values = "";
    if (!problem && recoveryEvents.has(event.kind)) {
      values = duration(Number(event.after));
    } else if (event.kind === "queue_changed") {
      values = chain
        ? [problem.before || "-", ...chain.map(step => step.after || "-"), event.after || "-"].join(" → ")
        : stateCodes(event);
    } else if (event.instances) {
      values = queueTotal(event);
    } else if (capacityEvents.has(event.kind) && (event.before != null || event.after != null)) {
      values = slotChange(event);
    }
    description.textContent = [values, event.source].filter(Boolean).join(" · ");
    details.append(title);
    for (const transition of chain ?? []) {
      const start = document.createElement("p");
      start.className = "event-start";
      start.append(...eventLabel(transition), " · " + incidentTime.format(Date.parse(transition.at)));
      if (transition.kind === "queue_changed") start.append(" · " + stateCodes(transition));
      details.append(start);
    }
    details.append(description);
    if (target.related) {
      const { kind, name } = target.related;
      const related = document.createElement("p");
      related.append(t(kind) + " · ", eventObjectLink(kind, name));
      details.append(related);
    }
    if (changes?.length) {
      const breakdown = document.createElement("ul");
      for (const change of changes) {
        const item = document.createElement("li");
        const link = event.instances
          ? eventObjectLink("node", change.object.split("@")[1])
          : eventObjectLink("queue", change.object.split("@")[0]);
        item.append(link, ` · ${slotChange(change)}`);
        const total = !event.instances && queueTotal(change);
        if (total) item.append(" · " + total);
        breakdown.append(item);
      }
      details.append(breakdown);
    }
    attachEventLoad(details, event, entries, lifetime.signal, chain);
    row.append(time, object, details);
    list.append(row);
  }

  status.textContent = statusKey ? t(statusKey) : list ? "" : t("eventsEmpty");
  feed.replaceChildren(content);
}

let loaded = false;
export function overviewFeed() {
  return { events, statusKey, loaded };
}

function needsEvents() {
  return !panel.hidden || (!overview.hidden && !!overview.querySelector(".overview-activity > section:not([hidden])"));
}

export async function loadEvents() {
  if (loading || !needsEvents() || document.hidden) return;
  loading = true;
  try {
    const response = await fetch("/api/events", { signal: AbortSignal.timeout(10000) });
    if (!response.ok) throw new Error("Events request failed");
    events = await response.json();
    loaded = true;
    statusKey = "";
  } catch {
    statusKey = "eventsLoadFailed";
  } finally {
    loading = false;
    if (!panel.hidden) renderEvents();
    if (!overview.hidden) overview.dispatchEvent(new Event("feedupdated"));
  }
}

function updateRefresh() {
  clearInterval(refreshTimer);
  if (panel.hidden || document.hidden) lifetime?.abort();
  if (needsEvents() && !document.hidden) {
    void loadEvents();
    refreshTimer = setInterval(loadEvents, 30000);
  }
}

const visibility = new MutationObserver(updateRefresh);
for (const view of [panel, overview]) visibility.observe(view, { attributeFilter: ["hidden"] });
document.querySelector("#overview-refresh").addEventListener("click", loadEvents);
document.addEventListener("visibilitychange", updateRefresh);
document.addEventListener("overviewlayoutchange", updateRefresh);
document.addEventListener("languagechange", renderEvents);
document.addEventListener("themechange", renderEvents);
document.addEventListener("thresholdchange", renderEvents);
const eventCalendar = mountDateRangeCalendar(document.querySelector("#events-calendar"),
  document.querySelector("#events-calendar-status"), "eventsDate", resetFocus, { preset: "week" });
function resetFocus() {
  focused = [];
  renderEvents();
}
active.addEventListener("change", resetFocus);
grouping.addEventListener("change", resetFocus);
eventType.addEventListener("change", resetFocus);
eventObject.addEventListener("input", resetFocus);
updateRefresh();

document.addEventListener("nodeevents", event => {
  focused = [];
  setScope(event.detail);
  eventObject.value = eventType.value = "";
  renderEvents();
});
for (const kind of ["node", "queue"]) {
  const dialog = document.querySelector("#" + kind + "-details");
  document.querySelector("#" + kind + "-details-events").addEventListener("click", () => {
    const name = dialog.dataset.object;
    dialog.close("events");
    // A node card can be opened on top of a queue card.
    const parent = document.querySelector("#queue-details[open]");
    if (parent) parent.close("events");
    setScope(kind === "node" ? [name] : [], kind === "queue" ? name : undefined);
    eventObject.value = eventType.value = "";
    active.checked = false;
    resetFocus();
    const tab = document.querySelector('[aria-controls="events-view"]');
    tab.click();
    tab.focus({ preventScroll: true });
    window.scrollTo(0, 0);
  });
}

scopeButton.addEventListener("click", () => {
  setScope([]);
  renderEvents();
});

function setScope(nodes, queue) {
  queueScope = queue;
  nodeScope = nodes.length ? new Set(nodes) : undefined;
  scopeButton.hidden = !nodeScope && !queueScope;
}

mountFilterSets("events", panel.querySelector(".history-filters"), {
  type: field(eventType),
  object: field(eventObject),
  active: field(active),
  grouped: field(grouping),
  nodes: { read: () => [...(nodeScope ?? [])].sort(), write: nodes => setScope(nodes) },
  queue: { read: () => queueScope ? [queueScope] : [], write: ([name]) => { if (name) setScope([], name); } },
  range: calendarField(eventCalendar),
}, () => {}, () => {
  setScope([]);
  eventObject.value = eventType.value = "";
  active.checked = false;
  grouping.checked = true;
  eventCalendar.setRange({ preset: "week" });
});

export function* searchEventRows(entries, { mode, node, queue }, text) {
  const problems = mode === "active" ? activeProblems(entries) : null;
  const words = text.toLowerCase().split(/\s+/);
  for (const row of eventRows(entries, true, "", problems)) {
    const { event, searchable, chain } = row;
    const parts = [event, ...(searchable ?? []), ...(chain ?? [])];
    if (!parts.some(part => {
      const kind = eventTypes[part.kind][0];
      const [name, host] = part.object.toLowerCase().split("@");
      return (!queue || (kind === "queue" && name.includes(queue))) &&
        (!node || (kind === "node" ? name : host)?.includes(node));
    })) continue;
    const matched = parts.find(part => {
      if (mode === "load") return part.kind === "queue_changed" && /[aA]/.test((part.before ?? "") + (part.after ?? ""));
      if (mode === "slots") return ["slots_changed", "queue_slots_changed"].includes(part.kind);
      return !mode || mode === "active" || eventLevel(part) === mode;
    });
    if (!matched) continue;
    const haystack = parts.map(e => [e.object, e.kind, e.source, e.before, e.after, eventMessage(e)].join(" ")).join(" ").toLowerCase();
    if (words.every(word => haystack.includes(word))) yield { ...row, matched, key: eventKey(event) };
  }
}

export function openSearchEvent({ event, target, chain, changes }) {
  setScope([]);
  eventType.value = event.instances ? "queue" : "";
  eventObject.value = target.name;
  grouping.checked = true;
  active.checked = false;
  eventCalendar.setRange({
    from: calendarDate(Date.parse(chain?.[0]?.at ?? event.at)),
    to: calendarDate(Date.parse(event.at)),
  });
  // Keep the selected incident through refreshes even outside the live feed.
  focused = [...(chain ?? []), ...(changes ?? [])];
  if (!event.instances) focused.push(event);
  document.querySelector('[aria-controls="events-view"]').click();
  renderEvents();
  const details = [...feed.querySelectorAll("details")].find(d => d.dataset.eventKey === eventKey(event));
  if (details) {
    details.open = true;
    details.querySelector("summary").focus({ preventScroll: true });
    details.scrollIntoView({ block: "center" });
  }
}

document.querySelector("#all-events").addEventListener("click", () => {
  setScope([]);
  eventObject.value = eventType.value = "";
  active.checked = false;
  grouping.checked = true;
  eventCalendar.setRange({});
  document.querySelector('[aria-controls="events-view"]').click();
});
