import { t } from "./i18n.js";
import { shortNode } from "./jobs.js";

const tabs = document.querySelectorAll(".cluster-nav button");
const catalogs = new Map();

const queuesPanel = document.querySelector("#queues-view");
let queueUsage;

function renderQueueUsage() {
  const language = document.documentElement.lang;
  const number = new Intl.NumberFormat(language);
  const percent = new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 });
  const list = queuesPanel.querySelector(".cluster-list");
  list.replaceChildren(...queueUsage.map(({ name, slots }) => {
    const row = document.createElement("li");
    row.className = "queue-usage";
    const title = document.createElement("span");
    title.textContent = name;
    const summary = document.createElement("span");
    summary.className = "queue-usage-summary";
    row.append(title, summary);
    if (!slots || slots.total_slots === 0) {
      summary.textContent = t("queueUsageUnavailable");
      return row;
    }
    const ratio = slots.used_slots / slots.total_slots;
    summary.textContent = t("queueUsageSummary", {
      percent: percent.format(ratio),
      used: number.format(slots.used_slots),
      total: number.format(slots.total_slots),
    });
    const meter = document.createElement("meter");
    meter.dataset.usage = ratio >= .9 ? "high" : ratio >= .7 ? "medium" : "low";
    meter.max = slots.total_slots;
    meter.value = Math.min(slots.used_slots, slots.total_slots);
    meter.setAttribute("aria-label", `${name}: ${summary.textContent}`);
    row.append(meter);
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
