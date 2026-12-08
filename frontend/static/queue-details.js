import { t } from "./i18n.js";
import { countOwnQueueJobs, shortNode, showOwnQueueJobs } from "./jobs.js";
import {
  availabilityRank, cpuText, nodeAvailability, nodeMemoryText, queueName, queueStatus, showNodeDetails,
} from "./node-cards.js";
import { usageMeter } from "./usage-meter.js";

export const queueDetails = document.querySelector("#queue-details");
const closeButton = queueDetails.querySelector("button");
const slotsList = document.querySelector("#queue-details-slots");
const slotsStatus = document.querySelector("#queue-details-slots-status");
const jobCount = document.querySelector("#queue-details-job-count");
const hostList = document.querySelector("#queue-details-hosts");
const hostStatus = document.querySelector("#queue-details-hosts-status");
const nodeList = document.querySelector("#queue-details-nodes");
const nodeStatus = document.querySelector("#queue-details-nodes-status");

let selectedQueue;
let hostRequest;
let hostMembership;
let liveHosts = [];

function renderJobCount() {
  const count = countOwnQueueJobs(selectedQueue);
  jobCount.textContent = count == null ? "—" : new Intl.NumberFormat(document.documentElement.lang).format(count);
}

document.addEventListener("jobsupdated", () => {
  if (queueDetails.open) renderJobCount();
});

document.querySelector("#queue-details-open-jobs").addEventListener("click", () => {
  queueDetails.close("jobs");
  showOwnQueueJobs(selectedQueue);
});

queueDetails.addEventListener("close", () => {
  if (queueDetails.open) return;
  if (queueDetails.returnValue !== "jobs") {
    const trigger = document.querySelector(`.queue-usage-name[data-queue="${CSS.escape(selectedQueue)}"]`);
    (trigger ?? document.querySelector("#queue-name-search")).focus();
  }
  hostRequest?.abort();
  hostRequest = undefined;
  selectedQueue = undefined;
});

export function showQueueDetails(queue, snapshot, nodeMessage) {
  selectedQueue = queue.name;
  hostMembership = undefined;
  queueDetails.returnValue = "";
  updateQueueDetails([queue], snapshot, nodeMessage);
  queueDetails.showModal();
  void loadQueueHosts(queue.name);
}

async function loadQueueHosts(name) {
  hostRequest?.abort();
  const controller = new AbortController();
  hostRequest = controller;
  let membership = null;
  try {
    const query = new URLSearchParams({ queue: name });
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]);
    const response = await fetch(`/api/queues/hosts?${query}`, { signal });
    if (hostRequest !== controller || !queueDetails.open) return;
    if (response.status === 401) {
      location.replace("/login");
      return;
    }
    if (response.ok) membership = await response.json();
  } catch {
    if (controller.signal.aborted) return;
  }
  if (hostRequest !== controller || !queueDetails.open) return;
  hostMembership = membership;
  renderQueueHosts();
}

function renderQueueHosts() {
  const language = document.documentElement.lang;
  const collator = new Intl.Collator(language, { numeric: true });
  const hosts = hostMembership?.hosts ?? (hostMembership === null ? liveHosts : []);
  const shortNames = hosts.map(shortNode);
  const unique = new Set();
  const collisions = new Set();
  for (const name of shortNames) {
    if (unique.has(name)) collisions.add(name);
    unique.add(name);
  }
  hostList.replaceChildren(...hosts.map((host, index) => collisions.has(shortNames[index]) ? host : shortNames[index])
    .sort(collator.compare).map(name => {
      const item = document.createElement("li");
      item.textContent = name;
      return item;
    }));
  hostList.hidden = hosts.length === 0;
  let message = "";
  if (hostMembership === undefined) message = "catalogLoading";
  else if (hostMembership === null) message = hosts.length ? "queueHostsFromSnapshot" : "queueHostsUnavailable";
  else if (!hostMembership.complete) message = "queueHostsPartial";
  else if (!hosts.length) message = "queueHostsEmpty";
  hostStatus.textContent = [message && t(message), hostMembership?.stale && t("queueResourceStale")].filter(Boolean).join(" · ");
  hostStatus.hidden = hostStatus.textContent === "";
}

function metrics(values) {
  const fields = document.createDocumentFragment();
  for (const [label, value] of values) {
    const term = document.createElement("dt");
    term.textContent = t(label);
    const definition = document.createElement("dd");
    definition.textContent = value;
    fields.append(term, definition);
  }
  return fields;
}

function timeLabel(snapshot, localizedTime, staleKey, updatedKey) {
  return t(snapshot.stale ? staleKey : updatedKey, {
    time: localizedTime.format(new Date(snapshot.updated_at)),
  });
}

function nodeLink(name) {
  return nodeList.querySelector(`button[data-node-name="${CSS.escape(name)}"]`);
}

export function updateQueueDetails(queues, snapshot, nodeMessage) {
  if (selectedQueue === undefined) return;
  const queue = queues.find(({ name }) => name === selectedQueue);
  document.querySelector("#queue-details-heading").textContent = selectedQueue;
  const language = document.documentElement.lang;
  const numbers = new Intl.NumberFormat(language);
  const number = value => value == null ? "—" : numbers.format(value);
  const localizedTime = new Intl.DateTimeFormat(language, { dateStyle: "medium", timeStyle: "short" });

  slotsList.replaceChildren(metrics([
    ["queueSortUsed", number(queue?.slots?.used_slots)],
    ["queueAvailableSlots", number(queue?.slots?.available_slots)],
    ["queueReservedSlots", number(queue?.slots?.reserved_slots)],
    ["queueSortTotal", number(queue?.slots?.total_slots)],
  ]));
  slotsStatus.textContent = queue?.updated_at
    ? timeLabel(queue, localizedTime, "queueSlotsStale", "queueSlotsUpdated")
    : t("queueUsageUnavailable");
  renderJobCount();

  const activeNode = nodeList.contains(document.activeElement) ? document.activeElement.dataset.nodeName : undefined;
  const collator = new Intl.Collator(language);
  const matches = (snapshot?.nodes ?? []).flatMap(node => {
    const instance = node.queues.find(item => queueName(item) === selectedQueue);
    return instance ? [{ node, instance, rank: availabilityRank[nodeAvailability([instance], false)] }] : [];
  }).sort((a, b) => a.rank - b.rank || collator.compare(shortNode(a.node.name), shortNode(b.node.name)));

  liveHosts = matches.map(({ node }) => node.name);
  renderQueueHosts();

  const status = snapshot?.updated_at
    ? timeLabel(snapshot, localizedTime, "nodeSnapshotStale", "nodeSnapshotUpdated")
    : t(nodeMessage || "nodeSnapshotUnavailable");
  nodeStatus.textContent = snapshot?.updated_at && !matches.length ? `${status} · ${t("queueNoNodes")}` : status;

  nodeList.replaceChildren(...matches.map(({ node, instance, rank }) => {
    const row = document.createElement("li");
    const trigger = document.createElement("button");
    trigger.type = "button";
    trigger.className = "job-details-trigger";
    trigger.dataset.nodeName = node.name;
    trigger.textContent = shortNode(node.name);
    trigger.setAttribute("aria-haspopup", "dialog");
    trigger.addEventListener("click", () => {
      showNodeDetails(node, snapshot, () => nodeLink(node.name) ?? closeButton);
    });
    const state = document.createElement("span");
    state.className = "queue-instance-state";
    state.textContent = queueStatus(instance.state);
    state.dataset.rank = rank;
    const caption = document.createElement("span");
    caption.className = "queue-instance-slots";
    caption.textContent = t("nodeQueueSlots", {
      used: number(instance.used_slots), reserved: number(instance.reserved_slots), total: number(instance.total_slots),
    });
    const hostMetrics = document.createElement("dl");
    hostMetrics.className = "node-metrics queue-instance-metrics";
    hostMetrics.append(metrics([
      ["nodeCPU", cpuText(node, language)],
      ["nodeRAM", nodeMemoryText(node)],
      ["nodeSchedulerMemory", node.m_mem_free?.value ?? "—"],
    ]));
    row.append(trigger, state, caption);
    const meter = usageMeter(instance.used_slots, instance.total_slots, `${trigger.textContent} · ${caption.textContent}`, {
      showZeroCapacity: true,
    });
    if (meter) row.append(meter);
    row.append(hostMetrics);
    return row;
  }));
  if (activeNode !== undefined) (nodeLink(activeNode) ?? closeButton).focus();
}
