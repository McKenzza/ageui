import { allowed } from "./permissions.js";
import { eventLevel, eventTypes } from "./event-types.js";
import { shortNode } from "./host-name.js";
import { t } from "./i18n.js";
import { dateFormat } from "./time-zone.js";
import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";

const levels = ["info", "recovery", "warning", "error"];
// Bound work on busy clusters, even for a 90-day history.
export async function loadChartEvents(range, parent) {
  if (!allowed("events.read")) return { events: [], note: "" };
  const events = [];
  const query = new URLSearchParams({ view: "search", ...range });
  const signal = AbortSignal.any([parent, AbortSignal.timeout(10000)]);
  try {
    for (let page = 0; page < 5; page++) {
      const response = await fetch("/api/events?" + query, { signal });
      if (!response.ok) throw new Error("events unavailable");
      const result = await response.json();
      events.push(...result.events);
      if (!result.next_cursor) return { events, note: result.memory_only ? "eventsMemory" : "" };
      query.set("cursor", result.next_cursor);
    }
    return { events, note: "chartEventsPartial" };
  } catch {
    return { events, note: events.length ? "chartEventsPartial" : "eventsLoadFailed" };
  }
}

function matches(kind, names, allNames) {
  const aliases = new Map();
  if (kind === "node") {
    for (const name of allNames) {
      const key = shortNode(name);
      aliases.set(key, aliases.has(key) ? null : name);
    }
  }
  return event => {
    const type = eventTypes[event.kind]?.[0];
    if (type !== "queue" && type !== "node") return false;
    const [queue, host] = event.object.split("@");
    if (kind === "queue") return type === "queue" && names.has(queue);
    const node = type === "node" ? event.object : host;
    return node && (names.has(node) || names.has(aliases.get(node)));
  };
}

function markerObject(event) {
  const type = eventTypes[event.kind]?.[0];
  if (type === "node") return shortNode(event.object);
  if (type === "queue") {
    const [queue, host] = event.object.split("@", 2);
    if (host) return queue + "@" + shortNode(host);
  }
  return event.object;
}

function marker(group, area, time) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "chart-event-marker event-indicator";
  button.dataset.level = levels[group.level];
  button.style.left = group.x + "px";
  button.style.top = area.top - 13 + "px";
  button.style.setProperty("--line-height", area.height + "px");
  const count = group.events.length;
  button.textContent = count > 99 ? "99+" : count > 1 ? count : ["i", "✓", "!", "×"][group.level];
  const lines = group.events.slice(0, 4).map(event => {
    const change = event.before || event.after ? ` · ${event.before || "–"} → ${event.after || "–"}` : "";
    return `${time.format(new Date(event.at))} · ${markerObject(event)}\n${t(eventTypes[event.kind][1])}${change}`;
  });
  if (count > lines.length) lines.push("+" + (count - lines.length));
  const content = lines.join("\n");
  button.setAttribute("aria-label", content);
  attachTooltip(button, { label: t("eventsTab") + " · " + count, content, onClick: true });
  return button;
}

function clear(layer) {
  dismissTooltipWithin(layer);
  layer.replaceChildren();
}

export function chartEvents(kind, selected, allNames, read) {
  const id = kind === "cluster" ? "cluster-events" : "chart-events";
  const layer = document.getElementById(id);
  const toggle = document.getElementById(id + "-toggle");
  const note = document.getElementById(id + "-note");
  return {
    id: "chartEvents",
    afterInit(chart) {
      toggle.parentElement.hidden = false;
      toggle.onchange = () => chart.update("none");
    },
    afterUpdate(chart) {
      clear(layer);
      const result = read();
      note.textContent = toggle.checked && result?.note ? t(result.note) : "";
      if (!toggle.checked || !result) return;
      const visible = new Set();
      chart.data.datasets.forEach(({ nodeName }, i) => {
        if (chart.isDatasetVisible(i)) visible.add(nodeName);
      });
      if (!visible.size) return;
      const relevant = kind === "cluster"
        ? event => Boolean(eventTypes[event.kind])
        : matches(kind, selected ?? visible, allNames);
      const axis = chart.scales.x;
      const groups = [];
      for (const event of result.events) {
        const at = Date.parse(event.at) / 1000;
        if (!(at >= axis.min && at <= axis.max) || !relevant(event)) continue;
        const x = axis.getPixelForValue(at);
        let group = groups.at(-1);
        if (!group || Math.abs(group.x - x) >= 26) {
          group = { x, events: [], level: 0 };
          groups.push(group);
        }
        group.events.push(event);
        group.level = Math.max(group.level, levels.indexOf(eventLevel(event)));
      }
      const time = dateFormat(document.documentElement.lang, { dateStyle: "short", timeStyle: "medium" });
      for (const group of groups.reverse()) layer.append(marker(group, chart.chartArea, time));
    },
    afterDestroy() {
      clear(layer);
      toggle.onchange = null;
      toggle.parentElement.hidden = true;
      note.textContent = "";
    },
  };
}
