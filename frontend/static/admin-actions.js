import { openMaintenance, closeMaintenance } from "./maintenance.js";
import { t } from "./i18n.js";
import { can } from "./permissions.js";
import { dateFormat, profile } from "./time-zone.js";

const form = document.querySelector("#admin-check");
const node = form.elements.node;
const submit = form.querySelector('[type="submit"]');
const cancel = form.querySelector('[type="button"]');
const targets = form.querySelector("ul");
const status = form.querySelector('[role="status"]');
const controls = form.querySelector("#queue-controls");
const operation = form.elements.operation;
const choices = controls.querySelector("fieldset");
const options = choices.querySelector("div");
let request, timer, confirmation, nodes = [];
const slots = form.elements.slots;
const resize = "set-queue-slots";
const reason = form.elements.reason;
const progress = form.querySelector("#drain-status");
let drainRequest, poll, drain;
const drainLabels = new Map([["drain", "drainStart"], ["cancel-drain", "drainCancel"]]);

const executionHints = new Map([["suspend-queues", "adminSuspendHint"], ["resume-queues", "adminResumeHint"]]);

function actionHint() {
  if (operation.value === resize) return "adminSlotsHint";
  if (operation.value === "clear-queue-errors") return "adminClearErrorsHint";
  if (drainLabels.has(operation.value)) return "drainHint";
  return executionHints.get(operation.value) || (choices.hidden ? "adminCheckHint" : "adminChoose");
}

function showDrain() {
  progress.hidden = !drain;
  if (!drain) return;
  const format = dateFormat(document.documentElement.lang, { dateStyle: "short", timeStyle: "medium" });
  const p = drain.progress;
  const state = drain.cancelling ? "drainCancelling" :
    !p && Date.now() - drain.started * 1000 < 60000 ? "catalogLoading" :
    !p || Date.now() - p.checked * 1000 > 60000 ? "nodeSnapshotUnavailable" :
    !p.disabled ? "drainIncomplete" : p.jobs || p.slots ? "drainWaiting" : p.queues?.length ? "maintenanceQueuesReady" : "drainReady";
  const parts = [t(state), drain.owner, format.format(drain.started * 1000), drain.reason];
  if (p?.queues) parts.push(p.queues.join(", "));
  if (p) parts.push(t("drainJobs") + " " + p.jobs, t("slots") + " " + p.slots, format.format(p.checked * 1000));
  progress.textContent = parts.join(" · ");
}

function drainOptions(active) {
  for (const option of operation.options) {
    if (drainLabels.has(option.value)) {
      option.hidden = option.disabled = active == null || active !== (option.value === "cancel-drain");
    } else if (option.value === resize) {
      option.hidden = !profile?.adminQueueSlots;
      option.disabled = option.hidden || !!active;
    } else if (option.value === "clear-queue-errors") {
      option.hidden = !profile?.adminQueueClear;
      option.disabled = option.hidden || !!active;
    } else if (executionHints.has(option.value)) {
      option.hidden = !profile?.adminQueueExecution;
      option.disabled = option.hidden || !!active;
    } else if (option.value !== "check-node") option.disabled = !!active;
  }
}

async function refreshDrain(background = false) {
  clearTimeout(poll);
  drainRequest?.abort();
  if (!background) {
    drain = null;
    drainOptions(null);
    showDrain();
  }
  if (!node.value || !profile?.adminDrain || controls.hidden) return;
  const controller = drainRequest = new AbortController();
  try {
    const response = await fetch("/api/admin/drain?" + new URLSearchParams({ node: node.value }),
      { signal: AbortSignal.any([controller.signal, AbortSignal.timeout(12000)]) });
    if (!response.ok) throw new Error();
    const result = await response.json();
    if (controller.signal.aborted) return;
    if (background && result?.id !== drain?.id && !operation.disabled && operation.value !== "check-node") {
      operation.value = "check-node";
      queues();
      message("adminChanged");
    }
    drain = result;
    drainOptions(!!drain);
    showDrain();
  } catch {
    if (controller.signal.aborted) return;
    drain = null;
    drainOptions(null);
    progress.hidden = false;
    progress.textContent = t("nodeSnapshotUnavailable");
  }
  poll = setTimeout(() => refreshDrain(true), 15000);
}

document.addEventListener("languagechange", showDrain);
reason.oninput = slots.oninput = updateSubmit;

function selection() {
  return [...options.querySelectorAll("input:checked")].map(input => input.value);
}

function updateSubmit() {
  const count = selection().length;
  submit.disabled = !node.value || (operation.value === resize && (!slots.validity.valid || count !== 1)) ||
    (operation.value === "drain" && !reason.value.trim()) || (!choices.hidden && (!count || count > 64));
}

function selectableQueue(state) {
  if (state == null) return false;
  if (operation.value === resize) return true;
  if (operation.value === "clear-queue-errors") return state.includes("E");
  if (executionHints.has(operation.value)) {
    return !/[SCA]/.test(state) && state.includes("s") === (operation.value === "resume-queues");
  }
  return state.includes("d") === (operation.value === "enable-queues");
}

function queues() {
  slots.parentElement.hidden = slots.disabled = operation.value !== resize;
  slots.value = "";
  reason.parentElement.hidden = reason.disabled = operation.value !== "drain";
  choices.hidden = operation.value === "check-node" || drainLabels.has(operation.value);
  options.replaceChildren();
  if (!choices.hidden) {
    for (const queue of nodes.find(item => item.name === node.value)?.queues ?? []) {
      const label = document.createElement("label");
      const input = document.createElement("input");
      input.type = operation.value === resize ? "radio" : "checkbox";
      if (operation.value === resize) input.name = "queue";
      input.value = queue.name;
      input.disabled = !selectableQueue(queue.state);
      label.append(input, queue.name + (queue.state ? " · " + queue.state : ""));
      if (operation.value === resize && Number.isInteger(queue.total_slots)) {
        label.append(" · " + queue.total_slots);
      }
      options.append(label);
    }
  }
  updateSubmit();
  message(actionHint());
}

operation.onchange = queues;
node.onchange = () => {
  operation.value = "check-node";
  reason.value = "";
  queues();
  refreshDrain();
};
choices.onchange = updateSubmit;

function message(key) {
  status.dataset.i18n = key;
  status.textContent = t(key);
}

function reset() {
  clearTimeout(timer);
  confirmation = undefined;
  targets.replaceChildren();
  cancel.hidden = true;
  slots.disabled = operation.value !== resize;
  reason.disabled = operation.value !== "drain";
  node.disabled = operation.disabled = choices.disabled = false;
  updateSubmit();
  submit.dataset.i18n = "adminPreview";
  submit.textContent = t("adminPreview");
  message(actionHint());
}

export function closeAdminCheck() {
  closeMaintenance();
  request?.abort();
  node.replaceChildren();
  reason.value = "";
  refreshDrain();
  nodes = [];
  operation.value = "check-node";
  queues();
  reset();
}

export async function openAdminCheck(selectedNode) {
  closeAdminCheck();
  controls.hidden = !(profile?.adminQueueActions && can("nodes.manage"));
  form.hidden = !(profile?.adminActions && can("nodes.read") && can("queues.read"));
  document.querySelector("#admin-inactive").hidden = !form.hidden;
  if (form.hidden) return;
  const controller = request = new AbortController();
  message("catalogLoading");
  try {
    const response = await fetch("/api/nodes/status", { signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]) });
    if (!response.ok) throw new Error();
    const snapshot = await response.json();
    if (controller.signal.aborted) return;
    nodes = snapshot.nodes.filter(item => item.queues?.length);
    const names = nodes.map(item => item.name);
    if (!names.length) throw new Error();
    node.replaceChildren(...names.map(name => new Option(name, name)));
    if (profile?.adminDrain && !controls.hidden && can("admin.announcements.manage")) openMaintenance(nodes);
    if (selectedNode) {
      node.value = selectedNode;
      if (!node.value) throw new Error();
    }
    reset();
    refreshDrain();
  } catch {
    if (!controller.signal.aborted) message("nodeSnapshotUnavailable");
  }
}

cancel.onclick = () => {
  reset();
  node.focus();
};

form.onsubmit = async event => {
  event.preventDefault();
  if (submit.disabled || !node.value) return;
  const confirming = !!confirmation;
  const action = operation.value;
  const change = action !== "check-node";
  const selected = selection();
  const body = new URLSearchParams({ action, node: node.value });
  const drainLabel = drainLabels.get(action);
  if (action === resize) body.set("slots", String(slots.valueAsNumber));
  if (action === "drain") body.set("reason", reason.value.trim());
  if (change && !drainLabel) for (const name of selected) body.append("queue", name);
  if (confirming) body.set("confirmation", confirmation);
  clearTimeout(timer);
  slots.disabled = reason.disabled = submit.disabled = node.disabled = operation.disabled = choices.disabled = cancel.hidden = true;
  message("catalogLoading");
  const controller = request = new AbortController();
  try {
    const response = await fetch("/api/admin/actions/" + (confirming ? "confirm" : "preview"), {
      method: "POST", body, signal: AbortSignal.any([controller.signal, AbortSignal.timeout(22000)]),
    });
    if (controller.signal.aborted) return;
    if (!response.ok) {
      reset();
      message(response.status === 403 ? "accessDenied" : response.status === 409 ? (action === resize && !confirming ? "adminSlotsConflict" : "adminChanged") : confirming && change ? "adminUncertain" : "adminCheckFailed");
    } else if (confirming) {
      if (response.status !== 204) throw new Error();
      reset();
      if (change) {
        reason.value = "";
        operation.value = "check-node";
        queues();
      }
      message(drainLabel ? "drainUpdated" : change ? "adminSubmitted" : "adminVerified");
    } else {
      const plan = await response.json();
      if (controller.signal.aborted) return;
      if (!plan.confirmation || plan.node !== node.value || !Array.isArray(plan.targets) || (!drainLabel && !plan.targets.length) ||
          (drainLabel && plan.action !== action) ||
          (action === "cancel-drain" && (!drain || drain.id !== plan.drainId)) ||
          (change && !drainLabel && (plan.action !== action || plan.targets.length !== selected.length ||
            !selected.every(name => plan.targets.some(item => item.name === name + "@" + node.value))))) throw new Error();
      confirmation = plan.confirmation;
      targets.replaceChildren(...plan.targets.map(item => {
        const row = document.createElement("li");
        row.textContent = item.name + " · " + item.used_slots + "/" + item.total_slots + (item.state ? " · " + item.state : "");
        if (action === resize) {
          if (plan.slots !== slots.valueAsNumber || !Number.isInteger(item.reserved_slots)) throw new Error();
          row.textContent = item.name + " · " + item.total_slots + " → " + plan.slots + " · " + item.used_slots + " + " + item.reserved_slots;
        }
        if (executionHints.has(action)) {
          const { count, jobs } = plan.impact[item.name];
          if (!Number.isInteger(count) || count < 0 || !Array.isArray(jobs) || count < jobs.length) throw new Error();
          const title = document.createElement("span");
          title.dataset.i18n = "jobsTab";
          title.textContent = t("jobsTab");
          row.append(" · ", title, " " + count, ...jobs.map(id => " #" + id), count > jobs.length ? " …" : "");
        }
        return row;
      }));
      submit.dataset.i18n = change ? operation.selectedOptions[0].dataset.i18n : "adminConfirm";
      submit.textContent = t(submit.dataset.i18n);
      submit.disabled = cancel.hidden = false;
      if (action === resize || executionHints.has(action) || action === "clear-queue-errors") message(actionHint());
      else message(drainLabel && !plan.targets.length ? "drainNoChanges" : change ? "adminChangeTargets" : "adminCheckTargets");
      timer = setTimeout(() => {
        reset();
        message("adminChanged");
      }, 60000);
    }
  } catch {
    if (controller.signal.aborted) return;
    reset();
    message(confirming && change ? "adminUncertain" : "adminCheckFailed");
  }
  if (confirming && change) refreshDrain();
  submit.focus();
};
