import { t } from "./i18n.js";
import { renderNodeCards } from "./node-cards.js";
import { usageMeter } from "./usage-meter.js";

const tabs = document.querySelectorAll(".cluster-nav button");
const catalogs = new Map();

const queuesPanel = document.querySelector("#queues-view");
const nodesPanel = document.querySelector("#nodes-view");
const queueSortBy = document.querySelector("#queue-sort-by");
const queueSortOrder = document.querySelector("#queue-sort-order");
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

function queueMemoryText(memory, number, percent) {
  if (!memory?.reported_hosts) return t("queueMemoryUnavailable");
  const parts = [t("queueMemorySummary", {
    used: formatMemory(memory.used_bytes, number),
    total: formatMemory(memory.total_bytes, number),
    percent: percent.format(memory.used_bytes / memory.total_bytes),
  })];
  if (memory.reported_hosts < memory.total_hosts) {
    parts.push(t("queueMemoryCoverage", {
      reported: number.format(memory.reported_hosts),
      total: number.format(memory.total_hosts),
    }));
  }
  if (memory.stale) parts.push(t("queueMemoryStale"));
  return parts.join(" · ");
}

function renderQueueUsage() {
  const language = document.documentElement.lang;
  const number = new Intl.NumberFormat(language, { maximumFractionDigits: 1 });
  const percent = new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 });
  const list = queuesPanel.querySelector(".cluster-list");
  const queues = sortedQueues(queueUsage, queueSortBy.value, queueSortOrder.value, language);
  list.replaceChildren(...queues.map(({ name, slots, jobs, memory }) => {
    const row = document.createElement("li");
    row.className = "queue-usage";
    const title = document.createElement("span");
    title.textContent = name;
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
    details.append(metrics, memorySummary);
    row.append(details);
    return row;
  }));
  list.hidden = queueUsage.length === 0;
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
      renderQueueUsage();
      catalogs.set(panel, entries.length === 0 ? "catalogEmpty" : "");
    } else {
      nodeSnapshot = entries;
      renderNodeCards(panel, entries);
      catalogs.set(panel, entries.updated_at ? (entries.nodes.length ? "" : "catalogEmpty") : "nodeSnapshotUnavailable");
    }
  } catch {
    catalogs.set(panel, "catalogUnavailable");
  }
  renderCatalogStatus(panel);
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

function updateNodes() {
  if (nodeSnapshot !== undefined) renderNodeCards(nodesPanel, nodeSnapshot);
}

nodesPanel.querySelector(".node-filters").addEventListener("change", updateNodes);
nodesPanel.querySelector("#node-name-search").addEventListener("input", updateNodes);

setInterval(() => {
  for (const panel of [queuesPanel, nodesPanel]) {
    if (!document.hidden && !panel.hidden && catalogs.get(panel) !== "catalogLoading") {
      void loadCatalog(panel);
    }
  }
}, 60000 + Math.random() * 15000);

document.addEventListener("languagechange", () => {
  if (queueUsage !== undefined) renderQueueUsage();
  updateNodes();
  for (const panel of catalogs.keys()) renderCatalogStatus(panel);
});
