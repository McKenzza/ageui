import { t } from "./i18n.js";
import { can } from "./permissions.js";
import { profile } from "./time-zone.js";

const form = document.querySelector("#admin-check");
const node = form.elements.node;
const submit = form.querySelector('[type="submit"]');
const cancel = form.querySelector('[type="button"]');
const targets = form.querySelector("ul");
const status = form.querySelector('[role="status"]');
let request, timer, confirmation;

function message(key) {
  status.dataset.i18n = key;
  status.textContent = t(key);
}

function reset() {
  clearTimeout(timer);
  confirmation = undefined;
  targets.replaceChildren();
  cancel.hidden = true;
  node.disabled = false;
  submit.disabled = !node.value;
  submit.dataset.i18n = "adminPreview";
  submit.textContent = t("adminPreview");
  message("adminCheckHint");
}

export function closeAdminCheck() {
  request?.abort();
  node.replaceChildren();
  reset();
}

export async function openAdminCheck() {
  closeAdminCheck();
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
    const names = snapshot.nodes.filter(item => item.queues?.length).map(item => item.name);
    if (!names.length) throw new Error();
    node.replaceChildren(...names.map(name => new Option(name, name)));
    reset();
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
  const body = new URLSearchParams({ action: "check-node", node: node.value });
  if (confirming) body.set("confirmation", confirmation);
  clearTimeout(timer);
  submit.disabled = node.disabled = cancel.hidden = true;
  message("catalogLoading");
  const controller = request = new AbortController();
  try {
    const response = await fetch("/api/admin/actions/" + (confirming ? "confirm" : "preview"), {
      method: "POST", body, signal: AbortSignal.any([controller.signal, AbortSignal.timeout(22000)]),
    });
    if (controller.signal.aborted) return;
    if (!response.ok) {
      reset();
      message(response.status === 403 ? "accessDenied" : response.status === 409 ? "adminChanged" : "adminCheckFailed");
    } else if (confirming) {
      if (response.status !== 204) throw new Error();
      reset();
      message("adminVerified");
    } else {
      const plan = await response.json();
      if (controller.signal.aborted) return;
      if (!plan.confirmation || plan.node !== node.value || !plan.targets.length) throw new Error();
      confirmation = plan.confirmation;
      targets.replaceChildren(...plan.targets.map(item => {
        const row = document.createElement("li");
        row.textContent = item.name + " · " + item.used_slots + "/" + item.total_slots + (item.state ? " · " + item.state : "");
        return row;
      }));
      submit.dataset.i18n = "adminConfirm";
      submit.textContent = t("adminConfirm");
      submit.disabled = cancel.hidden = false;
      message("adminCheckTargets");
      timer = setTimeout(() => {
        reset();
        message("adminChanged");
      }, 60000);
    }
  } catch {
    if (controller.signal.aborted) return;
    reset();
    message("adminCheckFailed");
  }
  submit.focus();
};
