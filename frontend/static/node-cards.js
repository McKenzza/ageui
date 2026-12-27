import { can } from "./permissions.js";
import { profile } from "./time-zone.js";
import { observeNodeCards } from "./node-sparklines.js";
import { dismissOnBackdrop } from "./dialog-backdrop.js";
import { rememberView } from "./recent-views.js";
import { favoriteButton, favoriteOrder } from "./favorites.js";
import { complexLabel } from "./complex-help.js";
import { updateFilterOptions } from "./filter-picker.js";
import { t } from "./i18n.js";
import { memoryBytes } from "./memory-size.js";
import { renderNodeUtilization } from "./node-utilization.js";
import { createNodeTopologyView } from "./node-topology.js";
import { shortNode } from "./host-name.js";
import { attachTooltip, dismissTooltipWithin, tooltipLabel } from "./tooltip.js";
import { usageLevel, usageMeter } from "./usage-meter.js";

const queueStates = {
  a: "nodeQueueAlarm", A: "nodeQueueSuspendAlarm", C: "suspended",
  c: "nodeQueueAmbiguous", d: "nodeQueueDisabled", D: "nodeQueueDisabled",
  E: "error", o: "nodeQueueOrphaned", P: "nodeQueuePreempted",
  s: "suspended", S: "suspended", u: "nodeQueueUnreachable",
};

export function queueStatus(state) {
  if (state == null) return "—";
  if (!state) return t("nodeQueueEnabled");
  return [...new Set([...state].map(code => queueStates[code] ? t(queueStates[code]) : code))].join(" · ");
}

export function queueName(queue) {
  return queue.name.split("@")[0];
}

function complexSortValue(value) {
  const text = value?.trim();
  if (!text || /^(?:NONE|-NA-|-)$/i.test(text)) return undefined;
  const ratio = /^(\d+(?:\.\d+)?)\s*\/\s*(\d+(?:\.\d+)?)$/.exec(text);
  if (ratio && Number(ratio[2]) > 0) return Number(ratio[1]) / Number(ratio[2]);
  const numeric = Number(text);
  return memoryBytes(text) ?? (Number.isFinite(numeric) ? numeric : text);
}

function nodeLoadAverage(node) {
  if (node.load == null || node.load === "") return undefined;
  const load = Number(node.load);
  return Number.isFinite(load) ? load : undefined;
}

function utilization(node, field) {
  const ratio = (used, total) => Number.isFinite(used) && total > 0 ? used / total : undefined;
  switch (field) {
    case "cpu_percent": return ratio(node.cpu_percent, 100);
    case "load_average": return ratio(nodeLoadAverage(node), node.processors);
    case "slot_utilization": return ratio(sumQueueSlots(node.queues, "used_slots"), sumQueueSlots(node.queues, "total_slots"));
    case "ram_utilization": return ratio(memoryBytes(node.memory_used), memoryBytes(node.memory_total));
    case "swap_utilization": return ratio(memoryBytes(node.complexes?.swap_used), memoryBytes(node.complexes?.swap_total));
  }
}

export function appendTrend(target, before, now, format, activate) {
  if (!Number.isFinite(before) || !Number.isFinite(now) || before < 0 || now < 0) return;
  const previous = format.format(before);
  const current = format.format(now);
  if (previous === current) return;
  const arrow = document.createElement("span");
  arrow.className = "node-trend";
  arrow.textContent = now > before ? "↑" : "↓";
  const label = previous + " → " + current;
  arrow.setAttribute("role", "img");
  arrow.setAttribute("aria-label", label);
  attachTooltip(arrow, { label });
  if (activate) arrow.addEventListener("click", activate);
  target.append(arrow);
}

function filteredNodes(panel, nodes, language, queuePicker) {
  const collator = new Intl.Collator(language);
  const architectureFilter = panel.querySelector("#node-architecture-filter");
  queuePicker.update(nodes.flatMap(node => node.queues.map(queueName)));
  updateFilterOptions(architectureFilter, nodes.map(node => node.architecture), collator);

  const search = panel.querySelector("#node-name-search").value.trim().toLowerCase();
  const names = search.includes(",") ? new Set(search.split(",").map(name => name.trim()).filter(Boolean)) : null;
  const matches = name => names ? names.has(name.toLowerCase()) || names.has(shortNode(name).toLowerCase())
    : name.toLowerCase().includes(search);
  const selectedQueues = queuePicker.selected;
  const architecture = architectureFilter.value;
  return nodes.filter(node => matches(node.name) &&
    (!architecture || node.architecture === architecture))
    .map(node => selectedQueues.size
      ? { ...node, queues: node.queues.filter(item => selectedQueues.has(queueName(item))) }
      : node)
    .filter(node => !selectedQueues.size || node.queues.length);
}

function nodeSorter(panel, language, availabilityByName) {
  const collator = new Intl.Collator(language);
  const field = panel.querySelector("#node-sort-by").value;
  const complex = field.startsWith("extra:") ? field.slice(6) : "";
  const compareValues = complex ? new Intl.Collator(language, { numeric: true }).compare : collator.compare;
  const direction = panel.querySelector("#node-sort-order").value === "desc" ? -1 : 1;
  const valueFor = node => {
    if (complex) return complexSortValue(node.extra_resources?.[complex]?.value);
    switch (field) {
      case "status": return availabilityRank[availabilityByName.get(node.name)];
      case "queue": return node.queues.map(queueName).sort(collator.compare)[0];
      case "load_average": return nodeLoadAverage(node);
      case "processors": return node.processors ?? undefined;
      case "cpu_percent": return node.cpu_percent ?? undefined;
      case "used_slots": return sumQueueSlots(node.queues, "used_slots");
      case "slot_utilization":
      case "ram_utilization":
      case "swap_utilization": return utilization(node, field);
      case "swap_total": return memoryBytes(node.complexes?.swap_total);
      case "swap_used": return memoryBytes(node.complexes?.swap_used);
      case "memory_total": return memoryBytes(node.memory_total);
      case "memory_free": return memoryBytes(node.m_mem_free?.value);
      default: return shortNode(node.name);
    }
  };

  return nodes => nodes
    .map(node => ({ node, value: valueFor(node) }))
    .sort((a, b) => {
      const priority = favoriteOrder("node", a.node.name, b.node.name);
      if (priority) return priority;
      const byName = collator.compare(a.node.name, b.node.name);
      if (a.value === undefined) return b.value === undefined ? byName : 1;
      if (b.value === undefined) return -1;
      const aNumeric = typeof a.value === "number";
      const bNumeric = typeof b.value === "number";
      if (aNumeric !== bNumeric) return aNumeric ? -1 : 1;
      const comparison = aNumeric ? a.value - b.value : compareValues(a.value, b.value);
      return direction * comparison || byName;
    }).map(entry => entry.node);
}

const details = document.querySelector("#node-details");
const detailsHeading = document.querySelector("#node-details-heading");
const detailsContent = document.querySelector("#node-details-content");
let openNode;
let detailsReturnFocus;
let nodeTopologyView;

export function nodeAvailability(queues, stale) {
  if (stale || queues.length === 0) return "limited";
  if (queues.every(queue => /[cCdDEosuS]/.test(queue.state ?? ""))) return "down";
  if (queues.every(queue => queue.state === "" && queue.used_slots != null &&
      queue.total_slots != null && queue.used_slots < queue.total_slots)) return "up";
  return "limited";
}

export const availabilityRank = { down: 0, limited: 1, up: 2 };

const availabilityLabels = {
  up: "nodeAvailable", limited: "nodeLimited", down: "nodeUnavailable",
};

export function nodeMemoryText(node) {
  if (node.memory_used == null && node.memory_total == null) return "—";
  return t("nodeMemoryUsage", { used: node.memory_used ?? "—", total: node.memory_total ?? "—" });
}

export function cpuText(node, language) {
  return node.cpu_percent == null ? "—" :
    new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 }).format(node.cpu_percent / 100);
}

function sumQueueSlots(queues, field) {
  if (!queues.length || queues.some(queue => queue[field] == null)) return undefined;
  return queues.reduce((sum, queue) => sum + queue[field], 0);
}

function slotsInUseWithZeroCapacity(queue) {
  return queue.total_slots === 0 && queue.used_slots > 0;
}

function appendSlotWarning(row) {
  const warning = document.createElement("span");
  warning.className = "node-slot-warning";
  warning.textContent = t("nodeSlotsInUseWithZeroCapacity");
  row.append(warning);
}

function nodeMetricList(rows) {
  const metrics = document.createElement("dl");
  metrics.className = "node-metrics complex-metrics";
  for (const [label, value, resource, source] of rows) {
    const term = document.createElement("dt");
    const definition = document.createElement("dd");
    const text = label ? t(label) : undefined;
    term.append(source ? tooltipLabel(resource, resource, source) : resource ? complexLabel(resource, text) : text);
    definition.textContent = value;
    metrics.append(term, definition);
  }
  return metrics;
}

function extraResourceRows(resources, language) {
  const areas = { g: "nodeResourceGlobal", h: "nodeResourceHost", q: "nodeResourceQueue" };
  const types = { l: "nodeResourceLoad", f: "nodeResourceFixed", c: "nodeResourceConsumable" };
  const collator = new Intl.Collator(language);
  return Object.entries(resources ?? {}).sort(([a], [b]) => collator.compare(a, b)).map(([name, { value, scope }]) => {
    const [area, type] = (scope ?? "").toLowerCase();
    const source = [areas[area], types[type]].filter(Boolean).map(key => t(key)).join(" · ");
    return [null, scope ? `${value} · ${scope}` : value, name, source];
  });
}

function nodeQueueList(entries, numberOrDash) {
  const queues = document.createElement("ul");
  queues.className = "node-queues";
  for (const queue of entries) {
    const row = document.createElement("li");
    const name = document.createElement("strong");
    name.textContent = queueName(queue);
    const description = document.createElement("span");
    const counts = t("nodeQueueSlots", {
      used: numberOrDash(queue.used_slots),
      reserved: numberOrDash(queue.reserved_slots),
      total: numberOrDash(queue.total_slots),
    });
    description.textContent = `${queueStatus(queue.state)} · ${counts}`;
    row.append(name, description);
    const meter = usageMeter(queue.used_slots, queue.total_slots, `${name.textContent}: ${counts}`, { showZeroCapacity: true });
    if (meter) row.append(meter);
    if (slotsInUseWithZeroCapacity(queue)) appendSlotWarning(row);
    queues.append(row);
  }
  return queues;
}

function numaMemory(complexes, language) {
  const indices = new Set();
  for (const name of Object.keys(complexes)) {
    const match = /^m_mem_(?:used|free|total)_n(\d+)$/.exec(name);
    if (match) indices.add(match[1]);
  }
  if (!indices.size) return null;
  const list = document.createElement("ul");
  list.className = "numa-memory";
  const percent = new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 });
  for (const index of [...indices].sort((a, b) => Number(a) - Number(b))) {
    const item = document.createElement("li");
    const title = document.createElement("strong");
    title.textContent = `NUMA ${index}`;
    const used = complexes[`m_mem_used_n${index}`];
    const total = complexes[`m_mem_total_n${index}`];
    const free = complexes[`m_mem_free_n${index}`];
    const value = document.createElement("span");
    const parts = [];
    if (used || total) parts.push(`${used ?? "—"} / ${total ?? "—"}`);
    const usedBytes = memoryBytes(used);
    const totalBytes = memoryBytes(total);
    const meter = usageMeter(usedBytes, totalBytes, title.textContent);
    if (meter) parts.push(percent.format(usedBytes / totalBytes));
    if (free) parts.push(`${t("complexFreeRAM")} ${free}`);
    value.textContent = parts.join(" · ");
    item.append(title, value);
    if (meter) item.append(meter);
    list.append(item);
  }
  return list;
}

function loadDetails(complexes, language, average) {
  const minutes = new Intl.NumberFormat(language, { style: "unit", unit: "minute" });
  const rows = [["short", 1], ["medium", 5], ["long", 15]].map(([period, count]) => [
    complexLabel(`load_${period}`, minutes.format(count)),
    complexes[`load_${period}`] ?? (period === "medium" ? average : undefined),
    complexes[`np_load_${period}`] ?? (period === "medium" ? complexes.np_load_avg : undefined),
  ]).filter(([, load, normalized]) => load || normalized);
  if (!rows.length) return null;
  const table = document.createElement("table");
  table.className = "node-load-table";
  const header = table.createTHead().insertRow();
  for (const label of ["loadInterval", "nodeLoad", "complexNormalizedLoad"]) {
    const cell = document.createElement("th");
    cell.scope = "col";
    cell.textContent = t(label);
    header.append(cell);
  }
  const body = table.createTBody();
  for (const values of rows) {
    const row = body.insertRow();
    for (const value of values) row.insertCell().append(value ?? "—");
  }
  return table;
}

function renderNodeDetails(node, snapshot) {
  detailsHeading.textContent = shortNode(node.name);
  document.querySelector("#manage-node").hidden = !(node.queues?.length && profile?.adminQueueActions && can("nodes.manage"));
  const language = document.documentElement.lang;
  const number = new Intl.NumberFormat(language);
  const numberOrDash = value => value == null ? "—" : number.format(value);
  const load = node.load && Number(node.load);
  const complexes = node.complexes ?? {};
  const available = node.m_mem_free;
  const resources = names => names.filter(name => complexes[name] != null).map(name => [null, complexes[name], name]);
  const previous = details.open
    ? new Map([...detailsContent.querySelectorAll("details")].map(group => [group.dataset.nodeDetailGroup, group.open]))
    : new Map();
  const focused = document.activeElement.matches("#node-details-content summary")
    ? document.activeElement.parentElement.dataset.nodeDetailGroup : undefined;
  const focusedCore = nodeTopologyView.element.contains(document.activeElement)
    ? document.activeElement.dataset.topologyCore : undefined;

  const overview = document.createElement("section");
  const heading = document.createElement("h3");
  heading.textContent = t("nodeDetailOverview");
  overview.append(heading, nodeMetricList([
    ["status", t(availabilityLabels[nodeAvailability(node.queues, snapshot.stale || !snapshot.updated_at)])],
    ["nodeCPU", cpuText(node, language), "cpu"],
    ["nodeRAM", nodeMemoryText(node), "mem_used"],
    ["nodeLoad", Number.isFinite(load) ? number.format(load) : "—", "load_avg"],
  ]));

  const group = (name, label, content, openByDefault = false) => {
    const container = document.createElement("details");
    container.className = "node-detail-group";
    container.dataset.nodeDetailGroup = name;
    container.open = previous.get(name) ?? openByDefault;
    const title = document.createElement("summary");
    title.textContent = t(label);
    container.append(title, content);
    return container;
  };
  const sections = [overview];
  const queues = document.createElement("section");
  queues.className = "node-detail-group";
  queues.dataset.nodeDetailGroup = "queues";
  const queuesHeading = document.createElement("h3");
  queuesHeading.textContent = t("nodeDetailQueues");
  queues.append(queuesHeading);
  if (node.queues.length) queues.append(nodeQueueList(node.queues, numberOrDash));
  else {
    const empty = document.createElement("p");
    empty.className = "queue-overview-note";
    empty.textContent = t("nodeDetailNoQueues");
    queues.append(empty);
  }
  sections.push(queues);
  const extras = extraResourceRows(node.extra_resources, language);
  if (extras.length) sections.push(group("extra", "nodeDetailExtraResources", nodeMetricList(extras), true));
  const processor = group("cpu", "nodeDetailCPU", nodeMetricList([
    ["nodeArchitecture", node.architecture ?? "—", "arch"],
    ["nodeProcessors", numberOrDash(node.processors), "num_proc"],
    ...resources(["m_socket", "m_core", "m_thread", "m_gpu", "m_numa_nodes",
      "m_cache_l1", "m_cache_l2", "m_cache_l3", "display_win_gui"]),
  ]), true);
  nodeTopologyView.update(snapshot.updated_at);
  processor.append(nodeTopologyView.element);
  sections.push(processor, group("memory", "nodeDetailMemory", nodeMetricList([
    ...resources(["mem_free"]),
    ["nodeSchedulerMemory", available ? [available.value, available.scope].filter(Boolean).join(" · ") : "—", "m_mem_free"],
    ...resources(["m_mem_total", "m_mem_used", "swap_total", "swap_used", "swap_free",
      "swap_rsvd", "swap_rate", "virtual_total", "virtual_used", "virtual_free"]),
  ])));
  const numa = numaMemory(complexes, language);
  if (numa) sections.push(group("numa", "nodeDetailNUMA", numa));
  const loads = loadDetails(complexes, language, node.load);
  if (loads) sections.push(group("load", "nodeDetailLoad", loads));
  const docker = resources(["docker", "docker_version", "docker_api_version", "docker_images"]);
  if (docker.length) sections.push(group("docker", "nodeDetailDocker", nodeMetricList(docker)));

  dismissTooltipWithin(detailsContent);
  detailsContent.replaceChildren(...sections);
  if (focused) detailsContent.querySelector(`[data-node-detail-group="${focused}"] summary`)?.focus({ preventScroll: true });
  if (focusedCore) nodeTopologyView.element.querySelector(`[data-topology-core="${focusedCore}"]`)?.focus({ preventScroll: true });
}

export function showNodeDetails(node, snapshot, returnFocus) {
  openNode = node.name;
  details.returnValue = "";
  details.dataset.object = node.name;
  detailsReturnFocus = returnFocus;
  nodeTopologyView = createNodeTopologyView(node.name);
  renderNodeDetails(node, snapshot);
  details.showModal();
  rememberView("nodes", node);
}

dismissOnBackdrop(details);
details.addEventListener("close", () => {
  if (details.open || !openNode) return;
  if (details.returnValue !== "events") {
    const button = document.querySelector(`.node-card-trigger[data-node-name="${CSS.escape(openNode)}"]`);
    const target = detailsReturnFocus?.();
    (target ?? button ?? document.querySelector("#node-name-search")).focus({ preventScroll: !!target });
  }
  openNode = undefined;
  detailsReturnFocus = undefined;
  nodeTopologyView.close();
  nodeTopologyView = undefined;
});

function nodeGroups(nodes, field, availability, language, sortNodes) {
  if (!field) return [{ nodes }];
  const groups = new Map();
  function add(value, node) {
    if (!groups.has(value)) groups.set(value, []);
    groups.get(value).push(node);
  }
  for (const node of nodes) {
    if (field === "queue") {
      const byQueue = new Map();
      for (const queue of node.queues) {
        const name = queueName(queue);
        if (!byQueue.has(name)) byQueue.set(name, []);
        byQueue.get(name).push(queue);
      }
      for (const [name, queues] of byQueue) add(name, { ...node, queues });
      if (!byQueue.size) add(null, node);
    } else if (field === "status") {
      add(availability.get(node.name), node);
    } else {
      const value = field === "architecture" ? node.architecture : node.extra_resources?.[field.slice(6)]?.value;
      const name = value?.trim();
      add(!name || /^(?:NONE|-NA-|-)$/i.test(name) ? null : name, node);
    }
  }
  const compare = new Intl.Collator(language, { numeric: true }).compare;
  return [...groups.keys()].sort((a, b) => {
    if (a === null || b === null) return a === null ? 1 : -1;
    return field === "status" ? availabilityRank[a] - availabilityRank[b] : compare(a, b);
  }).map(value => ({
    key: JSON.stringify([field, value]),
    label: field === "status" ? t(availabilityLabels[value]) : value ?? t("heatMissing"),
    nodes: field === "queue" ? sortNodes(groups.get(value)) : groups.get(value),
  }));
}

function groupHeading(group, table, number, selection) {
  const row = document.createElement(table ? "tr" : "li");
  row.className = "node-group-heading";
  const toggle = document.createElement("button");
  toggle.type = "button";
  toggle.dataset.nodeGroup = group.key;
  toggle.setAttribute("aria-expanded", String(!group.collapsed));
  const count = document.createElement("span");
  count.textContent = number.format(group.nodes.length);
  toggle.append(group.label, count);
  if (table) {
    const cell = document.createElement("th");
    cell.append(toggle);
    row.append(cell);
  } else row.append(toggle);
  if (profile?.adminBatch && can("nodes.manage")) {
    const check = document.createElement("input");
    check.type = "checkbox";
    check.checked = group.nodes.every(node => selection.selected.has(node.name));
    check.indeterminate = !check.checked && group.nodes.some(node => selection.selected.has(node.name));
    check.setAttribute("aria-label", t("selectNodes") + " · " + group.label);
    check.onchange = () => selection.selectGroup(group.nodes);
    toggle.parentElement.prepend(check);
  }
  return row;
}

function nodeTable(panel, rows, extras) {
  const wrap = document.createElement("li");
  wrap.className = "panel node-table-wrap";
  const table = document.createElement("table");
  table.className = "node-table";
  const header = table.createTHead().insertRow();
  const sort = panel.querySelector("#node-sort-by").value;
  const ascending = panel.querySelector("#node-sort-order").value === "asc";
  for (const [field, label] of [
    ["name", t("nodeName")], ["status", t("status")], ["cpu_percent", "CPU"],
    ["ram_utilization", "RAM"], ["slot_utilization", t("nodeSlotUsage")],
    ["load_average", "LA"], ["swap_utilization", "Swap"], ["queue", t("queueSortName")],
    ...extras.map(key => ["extra:" + key, key]),
  ]) {
    const th = document.createElement("th");
    th.scope = "col";
    const button = document.createElement("button");
    button.type = "button";
    button.dataset.nodeSort = field;
    button.textContent = label;
    if (field === sort) {
      th.setAttribute("aria-sort", ascending ? "ascending" : "descending");
      button.textContent += ascending ? " ↑" : " ↓";
    }
    th.append(button);
    header.append(th);
  }
  for (const row of rows) {
    if (row.classList.contains("node-group-heading")) row.firstChild.colSpan = header.cells.length;
  }
  table.createTBody().append(...rows);
  wrap.append(table);
  return wrap;
}

export function renderNodeCards(panel, snapshot, queuePicker, selectedAvailability, selectedMetrics, selection, previousNodes, collapsedGroups) {
  const language = document.documentElement.lang;
  const number = new Intl.NumberFormat(language);
  const loadNumber = new Intl.NumberFormat(language, { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  const extras = [...selectedMetrics].filter(name => name.startsWith("extra:")).map(name => name.slice(6));
  const list = panel.querySelector(".cluster-list");
  const fullNodes = new Map(snapshot.nodes.map(node => [node.name, node]));
  const stale = snapshot.stale || !snapshot.updated_at;
  const availabilityByName = new Map(snapshot.nodes.map(node => [node.name, nodeAvailability(node.queues, stale)]));
  const sortNodes = nodeSorter(panel, language, availabilityByName);
  const candidates = sortNodes(filteredNodes(panel, snapshot.nodes, language, queuePicker));
  const matching = selection.only() ? candidates.filter(node => selection.selected.has(node.name)) : candidates;
  const nodes = selectedAvailability.size
    ? matching.filter(node => selectedAvailability.has(availabilityByName.get(node.name)))
    : matching;
  const groupBy = panel.querySelector("#node-group-by").value;
  const groups = nodeGroups(nodes, groupBy, availabilityByName, language, sortNodes);
  for (const group of groups) group.collapsed = collapsedGroups.has(group.key);
  const visible = groupBy ? groups.flatMap(group => group.collapsed ? [] :
    group.nodes.map(node => ({ name: node.name, groupKey: group.key }))) : nodes;
  if (!panel.hidden) {
    const overview = panel.querySelector(".node-overview");
    const counts = { up: 0, limited: 0, down: 0 };
    for (const { name } of matching) counts[availabilityByName.get(name)]++;
    // Count the candidates before applying the status filter so users can switch statuses.
    for (const button of overview.querySelectorAll("[data-node-availability]")) {
      const state = button.dataset.nodeAvailability;
      button.setAttribute("aria-pressed", String(selectedAvailability.has(state)));
      button.querySelector("strong").textContent = number.format(counts[state]);
    }
    const available = selectedAvailability.size
      ? candidates.filter(node => selectedAvailability.has(availabilityByName.get(node.name))) : candidates;
    const selected = selection.update(available, visible);
    renderNodeUtilization(overview, selection.selected.size ? selected : nodes, snapshot);
  }
  panel.querySelector(".node-filter-empty").hidden = !snapshot.nodes.length || nodes.length > 0;
  const view = panel.querySelector('[data-node-view][aria-pressed="true"]').dataset.nodeView;
  const metric = panel.querySelector("#node-heat-metric").value;
  const percent = new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 });
  list.classList.toggle("node-cards", view === "cards");
  list.classList.toggle("node-heatmap", view === "heatmap");
  list.dataset.size = panel.querySelector("#node-heat-size").value;
  function renderNode(node, groupKey) {
    const card = document.createElement(view === "table" ? "tr" : "li");
    card.className = view === "cards" ? "panel node-card" : "node-card";
    const fullNode = fullNodes.get(node.name);
    const availability = availabilityByName.get(node.name);
    const heading = document.createElement("h2");
    const button = document.createElement("button");
    button.type = "button";
    button.className = "node-card-trigger";
    button.dataset.nodeName = node.name;
    if (groupKey) button.dataset.groupKey = groupKey;
    button.setAttribute("aria-haspopup", "dialog");
    button.setAttribute("aria-label", `${shortNode(node.name)} · ${t(availabilityLabels[availability])}`);
    const dot = document.createElement("span");
    dot.className = "node-status-dot";
    dot.dataset.state = availability;
    dot.setAttribute("aria-hidden", "true");
    const name = document.createElement("span");
    name.className = "node-card-name";
    name.textContent = shortNode(node.name);
    button.append(name, dot);
    const check = document.createElement("input");
    check.type = "checkbox";
    check.className = "node-card-select";
    check.checked = selection.selected.has(node.name);
    check.setAttribute("aria-label", t("selectNodes") + " · " + node.name);
    check.addEventListener("click", event => selection.toggle(node.name, event.shiftKey, check.className, groupKey));
    function activate(event) {
      if (event.ctrlKey || event.metaKey || event.shiftKey) selection.toggle(node.name, event.shiftKey, button.className, groupKey);
      else showNodeDetails(fullNode, snapshot, groupKey ? () =>
        list.querySelector(`.node-card-trigger[data-node-name="${CSS.escape(node.name)}"][data-group-key="${CSS.escape(groupKey)}"]`) : undefined);
    }
    button.addEventListener("click", activate);
    const slotsUsed = sumQueueSlots(node.queues, "used_slots");
    const slotsTotal = sumQueueSlots(node.queues, "total_slots");
    const slotText = slotsUsed === undefined && slotsTotal === undefined ? "—" : t("nodeMemoryUsage", {
      used: slotsUsed === undefined ? "—" : number.format(slotsUsed),
      total: slotsTotal === undefined ? "—" : number.format(slotsTotal),
    });
    const favorite = favoriteButton("node", node.name);
    if (groupKey) favorite.dataset.groupKey = groupKey;
    const average = nodeLoadAverage(node);
    const previous = previousNodes?.get(node.name);
    const activateTrend = view === "cards" ? activate : undefined;
    function trend(target, field) {
      if (!previous || stale) return;
      if (field === "load_average" && view !== "heatmap") {
        appendTrend(target, nodeLoadAverage(previous), average, loadNumber, activateTrend);
        return;
      }
      let baseline = previous;
      if (field === "slot_utilization" && groupBy === "queue" && node.queues.length) {
        baseline = { queues: previous.queues.filter(queue => queueName(queue) === queueName(node.queues[0])) };
      } else if (field === "slot_utilization" && queuePicker.selected.size) {
        baseline = { queues: previous.queues.filter(queue => queuePicker.selected.has(queueName(queue))) };
      }
      appendTrend(target, utilization(baseline, field), utilization(node, field), percent, activateTrend);
    }
    const value = average !== undefined ? loadNumber.format(average) : "—";
    if (view === "table") {
      const controls = document.createElement("div");
      controls.className = "node-row-controls";
      controls.append(check, favorite, button);
      card.insertCell().append(controls);
      const usage = field => {
        const ratio = utilization(node, field);
        return ratio == null ? "—" : percent.format(ratio);
      };
      const withUsage = (text, field) => text === "—" ? text : text + " · " + usage(field);
      function metricCell(text, field) {
        const cell = card.insertCell();
        cell.textContent = text;
        trend(cell, field);
      }
      card.insertCell().textContent = t(availability === "limited" ? "nodeAvailabilityLimited" : availabilityLabels[availability]);
      metricCell(usage("cpu_percent"), "cpu_percent");
      metricCell(withUsage(nodeMemoryText(node), "ram_utilization"), "ram_utilization");
      metricCell(withUsage(slotText, "slot_utilization"), "slot_utilization");
      metricCell(value, "load_average");
      metricCell(usage("swap_utilization"), "swap_utilization");
      card.insertCell().textContent = node.queues.map(queueName).join(", ") || "—";
      for (const key of extras) card.insertCell().textContent = node.extra_resources?.[key]?.value ?? "—";
      return card;
    }
    if (view === "heatmap") {
      const ratio = utilization(node, metric);
      card.dataset.heat = availability === "down" ? "down" :
        stale || ratio == null || ratio < 0 ? "missing" : usageLevel(ratio);
      const reading = document.createElement("strong");
      reading.textContent = card.dataset.heat === "down" ? "×" :
        card.dataset.heat === "missing" ? "—" : percent.format(ratio);
      if (card.dataset.heat !== "down" && card.dataset.heat !== "missing") trend(reading, metric);
      button.append(reading);
      const label = button.getAttribute("aria-label");
      const content = ["CPU " + cpuText(node, language),
        "RAM " + nodeMemoryText(node), t("nodeSlotUsage") + " " + slotText, "LA " + value].join("\n");
      button.setAttribute("aria-label", [label, content, reading.textContent].join(" · "));
      attachTooltip(button, { label, content });
      card.append(favorite, button, check);
      return card;
    }
    heading.append(button);
    const header = document.createElement("div");
    header.className = "node-card-header";
    const load = document.createElement("span");
    load.className = "node-card-load";
    const high = average !== undefined && node.processors > 0 && average >= node.processors;
    load.textContent = `LA ${value}`;
    trend(load, "load_average");
    attachTooltip(load, { label: `${t("nodeLoad")} · ${value}` });
    if (high) {
      load.dataset.high = "";
      const warning = document.createElement("span");
      warning.className = "node-card-load-warning";
      warning.textContent = "⚠︎";
      warning.setAttribute("aria-hidden", "true");
      load.prepend(warning);
    }
    header.append(favorite, heading, load, check);
    card.append(header);

    const memory = [
      ["nodeRAM", nodeMemoryText(node), memoryBytes(node.memory_used), memoryBytes(node.memory_total)],
    ];
    if (selectedMetrics.has("swap")) {
      const used = node.complexes?.swap_used;
      const total = node.complexes?.swap_total;
      memory.push(["swap", t("nodeMemoryUsage", { used: used ?? "—", total: total ?? "—" }),
        memoryBytes(used), memoryBytes(total)]);
    }
    for (const [label, value, used, total] of [
      ...memory,
      ["nodeCPU", cpuText(node, language), node.cpu_percent, 100],
      ["nodeSlotUsage", slotText, slotsUsed, slotsTotal],
    ]) {
      if (!selectedMetrics.has(label)) continue;
      const row = document.createElement("div");
      row.className = "node-card-metric";
      if (label === "nodeCPU") row.dataset.spark = "node_cpu";
      if (label === "nodeRAM") row.dataset.spark = "node_ram";
      const caption = document.createElement("span");
      const slots = label === "nodeSlotUsage";
      caption.textContent = label === "nodeRAM" ? "RAM" : label === "swap" ? "Swap" : t(slots ? "slots" : label);
      if (label === "swap") row.classList.add("node-card-swap");
      if (slots) row.classList.add("node-card-slots");
      const text = document.createElement("span");
      text.className = "node-reading";
      text.textContent = value;
      row.append(caption, text);
      const meter = usageMeter(used, total, `${caption.textContent}: ${value}`, { showZeroCapacity: slots || label === "swap" });
      if (meter) {
        meter.style.setProperty("--used-width", (meter.value / meter.max * 100) + "%");
        if (label === "nodeRAM") {
          const amount = document.createElement("span");
          amount.className = "node-ram-amount";
          amount.textContent = value;
          text.textContent = percent.format(used / total);
          row.append(amount);
        }
        if (!slots) trend(text, label === "nodeCPU" ? "cpu_percent" : label === "nodeRAM" ? "ram_utilization" : "swap_utilization");
        row.append(meter);
        if (slots && total > 0) {
          const ratio = document.createElement("span");
          ratio.className = "node-slot-percent";
          ratio.textContent = percent.format(used / total);
          trend(ratio, "slot_utilization");
          row.append(ratio);
        }
      }
      if (label === "nodeSlotUsage" && node.queues.some(slotsInUseWithZeroCapacity)) appendSlotWarning(row);
      card.append(row);
    }
    if (extras.length) {
      const metrics = document.createElement("dl");
      metrics.className = "node-card-extra-metrics";
      for (const resource of extras) {
        const name = document.createElement("dt");
        name.textContent = resource;
        const value = document.createElement("dd");
        value.textContent = node.extra_resources?.[resource]?.value ?? "—";
        metrics.append(name, value);
      }
      card.append(metrics);
    }
    return card;
  }
  const rows = [];
  const showSparklines = view === "cards" && panel.querySelector("#node-sparklines").checked;
  const cards = [];
  for (const group of groups) {
    if (group.key) rows.push(groupHeading(group, view === "table", number, selection));
    if (group.collapsed) continue;
    for (const node of group.nodes) {
      const row = renderNode(node, group.key);
      rows.push(row);
      if (showSparklines) cards.push(row);
    }
  }
  if (view === "table" && rows.length) list.replaceChildren(nodeTable(panel, rows, extras));
  else list.replaceChildren(...rows);
  list.hidden = nodes.length === 0;
  observeNodeCards(cards);
  if (details.open && fullNodes.has(openNode)) renderNodeDetails(fullNodes.get(openNode), snapshot);
}
