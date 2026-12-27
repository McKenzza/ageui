import { dismissOnBackdrop } from "./dialog-backdrop.js";
import { rememberView } from "./recent-views.js";
import { resetQueueState, updateQueueTargets } from "./queue-state.js";
import { resetQueueConfig } from "./queue-config.js";
import { dateFormat } from "./time-zone.js";
import { shortNode } from "./host-name.js";
import { complexLabel } from "./complex-help.js";
import { t } from "./i18n.js";
import { countOwnQueueJobs, showOwnQueueJobs } from "./jobs.js";
import {
  availabilityRank, cpuText, nodeAvailability, nodeMemoryText, queueName, queueStatus, showNodeDetails,
} from "./node-cards.js";
import { dismissTooltipWithin } from "./tooltip.js";
import { usageMeter } from "./usage-meter.js";

export const queueDetails = document.querySelector("#queue-details");
const closeButton = queueDetails.querySelector("button[type=submit]");
const slotsList = document.querySelector("#queue-details-slots");
const slotsStatus = document.querySelector("#queue-details-slots-status");
const jobCount = document.querySelector("#queue-details-job-count");
const hostList = document.querySelector("#queue-details-hosts");
const hostStatus = document.querySelector("#queue-details-hosts-status");
const nodeList = document.querySelector("#queue-details-nodes");
const nodeStatus = document.querySelector("#queue-details-nodes-status");

const parametersSection = document.querySelector("#queue-parameters");
const mainParameters = document.querySelector("#queue-main-parameters");
const scheduling = document.querySelector("#queue-scheduling");
const extraParameters = document.querySelector("#queue-extra-parameters");

let selectedQueue;
let hostRequest;
let hostMembership;
let liveHosts = [];
let returnTarget;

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

dismissOnBackdrop(queueDetails);
queueDetails.addEventListener("close", () => {
  if (queueDetails.open) return;
  if (!["jobs", "events"].includes(queueDetails.returnValue)) {
    const trigger = document.querySelector(`.queue-usage-name[data-queue="${CSS.escape(selectedQueue)}"]`);
    if (returnTarget) returnTarget.focus({ preventScroll: true });
    else (trigger ?? document.querySelector("#queue-sort-by")).focus();
  }
  hostRequest?.abort();
  hostRequest = undefined;
  resetQueueConfig();
  resetQueueState();
  selectedQueue = undefined;
  returnTarget = undefined;
});

export function showQueueDetails(queue, snapshot, nodeMessage, target) {
  returnTarget = target;
  selectedQueue = queue.name;
  resetQueueConfig(selectedQueue);
  resetQueueState(selectedQueue);
  queueDetails.dataset.object = queue.name;
  hostMembership = undefined;
  extraParameters.open = false;
  scheduling.open = false;
  renderQueueParameters();
  queueDetails.returnValue = "";
  updateQueueDetails([queue], snapshot, nodeMessage);
  queueDetails.showModal();
  rememberView("queues", queue);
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
  renderQueueParameters();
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

function configuredValue(value) {
  switch (value.trim().toUpperCase()) {
    case "INFINITY": return t("complexUnlimited");
    case "NONE": return t("complexNone");
    default: return value.trim();
  }
}

function queueParameterValue(raw) {
  const openingBracket = raw.indexOf("[");
  if (openingBracket === -1) return configuredValue(raw);
  const overrides = raw.slice(openingBracket);
  const pattern = /\[([^=\]]+)=([^\]]*)\]/g;
  const matches = [...overrides.matchAll(pattern)];
  if (overrides.replace(pattern, "").replace(/[\s,]/g, "")) return raw;

  const value = document.createDocumentFragment();
  const base = configuredValue(raw.slice(0, openingBracket).replace(/,\s*$/, ""));
  if (base) value.append(base);
  if (!matches.length) return value;
  const list = document.createElement("ul");
  for (const [, target, setting] of matches) {
    const item = document.createElement("li");
    item.textContent = `${target.trim()} · ${configuredValue(setting)}`;
    list.append(item);
  }
  value.append(list);
  return value;
}

function renderQueueParameters() {
  const parameters = hostMembership?.parameters ?? {};
  const rows = names => names.filter(name => parameters[name]).map(name => {
    return [null, queueParameterValue(parameters[name]), name];
  });
  const primary = rows(["qtype", "pe_list", "seq_no", "priority", "h_rt", "s_rt", "h_vmem", "s_vmem", "calendar", "rerun", "tmpdir"]);
  const settings = rows(["complex_values", "load_thresholds", "suspend_thresholds", "nsuspend",
    "suspend_interval", "notify", "min_cpu_interval", "shell", "shell_start_mode"]);
  const secondary = rows(["h_cpu", "s_cpu", "h_rss", "s_rss", "h_fsize", "s_fsize",
    "h_core", "s_core", "h_data", "s_data", "h_stack", "s_stack"]);
  dismissTooltipWithin(parametersSection);
  parametersSection.hidden = !primary.length && !settings.length && !secondary.length;
  mainParameters.hidden = !primary.length;
  mainParameters.replaceChildren(metrics(primary));
  scheduling.hidden = !settings.length;
  scheduling.querySelector("dl").replaceChildren(metrics(settings));
  extraParameters.hidden = !secondary.length;
  extraParameters.querySelector("dl").replaceChildren(metrics(secondary));
}

document.addEventListener("languagechange", () => {
  if (queueDetails.open) renderQueueParameters();
});

function metrics(values) {
  const fields = document.createDocumentFragment();
  for (const [label, value, resource] of values) {
    const term = document.createElement("dt");
    const text = label ? t(label) : undefined;
    term.append(resource ? complexLabel(resource, text) : text);
    const definition = document.createElement("dd");
    definition.append(value);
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
  const localizedTime = dateFormat(language, { dateStyle: "medium", timeStyle: "short" });

  dismissTooltipWithin(slotsList);
  slotsList.replaceChildren(metrics([
    ["queueDetailsUsedSlots", number(queue?.slots?.used_slots)],
    ["queueAvailableSlots", number(queue?.slots?.available_slots)],
    ["queueReservedSlots", number(queue?.slots?.reserved_slots)],
    ["queueDetailsTotalSlots", number(queue?.slots?.total_slots), "slots"],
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
  updateQueueTargets(liveHosts);
  renderQueueHosts();

  const status = snapshot?.updated_at
    ? timeLabel(snapshot, localizedTime, "nodeSnapshotStale", "nodeSnapshotUpdated")
    : t(nodeMessage || "nodeSnapshotUnavailable");
  nodeStatus.textContent = snapshot?.updated_at && !matches.length ? `${status} · ${t("queueNoNodes")}` : status;

  dismissTooltipWithin(nodeList);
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
      ["nodeCPU", cpuText(node, language), "cpu"],
      ["nodeRAM", nodeMemoryText(node), "mem_used"],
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
