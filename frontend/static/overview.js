import { allowed } from "./permissions.js";
import { metricValue } from "./metric-value.js";
import { t } from "./i18n.js";
import { formatMemory } from "./memory-size.js";
import { appendTrend, nodeAvailability } from "./node-cards.js";
import { summarizeNodes } from "./node-utilization.js";
import { summarizeSlots } from "./queue-slot-chart.js";
import { usageMeter } from "./usage-meter.js";
import { openClusterHistory } from "./utilization-history.js";
import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";

export const overview = document.querySelector("#overview-view");
const refresh = overview.querySelector("#overview-refresh");
const cards = Object.fromEntries([...overview.querySelectorAll("[data-summary]")].map(card => [card.dataset.summary, card]));
const samples = new Map();

attachTooltip(refresh);
cards.nodes.onclick = () => document.querySelector('[aria-controls="nodes-view"]').click();

function trend(key, snapshot, value, format) {
  const at = Date.parse(snapshot?.updated_at);
  if (!Number.isFinite(at) || snapshot.stale || !Number.isFinite(value)) {
    samples.delete(key);
    return;
  }
  const last = samples.get(key);
  if (last?.at !== at) samples.set(key, { at, value, before: last?.at < at ? last.value : undefined });
  appendTrend(cards[key].querySelector("strong"), samples.get(key).before, value, format);
}

function showAvailability(nodes, snapshot, number) {
  const card = cards.nodes;
  const counts = { up: 0, limited: 0, down: 0 };
  for (const node of nodes) counts[nodeAvailability(node.queues, false)]++;
  card.disabled = !snapshot;
  card.querySelector("strong").textContent = snapshot ? number.format(nodes.length) : "—";
  const bar = card.querySelector(".overview-bar");
  const legend = card.querySelector(".overview-count");
  bar.replaceChildren();
  legend.replaceChildren();
  if (!snapshot?.updated_at) {
    samples.delete("nodes");
    return;
  }
  for (const [state, label] of [["up", "nodeAvailabilityUp"], ["limited", "nodeAvailabilityLimited"], ["down", "nodeAvailabilityDown"]]) {
    const part = document.createElement("span");
    part.className = "node-status-dot";
    part.dataset.state = state;
    const item = document.createElement("span");
    const count = document.createElement("b");
    count.append(part.cloneNode(), number.format(counts[state]));
    item.append(t(label) + " ", count);
    legend.append(item);
    part.style.flexGrow = counts[state];
    bar.append(part);
  }
  trend("nodes", snapshot, nodes.length, number);
}

export function renderOverview(nodeSnapshot, queueSummary, nodeStatus, queueStatus) {
  dismissTooltipWithin(overview);
  const language = document.documentElement.lang;
  const number = new Intl.NumberFormat(language, { maximumFractionDigits: 1 });
  const percent = new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 });
  const nodes = nodeSnapshot?.nodes ?? [];
  const queues = queueSummary?.queues ?? [];
  showAvailability(nodes, nodeSnapshot, number);
  const metrics = { ...summarizeNodes(nodes), slots: summarizeSlots(queues) };
  for (const [key, { used, total, reported }] of Object.entries(metrics)) {
    const card = cards[key];
    const slots = key === "slots";
    const snapshot = slots ? queueSummary?.slot_snapshot : nodeSnapshot;
    const items = slots ? queues : nodes;
    const ratio = total > 0 ? used / total : undefined;
    card.querySelector("strong").replaceChildren(metricValue(ratio == null ? "—" : percent.format(ratio)));
    trend(key, snapshot, ratio, percent);
    const value = n => key === "ram" ? formatMemory(n, number) : number.format(n);
    const label = key === "ram" ? "nodeMemoryUsage" : slots ? "queueOverviewSlotCount" : "nodeOverviewCPUCount";
    const count = reported ? t(label, { used: value(used), total: value(total) }) : "—";
    card.querySelector(".overview-count").textContent = count;
    const meter = usageMeter(used, total, count);
    card.querySelector(".overview-bar").replaceChildren(...(meter ? [meter] : []));
    const coverage = card.querySelector("small");
    coverage.hidden = reported === items.length;
    coverage.textContent = t(slots ? "queueOverviewSlotCoverage" : "queueResourceCoverage", {
      known: number.format(reported), reported: number.format(reported), total: number.format(items.length),
    });
    card.disabled = !allowed("metrics.read") || !items.length;
    card.onclick = () => openClusterHistory(card, slots ? "queue_slots" : "node_" + key, items,
      slots ? undefined : { nodes: new Map(nodes.map(node => [node.name, node])),
        updated_at: nodeSnapshot.updated_at, stale: nodeSnapshot.stale });
  }
  for (const [kind, status, snapshot] of [["nodes", nodeStatus, nodeSnapshot], ["queues", queueStatus, queueSummary?.slot_snapshot]]) {
    const line = overview.querySelector("#overview-" + kind + "-status");
    line.textContent = t(kind + "Tab") + " · " + (status || t("catalogLoading"));
    line.classList.toggle("overview-stale", Boolean(snapshot?.stale));
  }
}
