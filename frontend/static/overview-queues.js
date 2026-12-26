import { allowed } from "./permissions.js";
import { metricValue } from "./metric-value.js";
import { t } from "./i18n.js";
import { isFavorite } from "./favorites.js";
import { appendTrend, queueName, queueStatus } from "./node-cards.js";
import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";
import { usageLevel } from "./usage-meter.js";
import { openClusterHistory } from "./utilization-history.js";

const list = document.querySelector("#queue-load-list");
const more = document.querySelector("#more-queues");
const limit = 5;
let expanded = false;
let latest;
let previous;

document.querySelector("#overview-all-queues").onclick = () => document.querySelector('[aria-controls="queues-view"]').click();

function element(tag, className, text = "") {
  const item = document.createElement(tag);
  item.className = className;
  item.textContent = text;
  if (tag === "button") item.type = "button";
  return item;
}

function instanceStates(snapshot) {
  const states = new Map();
  if (!snapshot?.updated_at || snapshot.stale) return states;
  for (const node of snapshot.nodes) {
    for (const instance of node.queues) {
      if (instance.state == null) continue;
      const name = queueName(instance);
      if (!states.has(name)) states.set(name, new Map());
      const counts = states.get(name);
      const state = instance.state === "-" ? "" : instance.state;
      counts.set(state, (counts.get(state) ?? 0) + 1);
    }
  }
  return states;
}

function statusIcon(counts) {
  if (!counts) return element("span", "load-state", "—");
  const codes = [...counts.keys()].join("");
  const icon = /[Eu]/.test(codes) ? "icon-times-circle" : codes ? "icon-exclamation-triangle" : "icon-check-circle";
  const state = element("span", "load-state semantic-icon " + icon);
  state.setAttribute("role", "img");
  state.tabIndex = 0;
  state.setAttribute("aria-label", [...counts].map(([code, n]) => queueStatus(code) + " × " + n).join(" · "));
  attachTooltip(state, { onClick: true });
  return state;
}

function loadButton(queue, ratio, percent) {
  const button = element("button", "load-history");
  const track = element("span", "usage-meter");
  const value = element("strong", "");
  value.append(metricValue(ratio == null ? "—" : percent.format(ratio)));
  const reserved = queue.slots?.reserved_slots;
  if (ratio != null) {
    track.dataset.usage = usageLevel(ratio);
    const used = element("span", "load-used");
    used.style.width = Math.min(100, ratio * 100) + "%";
    track.append(used);
    if (reserved > 0) {
      const part = element("span", "load-reserved");
      part.style.width = reserved / queue.slots.total_slots * 100 + "%";
      track.append(part);
    }
    appendTrend(value, previous?.get(queue.name), ratio, percent);
  }
  const label = t("queueHistoryHeading") + " · " + queue.name;
  const content = reserved == null ? "" : t("queueReservedSlots") + " · " + reserved;
  button.setAttribute("aria-label", [label, value.firstChild?.textContent, content].filter(Boolean).join(" · "));
  attachTooltip(track, { label, content });
  button.disabled = !allowed("metrics.read");
  button.onclick = () => openClusterHistory(button, "queue_slots", [queue]);
  button.append(track, value);
  return button;
}

export function renderQueueLoad(nodes, summary, status, openDetails) {
  const rows = (summary?.queues ?? []).map(queue => {
    const slots = queue.slots;
    const ratio = slots?.total_slots > 0 && Number.isFinite(slots.used_slots) ? slots.used_slots / slots.total_slots : null;
    return { queue, ratio };
  });
  rows.sort((a, b) => (b.ratio ?? -1) - (a.ratio ?? -1) || a.queue.name.localeCompare(b.queue.name));
  const snapshot = summary?.slot_snapshot;
  const at = Date.parse(snapshot?.updated_at);
  if (!Number.isFinite(at) || snapshot.stale) {
    latest = previous = undefined;
  } else if (latest?.at !== at) {
    previous = latest?.at < at ? latest.values : undefined;
    latest = { at, values: new Map(rows.map(({ queue, ratio }) => [queue.name, ratio])) };
  }
  const states = instanceStates(nodes);
  const percent = new Intl.NumberFormat(document.documentElement.lang, { style: "percent", maximumFractionDigits: 1 });
  const labels = ["queue", "queueOverviewSlots", "overviewUsed", "overviewAvailable", "queueJobCount", "status"];
  function draw() {
    dismissTooltipWithin(list);
    more.hidden = rows.length <= limit;
    more.textContent = t(expanded ? "collapseProblems" : "searchMore");
    more.setAttribute("aria-expanded", String(expanded));
    if (!rows.length) {
      list.textContent = status || t("queueUsageUnavailable");
      return;
    }
    const header = element("div", "load-row load-labels");
    header.append(...labels.map(key => element("span", "", t(key))));
    list.replaceChildren(header);
    for (const { queue, ratio } of rows.slice(0, expanded ? rows.length : limit)) {
      const row = element("div", "load-row");
      const name = element("button", "load-name", queue.name);
      if (isFavorite("queue", queue.name)) name.prepend(element("span", "semantic-icon icon-star"));
      name.onclick = () => openDetails(queue, name);
      row.append(name, loadButton(queue, ratio, percent));
      const slots = queue.slots;
      const values = [slots ? slots.used_slots + " / " + slots.total_slots : "—", slots?.available_slots, queue.jobs?.count];
      values.forEach((value, i) => {
        const cell = element("span", "load-count", value ?? "—");
        cell.prepend(element("small", "", t(labels[i + 2])));
        row.append(cell);
      });
      row.append(statusIcon(states.get(queue.name)));
      list.append(row);
    }
  }
  more.onclick = () => {
    expanded = !expanded;
    draw();
  };
  draw();
}
