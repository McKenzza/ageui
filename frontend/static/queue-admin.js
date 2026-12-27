import { can } from "./permissions.js";
import { profile } from "./time-zone.js";
import { resetQueueConfig } from "./queue-config.js";
import { resetQueueState, updateQueueTargets } from "./queue-state.js";

const panel = document.querySelector("#queue-administration");
const picker = panel.querySelector("select");
const state = panel.querySelector("#queue-state");
let snapshot;

export function canAdministerQueues() {
  return can("admin.open") && can("queues.read") && can("nodes.read") &&
    Boolean(profile?.queueConfig || (profile?.queueState && can("queues.manage")));
}

function targets() {
  const hosts = snapshot?.nodes.filter(node =>
    node.queues.some(instance => instance.name.split("@")[0] === picker.value));
  updateQueueTargets((hosts ?? []).map(node => node.name));
}

function selectQueue() {
  resetQueueConfig(picker.value);
  resetQueueState(picker.value);
  state.open = !state.hidden;
  targets();
}

picker.onchange = selectQueue;

export function updateQueueAdmin(queues, nodes, message) {
  if (panel.hidden) return;
  snapshot = nodes;
  const selected = picker.value;
  const names = new Set((queues ?? []).map(queue => queue.name));
  if (selected) names.add(selected);
  picker.replaceChildren(new Option("—", ""), ...Array.from(names, name => new Option(name, name)));
  picker.value = selected;
  panel.querySelector('[role="status"]').textContent = message;
  targets();
}

export function showQueueAdmin(name) {
  if (panel.hidden && name === undefined) return;
  panel.hidden = name === undefined || !canAdministerQueues();
  snapshot = undefined;
  picker.replaceChildren();
  if (!panel.hidden && name) picker.add(new Option(name, name));
  selectQueue();
  if (!panel.hidden) panel.dispatchEvent(new Event("loadqueues"));
}
