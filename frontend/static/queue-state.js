import { t } from "./i18n.js";
import { can } from "./permissions.js";
import { profile } from "./time-zone.js";
import { renderQueuePlan } from "./queue-plan.js";

const panel = document.querySelector("#queue-state");
const form = panel.querySelector("form");
const { target, operation } = form.elements;
const preview = form.querySelector(".batch-plan");
const submit = form.querySelector('[type="submit"]');
const cancel = form.querySelector('[type="button"]');
const status = form.querySelector('[role="status"]');
const actions = new Map([
  ["enable-queues", "adminEnable"], ["disable-queues", "adminDisable"],
  ["suspend-queues", "adminSuspend"], ["resume-queues", "adminResume"],
  ["clear-queue-errors", "adminClearErrors"],
]);
const warnings = new Map([
  ["suspend-queues", "adminSuspendHint"], ["resume-queues", "adminResumeHint"],
  ["clear-queue-errors", "adminClearErrorsHint"],
]);
let queue, request, ticket, timer, hosts = [], pendingHosts;

function permitted() {
  return profile?.queueState && can("queues.manage") && can("admin.open") && can("queues.read") && can("nodes.read");
}

function reset(message) {
  request?.abort();
  clearTimeout(timer);
  ticket = undefined;
  target.disabled = operation.disabled = false;
  if (pendingHosts) updateQueueTargets(pendingHosts);
  preview.replaceChildren();
  cancel.hidden = true;
  submit.textContent = t("adminPreview");
  submit.disabled = !target.value || !operation.value;
  const key = message || warnings.get(operation.value);
  status.textContent = key ? t(key) : "";
}

export function resetQueueState(name) {
  queue = name;
  hosts = [];
  pendingHosts = undefined;
  panel.open = false;
  panel.hidden = !queue || !permitted();
  operation.replaceChildren(new Option("—", ""), ...[...actions].map(([value, key]) => new Option(t(key), value)));
  target.replaceChildren(new Option("—", ""), new Option(t("queueStateAll"), "*"));
  reset();
}

export function updateQueueTargets(nodes) {
  if (panel.hidden) return;
  if (target.disabled) {
    pendingHosts = nodes;
    return;
  }
  pendingHosts = undefined;
  const next = [...new Set(nodes)].sort();
  if (next.join() === hosts.join()) return;
  hosts = next;
  const selected = target.value;
  target.replaceChildren(new Option("—", ""), new Option(t("queueStateAll"), "*"),
    ...hosts.map(node => new Option(queue + "@" + node, node)));
  target.value = selected;
  if (selected && !target.value) submit.disabled = true;
}

function showPreview(data, scope) {
  if (data.scope !== scope || data.queue !== queue || data.action !== operation.value ||
      !data.items?.length || data.nodes?.length !== data.items.length ||
      (scope === "instance" && (data.nodes.length !== 1 || data.nodes[0] !== target.value)) ||
      data.items.some((item, i) => item.node !== data.nodes[i] || (item.status === "batchReady" &&
        (item.targets?.length !== 1 || item.targets[0].name !== queue + "@" + item.node)))) throw new Error();
  const count = renderQueuePlan(preview, data);
  cancel.hidden = false;
  const warning = warnings.get(operation.value);
  status.textContent = warning ? t(warning) : "";
  if (!count) return;
  if (!data.confirmation) throw new Error();
  ticket = data.confirmation;
  submit.textContent = t(actions.get(operation.value)) + " (" + count + ")";
  submit.disabled = false;
  timer = setTimeout(() => reset("adminChanged"), 60000);
}

form.onsubmit = async event => {
  event.preventDefault();
  if (submit.disabled || !permitted() || !queue || !target.value || !actions.has(operation.value)) return;
  const confirming = !!ticket;
  const scope = target.value === "*" ? "queue" : "instance";
  const body = new URLSearchParams({ action:operation.value, queue, scope });
  if (scope === "instance") body.set("node", target.value);
  if (confirming) body.set("confirmation", ticket);
  clearTimeout(timer);
  target.disabled = operation.disabled = submit.disabled = cancel.hidden = true;
  status.textContent = t("catalogLoading");
  const controller = request = new AbortController();
  try {
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(23000)]);
    const response = await fetch("/api/admin/actions/" + (confirming ? "confirm" : "preview"), {method:"POST", body, signal});
    if (controller.signal.aborted) return;
    if (response.status === 401) return location.replace("/login");
    if (!response.ok) {
      const error = {403:"accessDenied", 404:"queueNoNodes", 409:"adminChanged", 413:"queueStateLimit"}[response.status];
      reset(error || (confirming ? "adminUncertain" : "adminCheckFailed"));
    } else if (confirming) {
      if (response.status !== 204) throw new Error();
      operation.value = "";
      reset("adminSubmitted");
    } else {
      const data = await response.json();
      if (!controller.signal.aborted) showPreview(data, scope);
    }
  } catch {
    if (!controller.signal.aborted) reset(confirming ? "adminUncertain" : "adminCheckFailed");
  }
};

target.onchange = operation.onchange = cancel.onclick = () => reset();
panel.ontoggle = () => { if (!panel.open) reset(); };
for (const name of ["languagechange", "permissionschange"]) document.addEventListener(name, () => {
  const previous = pendingHosts ?? hosts;
  resetQueueState(queue);
  updateQueueTargets(previous);
});
