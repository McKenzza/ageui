import { t } from "./i18n.js";
import { shortNode } from "./jobs.js";

const tabs = document.querySelectorAll(".cluster-nav button");
const catalogs = new Map();

const queuesPanel = document.querySelector("#queues-view");
const queueSortBy = document.querySelector("#queue-sort-by");
const queueSortOrder = document.querySelector("#queue-sort-order");
let queueUsage;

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

function renderQueueUsage() {
  const language = document.documentElement.lang;
  const number = new Intl.NumberFormat(language, { maximumFractionDigits: 1 });
  const percent = new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 });
  const list = queuesPanel.querySelector(".cluster-list");
  const queues = sortedQueues(queueUsage, queueSortBy.value, queueSortOrder.value, language);
  list.replaceChildren(...queues.map(({ name, slots, jobs }) => {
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
    if (ratio !== undefined) {
      const meter = document.createElement("meter");
      meter.dataset.usage = ratio >= .9 ? "high" : ratio >= .7 ? "medium" : "low";
      meter.max = slots.total_slots;
      meter.value = Math.min(slots.used_slots, slots.total_slots);
      meter.setAttribute("aria-label", `${name}: ${summary.textContent}`);
      row.append(meter);
    }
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
    row.append(metrics);
    return row;
  }));
  list.hidden = queueUsage.length === 0;
}

async function loadCatalog(panel) {
  catalogs.set(panel, "catalogLoading");
  const status = panel.querySelector(".catalog-status");
  if (panel !== queuesPanel || queueUsage === undefined) status.textContent = t("catalogLoading");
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
    } else {
      const list = panel.querySelector(".cluster-list");
      list.replaceChildren(...entries.map(name => {
        const row = document.createElement("li");
        row.textContent = shortNode(name);
        if (row.textContent !== name) row.title = name;
        return row;
      }));
      list.hidden = entries.length === 0;
    }
    catalogs.set(panel, entries.length === 0 ? "catalogEmpty" : "");
  } catch {
    catalogs.set(panel, "catalogUnavailable");
  }
  const message = catalogs.get(panel);
  status.textContent = message ? t(message) : "";
}

for (const tab of tabs) {
  tab.addEventListener("click", () => {
    for (const candidate of tabs) {
      const selected = candidate === tab;
      candidate.setAttribute("aria-pressed", String(selected));
      document.getElementById(candidate.getAttribute("aria-controls")).hidden = !selected;
    }
    const panel = document.getElementById(tab.getAttribute("aria-controls"));
    if (panel.dataset.catalog && (!catalogs.has(panel) || catalogs.get(panel) === "catalogUnavailable")) {
      void loadCatalog(panel);
    }
  });
}

for (const control of [queueSortBy, queueSortOrder]) {
  control.addEventListener("change", () => {
    if (queueUsage !== undefined) renderQueueUsage();
  });
}

setInterval(() => {
  if (!document.hidden && !queuesPanel.hidden && catalogs.get(queuesPanel) !== "catalogLoading") {
    void loadCatalog(queuesPanel);
  }
}, 60000 + Math.random() * 15000);

document.addEventListener("languagechange", () => {
  if (queueUsage !== undefined) renderQueueUsage();
  for (const [panel, message] of catalogs) {
    panel.querySelector(".catalog-status").textContent = message ? t(message) : "";
  }
});
