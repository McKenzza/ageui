import { t } from "./i18n.js";
import { renderNodeCards } from "./node-cards.js";
import { queueDetails, showQueueDetails, updateQueueDetails } from "./queue-details.js";
import { renderQueueSlotChart } from "./queue-slot-chart.js";
import { usageMeter } from "./usage-meter.js";

const tabs = document.querySelectorAll(".cluster-nav button");
const catalogs = new Map();

const queuesPanel = document.querySelector("#queues-view");
const nodesPanel = document.querySelector("#nodes-view");
const queueSortBy = document.querySelector("#queue-sort-by");
const queueSortOrder = document.querySelector("#queue-sort-order");
const queueSearch = document.querySelector("#queue-name-search");
const queuePicker = queuesPanel.querySelector(".queue-picker");
const queueOptions = queuePicker.querySelector(".queue-picker-options");
const clearQueueSelection = queuePicker.querySelector(".queue-picker-clear");
const selectedQueues = new Set();
const queueOverview = queuesPanel.querySelector(".queue-overview");
let queueUsage;
let nodeSnapshot;

function slotUsage(slots) {
  return slots?.total_slots > 0 ? slots.used_slots / slots.total_slots : undefined;
}

function queueSortValue(queue, key) {
  switch (key) {
    case "usage": return slotUsage(queue.slots);
    case "job_count": return queue.jobs?.count;
    case "average_slots": return queue.jobs?.average_slots ?? undefined;
    default: return queue.slots?.[key];
  }
}

function sortedQueues(queues, key, order, language) {
  const collator = new Intl.Collator(language);
  const direction = order === "desc" ? -1 : 1;
  return [...queues].sort((a, b) => {
    const byName = collator.compare(a.name, b.name);
    if (key === "name") return direction * byName;
    const left = queueSortValue(a, key);
    const right = queueSortValue(b, key);
    if (left === undefined && right === undefined) return byName;
    if (left === undefined) return 1;
    if (right === undefined) return -1;
    return direction * (left - right) || byName;
  });
}

function formatMemory(bytes, number) {
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
  let unit = 0;
  while (bytes >= 1024 && unit < units.length - 1) {
    bytes /= 1024;
    unit++;
  }
  return `${number.format(bytes)} ${units[unit]}`;
}

function queueResourceText(summary, stats, number) {
  const parts = [summary];
  if (stats.reported_hosts < stats.total_hosts) {
    parts.push(t("queueResourceCoverage", {
      reported: number.format(stats.reported_hosts),
      total: number.format(stats.total_hosts),
    }));
  }
  if (stats.stale) parts.push(t("queueResourceStale"));
  return parts.join(" · ");
}

function queueMemoryText(memory, number, percent) {
  if (!memory?.reported_hosts) return t("queueMemoryUnavailable");
  const summary = t("queueMemorySummary", {
    used: formatMemory(memory.used_bytes, number),
    total: formatMemory(memory.total_bytes, number),
    percent: percent.format(memory.used_bytes / memory.total_bytes),
  });
  return queueResourceText(summary, memory, number);
}

function queueCPUText(cpu, number, percent) {
  if (!cpu?.reported_hosts || !(cpu.total_processors > 0)) return t("queueCPUUnavailable");
  const summary = t("queueCPUSummary", {
    used: number.format(cpu.used_processors),
    total: number.format(cpu.total_processors),
    percent: percent.format(cpu.used_processors / cpu.total_processors),
  });
  return queueResourceText(summary, cpu, number);
}

function renderQueueOptions() {
  queuePicker.hidden = queueUsage.length === 0;
  const inputs = [...queueOptions.querySelectorAll("input")];
  const names = queueUsage.map(({ name }) => name);
  if (inputs.length === names.length && inputs.every((input, index) => input.value === names[index])) return;

  const available = new Set(names);
  for (const name of selectedQueues) {
    if (!available.has(name)) selectedQueues.delete(name);
  }
  queueOptions.replaceChildren(...names.map(name => {
    const label = document.createElement("label");
    const input = document.createElement("input");
    input.type = "checkbox";
    input.value = name;
    input.checked = selectedQueues.has(name);
    label.append(input, name);
    return label;
  }));
}

function renderQueueUsage() {
  const language = document.documentElement.lang;
  const number = new Intl.NumberFormat(language, { maximumFractionDigits: 1 });
  const percent = new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 });
  const list = queuesPanel.querySelector(".cluster-list");
  const search = queueSearch.value.trim().toLowerCase();
  const matching = queueUsage.filter(({ name }) =>
    (selectedQueues.size === 0 || selectedQueues.has(name)) && name.toLowerCase().includes(search)
  );
  queuePicker.querySelector("summary span").textContent = selectedQueues.size
    ? t("queueSelectedCount", { count: number.format(selectedQueues.size) })
    : t("allQueues");
  clearQueueSelection.disabled = selectedQueues.size === 0;
  renderQueueSlotChart(queueOverview, matching);
  const queues = sortedQueues(matching, queueSortBy.value, queueSortOrder.value, language);
  queuesPanel.querySelector(".queue-filter-empty").hidden = !queueUsage.length || queues.length > 0;
  list.replaceChildren(...queues.map(queue => {
    const { name, slots, jobs, memory, cpu } = queue;
    const row = document.createElement("li");
    row.className = "panel queue-usage";
    const title = document.createElement("button");
    title.type = "button";
    title.className = "job-details-trigger queue-usage-name";
    title.dataset.queue = name;
    title.textContent = name;
    title.setAttribute("aria-haspopup", "dialog");
    title.addEventListener("click", () => {
      showQueueDetails(queue, queueNodeSnapshot(), catalogs.get(nodesPanel));
      if (!nodeSnapshot?.updated_at && catalogs.get(nodesPanel) !== "catalogLoading") {
        void loadCatalog(nodesPanel);
      }
    });
    const summary = document.createElement("span");
    summary.className = "queue-usage-summary";
    row.append(title, summary);
    const ratio = slotUsage(slots);
    summary.textContent = slots ? t("queueUsageSummary", {
      percent: ratio === undefined ? "—" : percent.format(ratio),
      used: number.format(slots.used_slots),
      total: number.format(slots.total_slots),
    }) : t("queueUsageUnavailable");
    const meter = usageMeter(slots?.used_slots, slots?.total_slots, `${name}: ${summary.textContent}`);
    if (meter) row.append(meter);
    const metrics = document.createElement("dl");
    metrics.className = "queue-metrics";
    for (const [label, value] of [
      ["queueJobCount", jobs?.count],
      ["queueAverageSlots", jobs?.average_slots],
      ["queueAvailableSlots", slots?.available_slots],
    ]) {
      const item = document.createElement("div");
      const term = document.createElement("dt");
      const definition = document.createElement("dd");
      term.textContent = t(label);
      definition.textContent = value == null ? "—" : number.format(value);
      item.append(term, definition);
      metrics.append(item);
    }
    const details = document.createElement("div");
    details.className = "queue-usage-details";
    const memorySummary = document.createElement("span");
    memorySummary.className = "queue-memory-summary";
    memorySummary.textContent = queueMemoryText(memory, number, percent);
    const separator = document.createElement("span");
    separator.className = "queue-resource-divider";
    separator.setAttribute("aria-hidden", "true");
    separator.textContent = "|";
    const cpuSummary = document.createElement("span");
    cpuSummary.className = "queue-cpu-summary";
    cpuSummary.textContent = queueCPUText(cpu, number, percent);
    const resources = document.createElement("div");
    resources.className = "queue-resource-summary";
    resources.append(cpuSummary, separator, memorySummary);
    details.append(metrics, resources);
    row.append(details);
    return row;
  }));
  list.hidden = queues.length === 0;
}

function queueNodeSnapshot() {
  if (nodeSnapshot && catalogs.get(nodesPanel) === "catalogUnavailable") return { ...nodeSnapshot, stale: true };
  return nodeSnapshot;
}

function refreshQueueDetails() {
  if (queueDetails.open) updateQueueDetails(queueUsage, queueNodeSnapshot(), catalogs.get(nodesPanel));
}

function renderCatalogStatus(panel) {
  const status = panel.querySelector(".catalog-status");
  const message = catalogs.get(panel);
  if (message) {
    status.textContent = t(message);
  } else if (panel === nodesPanel && nodeSnapshot?.updated_at) {
    const time = new Intl.DateTimeFormat(document.documentElement.lang, {
      dateStyle: "medium", timeStyle: "short",
    }).format(new Date(nodeSnapshot.updated_at));
    status.textContent = t(nodeSnapshot.stale ? "nodeSnapshotStale" : "nodeSnapshotUpdated", { time });
  } else {
    status.textContent = "";
  }
}

async function loadCatalog(panel) {
  catalogs.set(panel, "catalogLoading");
  if (panel === nodesPanel && !nodeSnapshot?.updated_at) refreshQueueDetails();
  if (panel === queuesPanel ? queueUsage === undefined : nodeSnapshot === undefined) renderCatalogStatus(panel);
  try {
    const response = await fetch(panel.dataset.catalog, { signal: AbortSignal.timeout(10000) });
    if (response.status === 401) {
      location.replace("/login");
      return;
    }
    if (!response.ok) throw new Error("Cluster catalog unavailable");
    const entries = await response.json();
    if (panel === queuesPanel) {
      queueUsage = entries;
      renderQueueOptions();
      renderQueueUsage();
      catalogs.set(panel, queueUsage.length === 0 ? "catalogEmpty" : "");
    } else {
      nodeSnapshot = entries;
      renderNodeCards(panel, entries);
      catalogs.set(panel, entries.updated_at ? (entries.nodes.length ? "" : "catalogEmpty") : "nodeSnapshotUnavailable");
    }
  } catch {
    catalogs.set(panel, "catalogUnavailable");
  }
  renderCatalogStatus(panel);
  refreshQueueDetails();
}

for (const tab of tabs) {
  tab.addEventListener("click", () => {
    for (const candidate of tabs) {
      const selected = candidate === tab;
      candidate.setAttribute("aria-pressed", String(selected));
      document.getElementById(candidate.getAttribute("aria-controls")).hidden = !selected;
    }
    const panel = document.getElementById(tab.getAttribute("aria-controls"));
    if (panel.dataset.catalog && (!catalogs.has(panel) || ["catalogUnavailable", "nodeSnapshotUnavailable"].includes(catalogs.get(panel)))) {
      void loadCatalog(panel);
    }
  });
}

for (const control of [queueSortBy, queueSortOrder]) {
  control.addEventListener("change", () => {
    if (queueUsage !== undefined) renderQueueUsage();
  });
}

queueSearch.addEventListener("input", () => {
  if (queueUsage !== undefined) renderQueueUsage();
});

queueOptions.addEventListener("change", ({ target }) => {
  if (target.checked) selectedQueues.add(target.value);
  else selectedQueues.delete(target.value);
  renderQueueUsage();
});

clearQueueSelection.addEventListener("click", () => {
  selectedQueues.clear();
  for (const input of queueOptions.querySelectorAll("input:checked")) input.checked = false;
  queuePicker.querySelector("summary").focus();
  renderQueueUsage();
});

queuePicker.addEventListener("keydown", event => {
  if (event.key !== "Escape" || !queuePicker.open) return;
  event.preventDefault();
  queuePicker.open = false;
  queuePicker.querySelector("summary").focus();
});

document.addEventListener("click", event => {
  if (queuePicker.open && !queuePicker.contains(event.target)) queuePicker.open = false;
});

function updateNodes() {
  if (nodeSnapshot !== undefined) renderNodeCards(nodesPanel, nodeSnapshot);
}

nodesPanel.querySelector(".node-filters").addEventListener("change", updateNodes);
nodesPanel.querySelector("#node-name-search").addEventListener("input", updateNodes);

setInterval(() => {
  for (const panel of [queuesPanel, nodesPanel]) {
    const visible = !panel.hidden || (panel === nodesPanel && queueDetails.open);
    if (!document.hidden && visible && catalogs.get(panel) !== "catalogLoading") {
      void loadCatalog(panel);
    }
  }
}, 60000 + Math.random() * 15000);

document.addEventListener("languagechange", () => {
  if (queueUsage !== undefined) renderQueueUsage();
  updateNodes();
  refreshQueueDetails();
  for (const panel of catalogs.keys()) renderCatalogStatus(panel);
});
