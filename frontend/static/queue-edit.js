import { t } from "./i18n.js";
import { can } from "./permissions.js";
import { profile } from "./time-zone.js";

const editor = document.querySelector("#queue-edit");
const form = editor.querySelector("form");
const { field, proposed } = form.elements;
const submit = form.querySelector('[type="submit"]');
const cancel = form.querySelector('[type="button"]');
const status = form.querySelector('[role="status"]');
const diff = form.querySelector(".queue-diff");
const [before, after] = diff.querySelectorAll("code");
const refresh = document.querySelector("#queue-config .queue-config-tools button");
let config, reload, ticket, request, timer, original, blocked;

function updateSubmit() {
  submit.disabled = !!blocked || !proposed.validity.valid || String(proposed.valueAsNumber) === original?.split(",")[0];
}

function reset(key) {
  clearTimeout(timer);
  request?.abort();
  ticket = undefined;
  diff.hidden = true;
  before.replaceChildren();
  after.replaceChildren();
  proposed.disabled = field.disabled = !!blocked;
  cancel.disabled = false;
  key = blocked || key;
  status.textContent = key ? t(key) : "";
  if (key) status.dataset.i18n = key;
  else delete status.dataset.i18n;
  submit.dataset.i18n = "queueEditPreview";
  submit.textContent = t("queueEditPreview");
  updateSubmit();
}

const ranges = new Map([
  ["seq_no", [0, 4294967295]],
  ["slots", [1, 65535]],
  ["priority", [-20, 20]],
]);

function selectField() {
  [proposed.min, proposed.max] = ranges.get(field.value) || ["", ""];
  original = config?.settings.find(row => row.name === field.value)?.value;
  proposed.value = original?.split(",")[0] || "";
  reset();
}

export function setQueueEditor(data, onSaved) {
  blocked = undefined;
  config = data;
  reload = onSaved;
  editor.open = false;
  refresh.disabled = false;
  const fields = data?.settings.filter(row => ranges.has(row.name) &&
    (row.name === "priority" ? /^-?[0-9]+(,\s*\[@?[\w.-]+=-?[0-9]+\])*$/.test(row.value) :
    /^[0-9]+(,\s*\[@?[\w.-]+=[0-9]+\])*$/.test(row.value))) || [];
  editor.hidden = !(profile?.queueConfigEdit && can("queues.configure") && data?.revision && fields.length);
  field.replaceChildren(...fields.map(row => new Option(row.name + " (" + ranges.get(row.name).join(" … ") + ")", row.name)));
  selectField();
}

// Highlight the changed default separately from the unchanged override list.
function showValue(container, value) {
  const base = value.split(",")[0];
  const mark = document.createElement("mark");
  mark.textContent = base;
  container.replaceChildren(mark, value.slice(base.length));
}

form.onsubmit = async event => {
  event.preventDefault();
  if (submit.disabled || editor.hidden || !editor.open || !can("queues.configure")) return;
  const confirming = !!ticket;
  clearTimeout(timer);
  const value = String(proposed.valueAsNumber);
  const body = new URLSearchParams({action:"configure-queue", queue:config.queue, revision:config.revision, field:field.value, value});
  if (ticket) body.set("confirmation", ticket);
  proposed.disabled = field.disabled = submit.disabled = cancel.disabled = refresh.disabled = true;
  status.dataset.i18n = "catalogLoading";
  status.textContent = t("catalogLoading");
  const controller = request = new AbortController();
  try {
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(23000)]);
    const response = await fetch("/api/admin/actions/" + (confirming ? "confirm" : "preview"), {method:"POST", body, signal});
    if (controller.signal.aborted) return;
    if (response.status === 401) return location.replace("/login");
    if (!response.ok) {
      if (response.status === 403) blocked = "accessDenied";
      else if (response.status === 409) {
        const error = await response.json().catch(() => null);
        if (controller.signal.aborted) return;
        if (error?.code === "admin_slots_conflict") return reset("adminSlotsConflict");
        blocked = "queueEditStale";
      } else if (confirming) blocked = "adminUncertain";
      reset("queueConfigFailed");
      return;
    }
    if (confirming) {
      if (response.status !== 204) throw new Error();
      void reload();
      return;
    }
    const plan = await response.json();
    if (controller.signal.aborted) return;
    if (!plan.confirmation || plan.queue !== config.queue || plan.revision !== config.revision ||
        plan.field !== field.value || plan.before !== original || plan.after !== value + original.slice(original.split(",")[0].length)) throw new Error();
    ticket = plan.confirmation;
    showValue(before, plan.before);
    showValue(after, plan.after);
    diff.hidden = false;
    status.textContent = "";
    delete status.dataset.i18n;
    submit.disabled = cancel.disabled = false;
    submit.dataset.i18n = "queueEditApply";
    submit.textContent = t("queueEditApply");
    timer = setTimeout(() => reset("adminChanged"), 60000);
  } catch {
    if (controller.signal.aborted) return;
    if (confirming) blocked = "adminUncertain";
    reset("queueConfigFailed");
  } finally {
    if (request === controller && config) refresh.disabled = false;
  }
};

field.onchange = selectField;
proposed.oninput = updateSubmit;
cancel.onclick = () => {
  if (ticket) {
    reset();
    proposed.focus();
  } else editor.open = false;
};
editor.ontoggle = () => {
  if (!editor.open && config) {
    refresh.disabled = false;
    selectField();
  }
};
