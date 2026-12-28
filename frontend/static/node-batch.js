import { renderQueuePlan } from "./queue-plan.js";
import { t } from "./i18n.js";
import { can } from "./permissions.js";
import { profile, dateFormat } from "./time-zone.js";
import { dismissOnBackdrop } from "./dialog-backdrop.js";

const dialog = document.querySelector("#node-batch");
const open = document.querySelector("#batch-open");
const history = document.querySelector("#batch-history");
const form = dialog.querySelector("form");
const { action, queue, reason, slots } = form.elements;
const fields = form.querySelector("fieldset");
const preview = form.querySelector(".batch-plan");
const reports = dialog.querySelector(".batch-reports");
const status = dialog.querySelector('[role="status"]');
const submit = form.querySelector('[type="submit"]');
const cancel = form.querySelector('[type="button"]');
const operations = document.querySelector("#admin-check select[name=operation]");
let selection = [], names, request, timer, ticket, poll;

function permitted() {
  return profile?.adminBatch && can("nodes.manage") && can("nodes.read") && can("queues.read");
}

export function updateBatch(nodes) {
  selection = nodes;
  open.hidden = !permitted();
  open.disabled = !nodes.length;
}

function element(tag, value) {
  const item = document.createElement(tag);
  item.textContent = value;
  return item;
}

function label(value) {
  return t([...operations.options].find(option => option.value === value).dataset.i18n);
}

function reset() {
  clearTimeout(timer);
  ticket = null;
  fields.disabled = false;
  preview.replaceChildren();
  cancel.hidden = true;
  submit.disabled = names.length > 64;
  submit.dataset.i18n = "adminPreview";
  submit.textContent = t("adminPreview");
  const drain = ["drain", "cancel-drain"].includes(action.value);
  queue.parentElement.hidden = queue.disabled = drain;
  reason.parentElement.hidden = reason.disabled = action.value !== "drain";
  slots.parentElement.hidden = slots.disabled = action.value !== "set-queue-slots";
  const hint = { "set-queue-slots":"adminSlotsHint", "clear-queue-errors":"adminClearErrorsHint",
    "suspend-queues":"adminSuspendHint", "resume-queues":"adminResumeHint" }[action.value];
  form.querySelector(".batch-hint").textContent = drain ? t("drainHint") : hint ? t(hint) : "";
  status.textContent = names.length > 64 ? t("batchLimit") : "";
}

function prepare(nodes, previous) {
  clearTimeout(poll);
  request?.abort();
  reports.replaceChildren();
  form.hidden = false;
  names = nodes.map(node => node.name).sort();
  form.querySelector("summary").textContent = t("nodesSelected", { count:names.length });
  form.querySelector("details p").textContent = names.join(", ");
  action.replaceChildren(new Option("—", ""));
  for (const option of operations.options) {
    if (option.value === "check-node" || (option.value === "set-queue-slots" && !profile.adminQueueSlots)) continue;
    action.add(new Option(label(option.value), option.value));
  }
  const queues = new Set(nodes.flatMap(node => (node.queues || []).map(q => q.name)));
  if (previous?.queue) queues.add(previous.queue);
  queue.replaceChildren(new Option("—", ""), ...[...queues].sort().map(name => new Option(name, name)));
  if (queues.size === 1) queue.selectedIndex = 1;
  if (previous?.queue) queue.value = previous.queue;
  action.value = previous?.action || "";
  reason.value = previous?.reason || "";
  slots.value = previous?.slots || "";
  reset();
  action.focus();
}

function showPlan(plan) {
  if ((action.value === "drain" && plan.reason !== reason.value.trim()) || plan.action !== action.value || plan.nodes.join() !== names.join() || plan.items.length !== names.length ||
      plan.items.some((item, i) => item.node !== names[i]) || (!queue.disabled && plan.queue !== queue.value) ||
      (!slots.disabled && plan.slots !== slots.valueAsNumber)) throw new Error();
  const count = renderQueuePlan(preview, plan);
  status.textContent = "";
  cancel.hidden = false;
  if (!count) return;
  if (!plan.confirmation) throw new Error();
  ticket = plan.confirmation;
  submit.disabled = false;
  submit.removeAttribute("data-i18n");
  submit.textContent = label(action.value) + " (" + count + ")";
  timer = setTimeout(() => { reset(); status.textContent = t("adminChanged"); }, 60000);
}

function renderHistory(data, activeID) {
  const expanded = new Set([...reports.querySelectorAll("details[open]")].map(row => row.id));
  const format = dateFormat(document.documentElement.lang, { dateStyle:"short", timeStyle:"medium" });
  reports.replaceChildren();
  if (!activeID) reports.append(element("h3", t("batchHistory") + " (" + data.length + ")"));
  for (const report of data) {
    const row = document.createElement("details");
    row.id = "batch-" + report.id;
    row.open = expanded.has(row.id) || !report.finished || data[0] === report;
    const entries = Object.entries(report.results);
    const done = entries.filter(([,state]) => state !== "batchReady").length;
    row.append(element("summary", [format.format(report.started * 1000), label(report.action), report.queue,
      report.slots, done + "/" + entries.length].filter(Boolean).join(" · ")));
    const meter = document.createElement("progress");
    meter.max = entries.length;
    meter.value = done;
    meter.setAttribute("aria-label", label(report.action));
    row.append(meter);
    if (report.reason) row.append(element("p", report.reason));
    for (const [node, state] of entries) row.append(element("div", node + " · " + t(state === "batchReady" ? "catalogLoading" : state)));
    const failed = entries.filter(([,state]) => ["adminChanged","adminUncertain","accessDenied","nodeSnapshotUnavailable"].includes(state));
    if (report.finished && failed.length && (report.action !== "set-queue-slots" || profile.adminQueueSlots)) {
      const retry = element("button", t("batchRetry"));
      retry.type = "button";
      retry.onclick = () => prepare(failed.map(([name]) => ({ name })), report);
      row.append(retry);
    }
    reports.append(row);
  }
}

async function loadHistory(activeID) {
  const controller = request = new AbortController();
  try {
    const res = await fetch("/api/admin/batches", { signal:AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]) });
    if (!res.ok) throw new Error();
    const all = await res.json();
    if (controller.signal.aborted) return;
    const data = activeID ? all.filter(item => item.id === activeID) : all;
    if (activeID && !data.length) throw new Error();
    renderHistory(data, activeID);
    status.textContent = "";
    if (data.some(item => !item.finished)) poll = setTimeout(loadHistory, 3000, activeID);
  } catch {
    if (!controller.signal.aborted) status.textContent = t("adminCheckFailed");
  }
}

form.onsubmit = async event => {
  event.preventDefault();
  if (submit.disabled || !permitted()) return;
  const confirming = !!ticket;
  clearTimeout(timer);
  const body = new URLSearchParams({ batch:"1", action:action.value });
  for (const name of names) body.append("node", name);
  if (!queue.disabled) body.set("queue", queue.value);
  if (!reason.disabled) body.set("reason", reason.value.trim());
  if (!slots.disabled) body.set("slots", String(slots.valueAsNumber));
  if (ticket) body.set("confirmation", ticket);
  fields.disabled = submit.disabled = cancel.hidden = true;
  status.textContent = t("catalogLoading");
  const controller = request = new AbortController();
  try {
    const res = await fetch("/api/admin/actions/" + (confirming ? "confirm" : "preview"), {
      method:"POST", body, signal:AbortSignal.any([controller.signal, AbortSignal.timeout(23000)]),
    });
    if (controller.signal.aborted) return;
    if (!res.ok) {
      reset();
      status.textContent = t(res.status === 403 ? "accessDenied" : res.status === 409 ? "adminChanged" :
        confirming ? "adminUncertain" : "adminCheckFailed");
      return;
    }
    const data = await res.json();
    if (controller.signal.aborted) return;
    if (!confirming) showPlan(data);
    else {
      form.hidden = true;
      renderHistory([data], data.id);
      if (!data.finished) void loadHistory(data.id);
    }
  } catch {
    if (controller.signal.aborted) return;
    reset();
    status.textContent = t(confirming ? "adminUncertain" : "adminCheckFailed");
  }
};

open.onclick = () => {
  if (!permitted() || !selection.length) return;
  dialog.showModal();
  prepare(selection);
};
history.onclick = () => {
  if (!permitted() || !can("admin.audit.read")) return;
  form.hidden = true;
  reports.replaceChildren();
  status.textContent = t("catalogLoading");
  dialog.showModal();
  void loadHistory();
};
cancel.onclick = reset;
action.onchange = reset;
dialog.querySelector("button").onclick = () => dialog.close();
dismissOnBackdrop(dialog);
dialog.onclose = () => {
  clearTimeout(timer);
  clearTimeout(poll);
  request?.abort();
  reports.replaceChildren();
  preview.replaceChildren();
  ticket = null;
};
for (const name of ["languagechange","permissionschange"]) document.addEventListener(name, () => {
  if (dialog.open) dialog.close();
  updateBatch(selection);
});
