import { overviewSnapshots, openCatalogResult } from "./cluster-views.js";
import { overviewFeed, openSearchEvent, eventIndicator, eventLabel, eventRows } from "./events.js";
import { activeProblems, eventTypes } from "./event-types.js";
import { queueName, queueStatus } from "./node-cards.js";
import { metric } from "./search-query.js";
import { criticalPercent } from "./usage-meter.js";
import { shortNode } from "./host-name.js";
import { dateFormat, calendarDate } from "./time-zone.js";
import { dismissTooltipWithin } from "./tooltip.js";
import { t } from "./i18n.js";

const overview = document.querySelector("#overview-view");
const problems = document.querySelector("#overview-problems");
const recent = document.querySelector("#overview-recent");
const more = document.querySelector("#more-problems");
const limit = 5;
let expanded = false;

function activityRow(name, icon, text, open, time) {
  const button = document.createElement("button");
  button.type = "button";
  const object = document.createElement("strong");
  object.textContent = name;
  const message = document.createElement("span");
  message.textContent = text;
  button.append(icon, object, message);
  if (time) button.append(time);
  button.addEventListener("click", () => open(button));
  return button;
}

function objectName(target) {
  return target.kind === "node" ? shortNode(target.name) : target.name;
}

function recentEvents(events, note) {
  const lang = document.documentElement.lang;
  const clock = dateFormat(lang, { timeStyle: "medium" });
  const date = dateFormat(lang, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
  const today = calendarDate().getTime();
  const content = document.createDocumentFragment();
  for (const row of eventRows(events, true, "")) {
    const { event, target } = row;
    const at = Date.parse(event.at);
    const time = document.createElement("time");
    time.dateTime = event.at;
    time.textContent = (calendarDate(at).getTime() === today ? clock : date).format(at);
    const [icon, description] = eventLabel(event);
    let text = description;
    if (event.kind === "slots_changed") text += " · " + event.before + " → " + event.after;
    if (event.instances && event.context?.queue_slots_before != null && event.context.queue_slots_after != null) {
      text += " · " + event.context.queue_slots_before + " → " + event.context.queue_slots_after;
    }
    content.append(activityRow(objectName(target), icon, text, () => openSearchEvent(row), time));
    if (content.childElementCount === limit) break;
  }
  dismissTooltipWithin(recent);
  recent.replaceChildren(content);
  document.querySelector("#recent-note").textContent = note || (recent.childElementCount ? "" : t("noRecentEvents"));
}

// Current snapshots determine resource problems. The feed supplies incident
// links and failures that cannot be inferred from resource measurements.
function diagnostics(events, snapshot, queues) {
  const issues = [];
  const nodes = snapshot?.nodes ?? [];
  const hosts = new Set(nodes.map(node => node.name));
  const instances = new Set();
  const incidents = new Map();
  const removed = [];
  const live = activeProblems(events);
  for (const row of eventRows(events, false, "", live)) {
    const { event, target } = row;
    if (event.kind === "node_unreachable" || event.kind === "queue_changed") {
      incidents.set(event.object, row);
    } else if (event.kind === "queue_removed" && target.related) {
      removed.push(row);
    } else if (target.kind === "poll" || (event.kind === "node_missing" && !hosts.has(event.object))) {
      issues.push({ name: objectName(target), text: t(eventTypes[event.kind][1]),
        error: target.kind === "poll" && event.kind !== "auth_slow", open: () => openSearchEvent(row) });
    }
  }
  if (!snapshot?.updated_at || snapshot.stale) return issues;
  const format = new Intl.NumberFormat(document.documentElement.lang, { maximumFractionDigits: 1 });
  const catalog = new Map((queues?.queues ?? []).map(q => [q.name, q]));
  for (const node of nodes) {
    const name = shortNode(node.name);
    const details = button => openCatalogResult("nodes", node, button);
    const offline = node.queues.length && node.queues.every(q => q.state?.includes("u"));
    const alarms = new Set();
    let alarm;
    for (const q of node.queues) {
      const queue = queueName(q);
      const key = queue + "@" + node.name;
      instances.add(key);
      const state = q.state ?? "";
      const latest = incidents.get(key);
      const incident = latest?.event.after === state ? latest : undefined;
      if (state.includes("E") || (!offline && state.includes("u"))) {
        const item = catalog.get(queue);
        issues.push({ name: queue, text: name + " · " + queueStatus(state), error: true,
          open: incident ? () => openSearchEvent(incident) : item ? button => openCatalogResult("queues", item, button) : details });
      }
      if (/[aA]/.test(state)) {
        alarms.add(queueStatus(state.includes("A") ? "A" : "a"));
        if (incident) alarm = incident;
      }
    }
    if (offline) {
      const row = incidents.get(node.name);
      issues.push({ name, text: t("eventNodeUnreachable"), error: true,
        open: row ? () => openSearchEvent(row) : details });
      continue;
    }
    if (node.processors > 0 && Number(node.load) >= node.processors) {
      alarms.add("LA " + format.format(Number(node.load)) + " / " + format.format(node.processors));
    }
    if (alarms.size) issues.push({ name, text: [...alarms].join(" · "), open: alarm ? () => openSearchEvent(alarm) : details });
    const readings = [];
    for (const key of ["cpu", "ram", "swap"]) {
      const value = metric(node, key);
      if (Number.isFinite(value) && value >= criticalPercent) readings.push(key.toUpperCase() + " " + format.format(value) + "%");
    }
    if (readings.length) issues.push({ name, text: readings.join(" · "), error: true, open: details });
  }
  for (const row of removed) {
    if (!instances.has(row.event.object)) {
      issues.push({ name: row.target.name, text: t("eventQueueRemoved") + " · " + shortNode(row.target.related.name),
        open: () => openSearchEvent(row) });
    }
  }
  return issues;
}

function render() {
  if (overview.hidden) return;
  const { events, statusKey, loaded } = overviewFeed();
  const { nodes, queues, loading, queueFailed } = overviewSnapshots();
  const note = statusKey ? t(statusKey) : loaded ? "" : t("catalogLoading");
  if (!recent.closest("section").hidden) recentEvents(events, note);
  if (problems.closest("section").hidden) return;
  const issues = diagnostics(statusKey ? [] : events, nodes, queues);
  for (const [kind, snapshot, failed] of [["nodes", nodes, false], ["queues", queues?.slot_snapshot, queueFailed]]) {
    if (failed || snapshot?.stale || (!snapshot?.updated_at && !loading)) {
      issues.push({ name: t(kind + "Tab"), text: t(snapshot?.updated_at ? "queueResourceStale" : "catalogUnavailable"),
        open: () => document.querySelector('[aria-controls="' + kind + '-view"]').click() });
    }
  }
  issues.sort((a, b) => Number(!!b.error) - Number(!!a.error));
  if (issues.length <= limit) expanded = false;
  dismissTooltipWithin(problems);
  problems.replaceChildren(...issues.slice(0, expanded ? issues.length : limit).map(issue =>
    activityRow(issue.name, eventIndicator(issue.error ? "error" : "warning"), issue.text, issue.open)));
  document.querySelector("#problem-count").textContent = issues.length || (note || loading ? "—" : "0");
  document.querySelector("#problems-note").textContent = note || (issues.length ? "" : t(loading ? "catalogLoading" : "noActiveProblems"));
  more.hidden = issues.length <= limit;
  more.setAttribute("aria-expanded", String(expanded));
  if (!more.hidden) more.textContent = expanded ? t("collapseProblems") : t("searchMore") + " (" + (issues.length - limit) + ")";
}

more.addEventListener("click", () => {
  expanded = !expanded;
  render();
});
overview.addEventListener("snapshotsupdated", render);
overview.addEventListener("feedupdated", render);
document.addEventListener("languagechange", render);
render();
