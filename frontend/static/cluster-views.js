import { updateQueueAdmin } from "./queue-admin.js";
import { openAdministration, closeAdministration } from "./audit.js";
import { allowed, canOpenAdministration } from "./permissions.js";
import { loginPath } from "./job-share-link.js";
import { tabKey } from "./profile-layout.js";
import { renderQueueLoad } from "./overview-queues.js";
import { updateOverviewJobs, closeOverviewJobs } from "./overview-jobs.js";
import { updateClusterLoad, closeClusterLoad } from "./cluster-load.js";
import { overview, renderOverview } from "./overview.js";
import { dismissOnBackdrop } from "./dialog-backdrop.js";
import { shortNode } from "./host-name.js";
import { attachTooltip } from "./tooltip.js";
import { mountFilterSets, field, selection } from "./filter-sets.js";
import { favoriteButton, favoriteOrder } from "./favorites.js";
import { createNodeSelection } from "./node-selection.js";
import { profile, dateFormat } from "./time-zone.js";
import { formatMemory } from "./memory-size.js";
import { t } from "./i18n.js";
import { renderNodeCards, showNodeDetails } from "./node-cards.js";
import { queueDetails, showQueueDetails, updateQueueDetails } from "./queue-details.js";
import { readFilter, readSelection, saveFilter, saveSelection } from "./filter-state.js";
import { bindFilterReset, bindFilterSearch, createFilterPicker } from "./filter-picker.js";
import { renderQueueSlotChart } from "./queue-slot-chart.js";
import { updateUtilizationSelection } from "./utilization-history.js";
import { usageMeter } from "./usage-meter.js";

const tabs = document.querySelectorAll(".cluster-nav button[aria-pressed]");
const mobileTitle = document.querySelector(".mobile-view-title");
const mobile = matchMedia("(max-width: 40rem)");
const catalogs = new Map();

const queuesPanel = document.querySelector("#queues-view");
const nodesPanel = document.querySelector("#nodes-view");
const queueSortBy = document.querySelector("#queue-sort-by");
const queueSortOrder = document.querySelector("#queue-sort-order");
const nodeSearch = document.querySelector("#node-name-search");
const queuePicker = createFilterPicker(queuesPanel.querySelector(".queue-picker"), renderQueueUsage, {
  searchable: true, searchThreshold: 0, storageName: "queue-list",
});
const nodeQueuePicker = createFilterPicker(nodesPanel.querySelector(".queue-picker"), updateNodes, {
  searchable: true, storageName: "node-queue",
});
const nodeSparklines = nodesPanel.querySelector("#node-sparklines");
nodeSparklines.closest("label").hidden = !allowed("metrics.read");
nodeSparklines.checked = allowed("metrics.read") && readFilter(nodeSparklines.id) !== "off";
nodeSparklines.addEventListener("change", () => {
  saveFilter(nodeSparklines.id, nodeSparklines.checked ? "" : "off");
  updateNodes();
});
const nodeMetricDefaults = ["nodeCPU", "nodeRAM", "nodeSlotUsage"];
const nodeMetricPicker = createFilterPicker(nodesPanel.querySelector("#node-metric-picker"), updateNodes, {
  storageName: "node-card-metrics",
  defaults: nodeMetricDefaults,
  allLabel: "nodeCardMetrics",
  selectedLabel: "nodeCardMetricsSelected",
  optionLabel: name => name.startsWith("extra:") ? name.slice(6) :
    name === "swap" ? "Swap" : name === "nodeSlotUsage" ? t("slots") : t(name),
  optionGroup: name => name.startsWith("extra:") ? "nodeDetailExtraResources" : "nodeSortGeneral",
});
const nodeSortBy = document.querySelector("#node-sort-by");
const nodeSortOrder = document.querySelector("#node-sort-order");
const nodeSortComplexes = document.querySelector("#node-sort-complexes");
const queueOverview = queuesPanel.querySelector(".queue-overview");
let queueUsage;
let queueSummary;
let nodeSnapshot;
let previousNodes;
const selectedNodeAvailability = readSelection("node-availability");
const nodeArchitecture = nodesPanel.querySelector("#node-architecture-filter");
const savedArchitecture = readFilter(nodeArchitecture.id);
if (savedArchitecture) nodeArchitecture.add(new Option(savedArchitecture, savedArchitecture, false, true));
const setNodeSearch = bindFilterSearch(nodeSearch, updateNodes);
const nodeSelection = createNodeSelection(nodeSearch, setNodeSearch, updateNodes);
const updateQueueReset = bindFilterReset(document.querySelector("#reset-queue-filters"), () => {
  queuePicker.reset();
  updateQueueUsage();
});
const updateNodeReset = bindFilterReset(document.querySelector("#reset-node-filters"), () => {
  nodeSelection.reset();
  nodeQueuePicker.reset();
  selectedNodeAvailability.clear();
  saveSelection("node-availability", selectedNodeAvailability);
  nodeArchitecture.value = "";
  saveFilter(nodeArchitecture.id, "");
  setNodeSearch();
  updateNodes();
});
const params = new URLSearchParams(location.search);
const queueNameToOpen = params.get("queue");
const nodeNameToOpen = params.get("node");
let pendingDetails = queueNameToOpen ? { panel: queuesPanel, name: queueNameToOpen } :
  nodeNameToOpen ? { panel: nodesPanel, name: nodeNameToOpen } : undefined;
let linkedPanel = pendingDetails?.panel;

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
    const priority = favoriteOrder("queue", a.name, b.name);
    if (priority) return priority;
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

function renderQueueUsage() {
  const language = document.documentElement.lang;
  const number = new Intl.NumberFormat(language, { maximumFractionDigits: 1 });
  const percent = new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 });
  const list = queuesPanel.querySelector(".cluster-list");
  updateQueueReset(queuePicker.selected.size > 0 ||
    queueSortBy.value !== "name" || queueSortOrder.value !== "asc");
  queuePicker.update(queueUsage.map(({ name }) => name));
  const matching = queueUsage.filter(({ name }) =>
    queuePicker.selected.size === 0 || queuePicker.selected.has(name)
  );
  renderQueueSlotChart(queueOverview, matching);
  queueOverview.querySelector("#queue-overview-job-count").textContent = matching.every(queue => queue.jobs?.count != null)
    ? number.format(matching.reduce((sum, { jobs }) => sum + jobs.count, 0))
    : "—";
  updateUtilizationSelection("queue", matching.map(({ name }) => name));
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
    title.addEventListener("click", () => openQueueDetails(queue));
    const summary = document.createElement("span");
    summary.className = "queue-usage-summary";
    const heading = document.createElement("div");
    heading.className = "queue-favorite-heading";
    heading.append(favoriteButton("queue", name), title);
    row.append(heading, summary);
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

function openQueueDetails(queue, target) {
  showQueueDetails(queue, queueNodeSnapshot(), catalogs.get(nodesPanel), target);
  if (!nodeSnapshot?.updated_at && catalogs.get(nodesPanel) !== "catalogLoading") {
    void loadCatalog(nodesPanel);
  }
}

function openLinkedDetails(panel) {
  if (pendingDetails?.panel !== panel || panel.hidden) return;
  const name = pendingDetails.name;
  pendingDetails = undefined;
  if (panel === queuesPanel) {
    const queue = queueUsage.find(queue => queue.name === name);
    if (queue) {
      openQueueDetails(queue);
      return;
    }
  } else {
    const requested = name.toLowerCase();
    const nodes = nodeSnapshot.nodes;
    let node = nodes.find(node => node.name.toLowerCase() === requested);
    if (!node && !requested.includes(".")) {
      const matches = nodes.filter(({ name }) => name.toLowerCase().split(".")[0] === requested);
      if (matches.length === 1) node = matches[0];
    }
    if (node) {
      showNodeDetails(node, nodeSnapshot);
      return;
    }
  }
  catalogs.set(panel, "clusterDetailMissing");
}

function queueNodeSnapshot() {
  if (nodeSnapshot && catalogs.get(nodesPanel) === "catalogUnavailable") return { ...nodeSnapshot, stale: true };
  return nodeSnapshot;
}

document.querySelector("#queue-administration").addEventListener("loadqueues", () => {
  for (const panel of [queuesPanel, nodesPanel]) void loadCatalog(panel);
  refreshQueueDetails();
});

function refreshQueueDetails() {
  const message = [queuesPanel, nodesPanel].map(panel => catalogs.get(panel)).find(key => key && key !== "catalogLoading");
  updateQueueAdmin(queueUsage, queueNodeSnapshot(), message ? t(message) : "");
  if (queueDetails.open) updateQueueDetails(queueUsage, queueNodeSnapshot(), catalogs.get(nodesPanel));
}

function renderCatalogStatus(panel) {
  panel.querySelector(".catalog-status").textContent = catalogStatus(panel);
}

function formatTime(timestamp) {
  return dateFormat(document.documentElement.lang, {
    dateStyle: "medium", timeStyle: "short",
  }).format(new Date(timestamp));
}

function catalogStatus(panel) {
  const message = catalogs.get(panel);
  if (panel === queuesPanel && queueSummary?.slot_snapshot) {
    const snapshot = queueSummary.slot_snapshot;
    const stale = snapshot.stale || message === "catalogUnavailable";
    const slots = snapshot.updated_at
      ? t(stale ? "queueSlotsStale" : "queueSlotsUpdated", { time: formatTime(snapshot.updated_at) })
      : t("queueUsageUnavailable");
    return [
      slots,
      queueSummary.catalog_available === false && t("queueCatalogUnavailable"),
      message && t(message),
    ].filter(Boolean).join(" · ");
  } else if (message) {
    return t(message);
  } else if (panel === nodesPanel && nodeSnapshot?.updated_at) {
    return t(nodeSnapshot.stale ? "nodeSnapshotStale" : "nodeSnapshotUpdated", {
      time: formatTime(nodeSnapshot.updated_at),
    });
  } else {
    return "";
  }
}

const pendingCatalogs = new Map();
const catalogTimes = new Map();

export function loadCatalog(panel) {
  if (!allowed(panel === nodesPanel ? "nodes.read" : "queues.read")) return Promise.resolve();
  if (!pendingCatalogs.has(panel)) {
    pendingCatalogs.set(panel, fetchCatalog(panel).finally(() => pendingCatalogs.delete(panel)));
  }
  return pendingCatalogs.get(panel);
}

// A short event hostname can identify a selected FQDN only if it is unique.
export function eventNodeNames(selected) {
  const names = new Set([...selected].map(name => name.toLowerCase()));
  const aliases = new Map();
  for (const { name } of nodeSnapshot?.nodes ?? []) {
    const key = shortNode(name).toLowerCase();
    aliases.set(key, aliases.has(key) ? null : name.toLowerCase());
  }
  for (const [key, full] of aliases) {
    if (full && names.has(full)) names.add(key);
  }
  return names;
}

export function searchNodeInfo() {
  const snapshot = queueNodeSnapshot();
  return {
    stale: !snapshot?.updated_at || snapshot.stale,
    complexes: snapshot?.extra_complexes ?? [...new Set((snapshot?.nodes ?? []).flatMap(node => Object.keys(node.extra_resources ?? {})))],
  };
}

export async function searchCatalog(kind) {
  const panel = kind === "nodes" ? nodesPanel : queuesPanel;
  if (!catalogTimes.has(panel) || Date.now() - catalogTimes.get(panel) > 60000) await loadCatalog(panel);
  const items = panel === nodesPanel ? nodeSnapshot?.nodes : queueUsage;
  if (!items) throw new Error("Missing snapshot");
  return items;
}

export function openCatalogResult(kind, item, target) {
  if (kind === "nodes") showNodeDetails(item, nodeSnapshot, () => target);
  else openQueueDetails(item, target);
}

async function fetchCatalog(panel) {
  catalogs.set(panel, "catalogLoading");
  if (panel === nodesPanel && !nodeSnapshot?.updated_at) refreshQueueDetails();
  if (panel === queuesPanel ? queueUsage === undefined : nodeSnapshot === undefined) renderCatalogStatus(panel);
  try {
    const response = await fetch(panel.dataset.catalog, { signal: AbortSignal.timeout(10000) });
    if (response.status === 401) {
      location.replace(loginPath());
      return;
    }
    if (!response.ok) throw new Error("Cluster catalog unavailable");
    const entries = await response.json();
    if (panel === queuesPanel) {
      queueSummary = entries;
      queueUsage = entries.queues;
      if (!panel.hidden) renderQueueUsage();
      catalogs.set(panel, queueUsage.length === 0 ? "catalogEmpty" : "");
    } else {
      // Repeated polls of the same snapshot must keep the original comparison.
      const currentTime = Date.parse(entries.updated_at);
      const lastTime = Date.parse(nodeSnapshot?.updated_at);
      if (entries.stale || nodeSnapshot?.stale || !Number.isFinite(currentTime) || currentTime < lastTime) {
        previousNodes = undefined;
      } else if (currentTime > lastTime) {
        previousNodes = new Map(nodeSnapshot.nodes.map(node => [node.name, node]));
      }
      nodeSnapshot = entries;
      if (!panel.hidden) updateNodes();
      catalogs.set(panel, entries.updated_at ? (entries.nodes.length ? "" : "catalogEmpty") : "nodeSnapshotUnavailable");
    }
    catalogTimes.set(panel, Date.now());
    openLinkedDetails(panel);
  } catch {
    catalogs.set(panel, "catalogUnavailable");
    if (panel === nodesPanel && previousNodes) {
      previousNodes = undefined;
      if (!panel.hidden) updateNodes();
    }
  }
  renderCatalogStatus(panel);
  updateOverview();
  refreshQueueDetails();
}

const overviewRefresh = overview.querySelector("#overview-refresh");
export function overviewSnapshots() {
  return { nodes: queueNodeSnapshot(), queues: queueSummary, loading: overviewRefresh.disabled,
    queueFailed: catalogs.get(queuesPanel) === "catalogUnavailable" };
}

function updateOverview() {
  if (overview.hidden) return;
  const nodes = queueNodeSnapshot();
  const slots = queueSummary?.slot_snapshot;
  const queues = slots && catalogs.get(queuesPanel) === "catalogUnavailable"
    ? { ...queueSummary, slot_snapshot: { ...slots, stale: true } } : queueSummary;
  overviewRefresh.disabled = [nodesPanel, queuesPanel].some(panel => catalogs.get(panel) === "catalogLoading");
  const nodeStatus = catalogs.get(nodesPanel) === "catalogUnavailable" && nodes?.updated_at
    ? t("nodeSnapshotStale", { time: formatTime(nodes.updated_at) })
    : catalogStatus(nodesPanel);
  overview.dispatchEvent(new Event("snapshotsupdated"));
  const queueStatus = catalogStatus(queuesPanel) || (queues ? t("queueUsageUnavailable") : "");
  renderOverview(nodes, queues, nodeStatus, queueStatus);
  if (!overview.querySelector("#overview-queues").hidden) renderQueueLoad(nodes, queues, queueStatus, openQueueDetails);
}

function loadOverview(force, manual = false) {
  if (!overview.querySelector("#overview-jobs").hidden) void updateOverviewJobs(manual);
  if (!overview.querySelector(':is([data-block="summary"], [data-block="load"], [data-block="queues"], [data-block="problems"]):not([hidden])')) return;
  const pending = [];
  for (const panel of [nodesPanel, queuesPanel]) {
    if (force || !catalogTimes.has(panel) || Date.now() - catalogTimes.get(panel) >= 60000 ||
        catalogs.get(panel) === "catalogUnavailable") pending.push(loadCatalog(panel));
  }
  updateOverview();
  Promise.all(pending).then(() => {
    if (!overview.hidden && !overview.querySelector("#cluster-load").hidden) updateClusterLoad(nodeSnapshot?.nodes ?? [], queueUsage ?? [], manual);
  });
}

document.addEventListener("overviewlayoutchange", () => {
  if (overview.querySelector("#overview-jobs").hidden) closeOverviewJobs();
  if (overview.querySelector("#cluster-load").hidden) closeClusterLoad();
  if (!overview.hidden) loadOverview(false);
});
overviewRefresh.addEventListener("click", () => loadOverview(true, true));
document.addEventListener("visibilitychange", () => {
  if (!document.hidden && !overview.hidden) loadOverview(false);
});

function updatePageTitle() {
  document.title = `${t(mobileTitle.dataset.i18n)} · AgeUI`;
}

function updateMobileTitleSize() {
  mobileTitle.toggleAttribute("data-compact", mobile.matches && window.scrollY > 24);
}

window.addEventListener("scroll", updateMobileTitleSize, { passive: true });
mobile.addEventListener("change", updateMobileTitleSize);
updateMobileTitleSize();

const more = document.querySelector("#mobile-more");
const moreTrigger = document.querySelector("#open-more");
const settingsTrigger = document.querySelector("#open-settings");
const secondaryTabs = new Map([...tabs].map(tab => [tab.getAttribute("aria-controls"), tab]));

dismissOnBackdrop(more);
moreTrigger.addEventListener("click", () => {
  more.querySelector('[data-target="settings"]').hidden = settingsTrigger.hidden;
  more.querySelector("small").textContent = document.querySelector("#build-id").textContent;
  moreTrigger.setAttribute("aria-expanded", "true");
  more.showModal();
});
more.querySelector(".settings-action").addEventListener("click", () => more.close());
more.addEventListener("close", () => {
  if (!more.open) moreTrigger.setAttribute("aria-expanded", "false");
});
mobile.addEventListener("change", () => {
  if (!mobile.matches && more.open) more.close();
});
more.addEventListener("click", event => {
  const target = event.target.closest("[data-target]")?.dataset.target;
  if (!target) return;
  more.close();
  (target === "settings" ? settingsTrigger : secondaryTabs.get(target)).click();
});

const administration = document.querySelector("#administration-panel");
const adminLink = document.querySelector('[data-open-panel="administration"]');
function denyAdministration() {
  const url = new URL(location.href);
  url.searchParams.delete("view");
  history.replaceState(null, "", url);
  const fallback = [...tabs].find(tab => !tab.disabled);
  if (fallback) fallback.click();
  else {
    if (!administration.hidden) leaveAdministration();
    document.querySelector("#my-jobs-view").hidden = true;
    mobileTitle.dataset.i18n = "accessDenied";
    mobileTitle.textContent = t("accessDenied");
    updatePageTitle();
  }
  document.querySelector("#access-denied").hidden = false;
}

function showAdministration({ node, queue } = {}, navigate = false) {
  if (!canOpenAdministration()) return denyAdministration();
  if (navigate && administration.hidden) {
    const current = [...tabs].find(tab => tab.getAttribute("aria-pressed") === "true");
    history.replaceState({ ...history.state, clusterView: current?.getAttribute("aria-controls") }, "");
    const url = new URL(location.href);
    url.searchParams.delete("node");
    url.searchParams.delete("queue");
    url.searchParams.set("view", "administration");
    history.pushState({ node, queue }, "", url);
  }
  linkedPanel = pendingDetails = undefined;
  document.querySelector("#access-denied").hidden = true;
  for (const tab of tabs) {
    tab.setAttribute("aria-pressed", "false");
    document.getElementById(tab.getAttribute("aria-controls")).hidden = true;
  }
  for (const item of more.querySelectorAll("[data-target]")) item.removeAttribute("aria-current");
  closeOverviewJobs();
  closeClusterLoad();
  if (!administration.hidden) return;
  administration.hidden = false;
  adminLink.setAttribute("aria-current", "page");
  mobileTitle.dataset.i18n = "administration";
  mobileTitle.textContent = t("administration");
  updatePageTitle();
  openAdministration(node, queue);
  window.scrollTo(0, 0);
  document.querySelector("#administration-heading").focus({ preventScroll: true });
}

function leaveAdministration(panel) {
  closeAdministration();
  administration.hidden = true;
  adminLink.removeAttribute("aria-current");
  const url = new URL(location.href);
  if (url.searchParams.get("view") === "administration") {
    url.searchParams.delete("view");
    history.pushState({ clusterView: panel?.id }, "", url);
  }
  window.scrollTo(0, 0);
}

document.addEventListener("openadministration", event => showAdministration(event.detail, true));
window.addEventListener("popstate", event => {
  if (new URL(location.href).searchParams.get("view") === "administration") {
    showAdministration(event.state ?? {});
  } else if (!administration.hidden) {
    const tab = secondaryTabs.get(event.state?.clusterView);
    (tab && !tab.disabled ? tab : [...tabs].find(item => !item.disabled))?.click();
  }
});
document.addEventListener("permissionschange", () => {
  if (!administration.hidden && !canOpenAdministration()) denyAdministration();
});

for (const tab of tabs) {
  tab.addEventListener("click", () => {
    if (tab.disabled) return;
    document.querySelector("#access-denied").hidden = true;
    const changed = tab.getAttribute("aria-pressed") !== "true";
    for (const candidate of tabs) {
      const selected = candidate === tab;
      candidate.setAttribute("aria-pressed", String(selected));
      document.getElementById(candidate.getAttribute("aria-controls")).hidden = !selected;
    }
    for (const item of more.querySelectorAll("[data-target]")) {
      if (secondaryTabs.get(item.dataset.target) === tab) item.setAttribute("aria-current", "page");
      else item.removeAttribute("aria-current");
    }
    const panel = document.getElementById(tab.getAttribute("aria-controls"));
    if (!administration.hidden) leaveAdministration(panel);
    if (linkedPanel && panel !== linkedPanel) {
      linkedPanel = undefined;
      pendingDetails = undefined;
      const url = new URL(location.href);
      url.searchParams.delete("node");
      url.searchParams.delete("queue");
      window.history.replaceState(window.history.state, "", url);
    }
    if (!pendingDetails) saveFilter("cluster-view", panel.id);
    if (panel === overview) loadOverview(false);
    else if (changed) {
      closeOverviewJobs();
      closeClusterLoad();
    }
    if (panel === nodesPanel) updateNodes();
    if (panel === queuesPanel) updateQueueUsage();
    if (panel.dataset.catalog && (!catalogs.has(panel) || ["catalogUnavailable", "nodeSnapshotUnavailable"].includes(catalogs.get(panel)))) {
      void loadCatalog(panel);
    }
    if (changed) {
      const title = tab.querySelector("[data-i18n]").dataset.i18n;
      mobileTitle.dataset.i18n = title;
      mobileTitle.textContent = t(title);
      updatePageTitle();
      if (mobile.matches) {
        window.scrollTo(0, 0);
        updateMobileTitleSize();
      }
    }
  });
}

for (const control of [queueSortBy, queueSortOrder]) {
  control.addEventListener("change", () => {
    if (queueUsage !== undefined) renderQueueUsage();
  });
}

queuesPanel.addEventListener("favoriteschange", updateQueueUsage);
nodesPanel.addEventListener("favoriteschange", updateNodes);

function updateQueueUsage() {
  if (queueUsage !== undefined) renderQueueUsage();
}

attachTooltip(document.querySelector("#queue-jobs-trigger"), { label: () => t("queueJobsHistory") });
const groupBy = nodesPanel.querySelector("#node-group-by");
const groupExtras = nodesPanel.querySelector("#node-group-complexes");
let grouping = readFilter(groupBy.id);
const collapsedGroups = new Set();
groupBy.addEventListener("change", () => {
  grouping = groupBy.value;
  saveFilter(groupBy.id, grouping);
  collapsedGroups.clear();
  updateNodes();
});
nodesPanel.addEventListener("click", event => {
  const toggle = event.target.closest("[data-node-group]");
  if (!toggle) return;
  const key = toggle.dataset.nodeGroup;
  if (!collapsedGroups.delete(key)) collapsedGroups.add(key);
  updateNodes();
  nodesPanel.querySelector(`[data-node-group="${CSS.escape(key)}"]`)?.focus({ preventScroll: true });
});

const viewButtons = [...nodesPanel.querySelectorAll("[data-node-view]")];
function setNodeView(mode) {
  for (const button of viewButtons) {
    button.setAttribute("aria-pressed", String(mode === button.dataset.nodeView));
  }
  nodesPanel.querySelector("#node-heat-options").hidden = mode !== "heatmap";
}

const savedView = readFilter("node-view");
setNodeView(viewButtons.some(button => button.dataset.nodeView === savedView) ? savedView : "cards");
for (const button of viewButtons) {
  attachTooltip(button);
  button.addEventListener("click", () => {
    setNodeView(button.dataset.nodeView);
    saveFilter("node-view", button.dataset.nodeView);
    updateNodes();
  });
}
for (const select of nodesPanel.querySelectorAll("#node-heat-options select")) {
  const saved = readFilter(select.id);
  if ([...select.options].some(option => option.value === saved)) select.value = saved;
  select.addEventListener("change", () => {
    saveFilter(select.id, select.value);
    updateNodes();
  });
}

nodesPanel.addEventListener("click", event => {
  const header = event.target.closest("[data-node-sort]");
  if (!header) return;
  const field = header.dataset.nodeSort;
  nodeSortOrder.value = nodeSortBy.value === field && nodeSortOrder.value === "asc" ? "desc" : "asc";
  saveFilter(nodeSortOrder.id, nodeSortOrder.value);
  nodeSortBy.value = field;
  nodeSortBy.dispatchEvent(new Event("change", { bubbles: true }));
  nodesPanel.querySelector(`[data-node-sort="${CSS.escape(field)}"]`)?.focus({ preventScroll: true });
});

function updateNodes() {
  updateNodeReset(nodeSelection.selected.size > 0 || nodeSearch.value !== "" || nodeArchitecture.value !== "" ||
    nodeQueuePicker.selected.size > 0 || selectedNodeAvailability.size > 0 ||
    nodeSortBy.value !== "name" || nodeSortOrder.value !== "asc");
  if (nodeSnapshot !== undefined) {
    const extras = nodeSnapshot.extra_complexes ??
      [...new Set(nodeSnapshot.nodes.flatMap(node => Object.keys(node.extra_resources ?? {})))];
    const complexOptions = extras.map(name => `extra:${name}`);
    for (const group of [nodeSortComplexes, groupExtras]) {
      if (complexOptions.length !== group.children.length ||
          complexOptions.some((value, i) => value !== group.children[i].value)) {
        const select = group.parentElement;
        const selected = select.value;
        group.replaceChildren(...extras.map((name, i) => new Option(name, complexOptions[i])));
        if (complexOptions.includes(selected)) select.value = selected;
      }
      group.hidden = !extras.length;
    }
    groupBy.value = grouping;
    if (groupBy.selectedIndex < 0) groupBy.value = "";
    nodeMetricPicker.update([...nodeMetricDefaults, "swap", ...extras.map(name => `extra:${name}`)]);
    renderNodeCards(nodesPanel, nodeSnapshot, nodeQueuePicker, selectedNodeAvailability, nodeMetricPicker.selected, nodeSelection, previousNodes, collapsedGroups);
  }
}

for (const button of nodesPanel.querySelectorAll("[data-node-availability]")) {
  button.addEventListener("click", () => {
    const state = button.dataset.nodeAvailability;
    if (!selectedNodeAvailability.delete(state)) selectedNodeAvailability.add(state);
    saveSelection("node-availability", selectedNodeAvailability);
    updateNodes();
  });
}

nodesPanel.querySelector(".cluster-filters").addEventListener("change", event => {
  if (event.target === nodeArchitecture) saveFilter(nodeArchitecture.id, nodeArchitecture.value);
  if (event.target.matches("select")) updateNodes();
});
setInterval(() => {
  if (!overview.hidden && !document.hidden) return loadOverview(true);
  for (const panel of [queuesPanel, nodesPanel]) {
    const visible = !panel.hidden || (panel === nodesPanel && queueDetails.open);
    if (!document.hidden && visible && catalogs.get(panel) !== "catalogLoading") {
      void loadCatalog(panel);
    }
  }
}, 60000 + Math.random() * 15000);

function refreshUsage() {
  updateOverview();
  if (queueUsage !== undefined) renderQueueUsage();
  updateNodes();
  refreshQueueDetails();
}

document.addEventListener("thresholdchange", refreshUsage);
document.addEventListener("languagechange", () => {
  updatePageTitle();
  refreshUsage();
  for (const panel of catalogs.keys()) renderCatalogStatus(panel);
});

function sortField(select) {
  const binding = field(select, true);
  function write([value]) {
    // Complexes arrive with the first snapshot, after the profile.
    if (!nodeSnapshot && select === nodeSortComplexes.parentElement && value?.startsWith("extra:")) {
      nodeSortComplexes.replaceChildren(new Option(value.slice(6), value));
    }
    binding.write([value]);
  }
  const saved = readFilter(select.id);
  if (saved) write([saved]);
  select.addEventListener("change", () => saveFilter(select.id, select.value));
  return { read: binding.read, write };
}

mountFilterSets("queues", document.querySelector("#reset-queue-filters"), {
  queues: selection("queue-list", queuePicker.selected),
  sort: sortField(queueSortBy),
  order: sortField(queueSortOrder),
}, updateQueueUsage);

mountFilterSets("nodes", document.querySelector("#reset-node-filters"), {
  search: { read: () => [nodeSearch.value], write: ([value]) => setNodeSearch(value) },
  queues: selection("node-queue", nodeQueuePicker.selected),
  status: selection("node-availability", selectedNodeAvailability),
  nodes: selection("selected-nodes", nodeSelection.selected),
  only: field(document.querySelector("#node-only-selected"), true),
  architecture: {
    read: () => [nodeArchitecture.value],
    write([value = ""]) {
      if (value && ![...nodeArchitecture.options].some(option => option.value === value)) {
        nodeArchitecture.add(new Option(value, value));
      }
      nodeArchitecture.value = value;
      saveFilter(nodeArchitecture.id, value);
    },
  },
  sort: sortField(nodeSortBy),
  order: sortField(nodeSortOrder),
  metrics: selection("node-card-metrics", nodeMetricPicker.selected, [""]),
}, updateNodes);

const startPanel = [...tabs].find(tab => tabKey(tab) === profile?.startTab);
const initialPanel = pendingDetails?.panel.id || startPanel?.getAttribute("aria-controls") || readFilter("cluster-view");
updatePageTitle();
const requested = [...tabs].find(tab => tab.getAttribute("aria-controls") === initialPanel);
const selected = requested ?? [...tabs].find(tab => tab.getAttribute("aria-pressed") === "true");
if (params.get("view") === "administration") {
  showAdministration(history.state ?? {});
} else if (selected?.disabled) {
  const fallback = [...tabs].find(tab => !tab.disabled);
  if (fallback) fallback.click();
  else {
    document.querySelector("#my-jobs-view").hidden = true;
    selected.setAttribute("aria-pressed", "false");
    mobileTitle.dataset.i18n = "accessDenied";
    mobileTitle.textContent = t("accessDenied");
    updatePageTitle();
  }
  document.querySelector("#access-denied").hidden = false;
} else requested?.click();
