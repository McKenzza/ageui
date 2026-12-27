import { t } from "./i18n.js";
import { can } from "./permissions.js";
import { profile } from "./time-zone.js";

const editor = document.querySelector("#queue-edit");
const form = editor.querySelector("form");
const { field, proposed, resource, removeThreshold, listAction, listEntry } = form.elements;
const submit = form.querySelector('[type="submit"]');
const cancel = form.querySelector('[type="button"]');
const status = form.querySelector('[role="status"]');
const diff = form.querySelector(".queue-diff");
const impact = diff.querySelector(".queue-host-impact");
const [before, after, affected] = diff.querySelectorAll("code");
const refresh = document.querySelector("#queue-config .queue-config-tools button");
let config, reload, ticket, request, timer, original, blocked;

const listHint = form.querySelector(".queue-list-hint");
const hosts = () => field.value === "hostlist";
const listChoices = () => hosts() ? config.hostEntries : config.accessLists;
const listField = name => name === "hostlist" || name === "user_lists" || name === "xuser_lists";
const threshold = () => field.value === "load_thresholds";
const examples = new Map([["DOUBLE","1.5"], ["INT","4"], ["MEMORY","4G"], ["TIME","1:30:00"]]);
let defaults, suffix;

function changeValue() {
  if (listField(field.value)) return listAction.value + "=" + listEntry.value;
  if (!threshold()) return String(proposed.valueAsNumber);
  return resource.value + "=" + (removeThreshold.checked ? "NONE" : proposed.value);
}

function expectedValue() {
  if (listField(field.value)) {
    const next = new Set(defaults);
    if (listAction.value === "add") next.add(listEntry.value);
    else next.delete(listEntry.value);
    return ([...next].join(hosts() ? " " : ",") || "NONE") + suffix;
  }
  if (!threshold()) return changeValue() + suffix;
  const next = new Map(defaults);
  if (removeThreshold.checked) next.delete(resource.value);
  else next.set(resource.value, proposed.value);
  return ([...next].map(pair => pair.join("=")).join(",") || "NONE") + suffix;
}

function updateSubmit() {
  proposed.disabled = !!blocked || removeThreshold.checked || listField(field.value);
  if (listField(field.value)) {
    submit.disabled = !!blocked || !listEntry.value;
    return;
  }
  submit.disabled = !!blocked || !original || !proposed.validity.valid ||
    (threshold() ? !resource.value || (!removeThreshold.checked && (proposed.value === "NONE" || proposed.value === defaults.get(resource.value)))
      : String(proposed.valueAsNumber) === original.split(",")[0]);
}

function selectResource() {
  removeThreshold.checked = false;
  removeThreshold.parentElement.hidden = !defaults.has(resource.value);
  proposed.value = defaults.get(resource.value) || "";
  proposed.placeholder = examples.get(config.thresholdResources[resource.value]) || "";
  reset();
}

function reset(key) {
  clearTimeout(timer);
  request?.abort();
  ticket = undefined;
  diff.hidden = true;
  before.replaceChildren();
  after.replaceChildren();
  impact.hidden = true;
  affected.replaceChildren();
  listAction.disabled = listEntry.disabled = resource.disabled = removeThreshold.disabled = field.disabled = !!blocked;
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

function selectListAction() {
  const remove = listAction.value === "remove";
  const choices = listChoices().filter(name => defaults.has(name) === remove);
  const placeholder = new Option("—", "");
  placeholder.disabled = true;
  listEntry.replaceChildren(placeholder, ...choices.map(name => new Option(name, name)));
  listEntry.value = "";
  reset();
}

function label(element, key) {
  element.dataset.i18n = key;
  element.textContent = t(key);
}

function selectField() {
  form.querySelector('[data-i18n="queueEditHint"]').hidden = hosts();
  original = config?.settings.find(row => row.name === field.value)?.value;
  listAction.parentElement.hidden = listEntry.parentElement.hidden = listHint.hidden = !listField(field.value);
  proposed.parentElement.hidden = listField(field.value);
  listEntry.replaceChildren();
  resource.replaceChildren();
  defaults = undefined;
  resource.parentElement.hidden = !threshold();
  removeThreshold.checked = false;
  removeThreshold.parentElement.hidden = true;
  proposed.value = "";
  proposed.type = threshold() ? "text" : "number";
  proposed.placeholder = "";
  if (threshold() || listField(field.value)) {
    const start = original.search(/,\s*\[/);
    suffix = start < 0 ? "" : original.slice(start);
    const base = start < 0 ? original : original.slice(0,start);
    if (listField(field.value)) {
      defaults = new Set(base === "NONE" ? [] : base.split(hosts() ? /[,\s]+/ : /,/).map(name => name.trim()));
      label(listHint, hosts() ? "queueHostHint" : field.value === "user_lists" ? "queueAclAllow" : "queueAclDeny");
      label(listAction.options[0], hosts() ? "queueHostAdd" : "queueAclAdd");
      label(listAction.options[1], hosts() ? "queueHostRemove" : "queueAclRemove");
      label(listEntry.previousElementSibling, hosts() ? "queueHostEntry" : "queueAclList");
      listAction.options[0].disabled = listChoices().every(name => defaults.has(name));
      listAction.options[1].disabled = !listChoices().some(name => defaults.has(name));
      listAction.value = listAction.options[0].disabled ? "remove" : "add";
      return selectListAction();
    }
    defaults = new Map(base === "NONE" ? [] : base.split(",").map(entry => entry.trim().split("=")));
    const names = Object.keys(config.thresholdResources).sort();
    const ordered = new Set([...defaults.keys(), ...names]);
    resource.replaceChildren(...[...ordered].filter(name => Object.hasOwn(config.thresholdResources, name)).map(name =>
      new Option(name + " (" + config.thresholdResources[name] + ")", name)));
    return selectResource();
  }
  [proposed.min, proposed.max] = ranges.get(field.value) || ["", ""];
  proposed.value = original?.split(",")[0] || "";
  suffix = original?.slice(proposed.value.length) || "";
  reset();
}

export function setQueueEditor(data, onSaved) {
  blocked = undefined;
  config = data;
  reload = onSaved;
  editor.open = false;
  refresh.disabled = false;
  const fields = data?.settings.filter(row => {
    if (row.name === "hostlist") return Array.isArray(data.hostEntries) && data.hostEntries.length > 0;
    if (listField(row.name)) return Array.isArray(data.accessLists) && data.accessLists.length > 0;
    if (row.name === "load_thresholds") return Object.keys(data.thresholdResources || {}).length > 0;
    if (!ranges.has(row.name)) return false;
    const pattern = row.name === "priority" ? /^-?[0-9]+(,\s*\[@?[\w.-]+=-?[0-9]+\])*$/ :
      /^[0-9]+(,\s*\[@?[\w.-]+=[0-9]+\])*$/;
    return pattern.test(row.value);
  }) || [];
  editor.hidden = !(profile?.queueConfigEdit && can("queues.configure") && data?.revision && fields.length);
  field.replaceChildren(...fields.map(({ name }) => {
    const range = ranges.get(name);
    return new Option(range ? name + " (" + range.join(" … ") + ")" : name, name);
  }));
  selectField();
}

// Highlight the changed default separately from the unchanged override list.
function showValue(container, value) {
  const base = value.slice(0, value.length - suffix.length);
  const mark = document.createElement("mark");
  mark.textContent = base;
  container.replaceChildren(mark, value.slice(base.length));
}

form.onsubmit = async event => {
  event.preventDefault();
  if (submit.disabled || editor.hidden || !editor.open || !can("queues.configure")) return;
  const confirming = !!ticket;
  clearTimeout(timer);
  const value = changeValue();
  const body = new URLSearchParams({action:"configure-queue", queue:config.queue, revision:config.revision, field:field.value, value});
  if (ticket) body.set("confirmation", ticket);
  listAction.disabled = listEntry.disabled = resource.disabled = removeThreshold.disabled = proposed.disabled = field.disabled = submit.disabled = cancel.disabled = refresh.disabled = true;
  status.dataset.i18n = "catalogLoading";
  status.textContent = t("catalogLoading");
  const controller = request = new AbortController();
  try {
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(23000)]);
    const response = await fetch("/api/admin/actions/" + (confirming ? "confirm" : "preview"), {method:"POST", body, signal});
    if (controller.signal.aborted) return;
    if (response.status === 401) return location.replace("/login");
    if (!response.ok) {
      if (response.status === 400 && threshold()) return reset("queueEditInvalid");
      if (response.status === 403) blocked = "accessDenied";
      else if (response.status === 409) {
        const error = await response.json().catch(() => null);
        if (controller.signal.aborted) return;
        if (error?.code === "admin_slots_conflict") return reset("adminSlotsConflict");
        blocked = error?.code === "queue_host_conflict" ? "queueHostConflict" : "queueEditStale";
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
        plan.field !== field.value || plan.before !== original || plan.after !== expectedValue() ||
        (threshold() && plan.resourceType !== config.thresholdResources[resource.value])) throw new Error();
    if (hosts()) {
      const names = plan.affectedHosts ?? [];
      if (!Array.isArray(names) || names.some(name => typeof name !== "string")) throw new Error();
      label(impact.querySelector("strong"), listAction.value === "add" ? "queueHostCreate" : "queueHostDelete");
      affected.textContent = names.length + (names.length ? " · " + names.join(", ") : "");
      impact.hidden = false;
    }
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

listAction.onchange = selectListAction;
listEntry.onchange = () => reset();
resource.onchange = selectResource;
removeThreshold.onchange = () => reset();
field.onchange = selectField;
proposed.oninput = updateSubmit;
cancel.onclick = () => {
  if (ticket) {
    reset();
    (listField(field.value) ? listEntry : proposed).focus();
  } else editor.open = false;
};
editor.ontoggle = () => {
  if (!editor.open && config) {
    refresh.disabled = false;
    selectField();
  }
};
