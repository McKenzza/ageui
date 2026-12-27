import { showSystem } from "./system.js";
import { t } from "./i18n.js";
import { can } from "./permissions.js";
import { dateFormat, dayStart, profile } from "./time-zone.js";
import { openAdminCheck, closeAdminCheck } from "./admin-actions.js";

const nav = document.querySelector("#admin-nav");
const system = document.querySelector("#admin-system");
const nodes = document.querySelector("#admin-nodes");
const audit = document.querySelector("#admin-audit");
const view = document.querySelector("#audit");
const form = view.querySelector("form");
const status = view.querySelector('[role="status"]');
const list = view.querySelector("#audit-list");
const [previous, next] = view.querySelectorAll(":scope > button");
const actions = { hold: "jobHold", resume: "jobResume", cancel: "jobCancel", job: "auditJob",
  "drain.preview": "drainPreview", "drain.confirm": "drainStart",
  "cancel-drain.preview": "drainCancelPreview", "cancel-drain.confirm": "drainCancel",
  "disable-queues.preview": "adminDisablePreview", "disable-queues.confirm": "adminDisable",
  "suspend-queues.preview": "adminSuspendPreview", "suspend-queues.confirm": "adminSuspend",
  "resume-queues.preview": "adminResumePreview", "resume-queues.confirm": "adminResume",
  "configure-queue.preview": "queueEditPreview", "configure-queue.confirm": "queueEditApply",
  "batch.preview": "batchPreview", "batch.confirm": "batchTitle",
  "set-queue-slots.preview": "adminSlotsPreview", "set-queue-slots.confirm": "adminSetSlots",
  "clear-queue-errors.preview": "adminClearErrorsPreview", "clear-queue-errors.confirm": "adminClearErrors",
  "enable-queues.preview": "adminEnablePreview", "enable-queues.confirm": "adminEnable",
  "check-node.preview": "auditPreview", "check-node.confirm": "auditConfirm" };
const results = { success: "auditSuccess", denied: "auditDenied", failed: "auditFailure" };
const headings = ["auditTime", "auditUser", "auditAction", "eventsObject", "auditResult"];
let request, page, filters;
let cursors = [];

function options(select, choices) {
  const value = select.value;
  select.replaceChildren(new Option(t("inboxAll"), ""));
  for (const [id, key] of Object.entries(choices)) select.add(new Option(t(key), id));
  select.value = value;
}

function cell(parent, text, tag = "span") {
  const el = document.createElement(tag);
  el.textContent = text || "—";
  parent.append(el);
  return el;
}

function state(value) {
  return ["running", "pending", "held", "suspended"].includes(value) ? t(value) : value;
}

function render() {
  list.replaceChildren();
  if (!page?.entries.length) return;
  const format = dateFormat(document.documentElement.lang, { dateStyle: "short", timeStyle: "medium" });
  const header = document.createElement("div");
  list.append(header);
  for (const key of headings) cell(header, t(key));
  for (const e of page.entries) {
    const row = document.createElement("details");
    const summary = document.createElement("summary");
    row.append(summary);
    cell(summary, format.format(e.time * 1000));
    cell(summary, e.user);
    cell(summary, t(actions[e.action]));
    cell(summary, e.object);
    cell(summary, t(results[e.result])).className = "audit-" + e.result;
    const dl = document.createElement("dl");
    const queueAction = e.action.startsWith("clear-queue-errors.") || e.action.includes("-queues.") || e.action.includes("drain.");
    for (const [label, value] of [["IP", e.ip], [t("auditMethod"), e.method?.toUpperCase()],
      [t("auditRole"), t("profileRole_" + e.role)], [t(e.action.includes("drain.") && e.result === "success" ? "drainReason" : "auditReason"), e.reason],
      [t(queueAction ? "queuesTab" : "auditPrevious"), queueAction ? e.before : state(e.before)],
      [t("auditCurrent"), state(e.after)], [t("auditRequest"), e.requestId]]) {
      cell(dl, label, "dt");
      cell(dl, value, "dd");
    }
    row.append(dl);
    list.append(row);
  }
}

function message(key) {
  status.hidden = !key;
  status.textContent = key ? t(key) : "";
  status.dataset.key = key || "";
}

async function load(stack) {
  request?.abort();
  const controller = request = new AbortController();
  const query = new URLSearchParams(filters);
  if (stack.length) query.set("cursor", stack.at(-1));
  page = undefined;
  list.replaceChildren();
  previous.hidden = next.hidden = true;
  message("catalogLoading");
  try {
    const response = await fetch("/api/admin/audit?" + query, {
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
    });
    if (!response.ok) throw new Error();
    const data = await response.json();
    if (controller.signal.aborted) return;
    cursors = stack;
    page = data;
    render();
    message(page.entries.length ? "" : "auditEmpty");
    previous.hidden = !stack.length;
    next.hidden = !page.next;
    view.closest("dialog").scrollTop = 0;
  } catch {
    if (!controller.signal.aborted) message("auditFailed");
  }
}

function apply() {
  filters = new URLSearchParams();
  for (const [key, value] of new FormData(form)) {
    if (!value) continue;
    if (key === "from" || key === "to") {
      const date = new Date(value + "T00:00");
      if (key === "to") date.setDate(date.getDate() + 1);
      filters.set(key, dayStart(date));
    } else if (value.trim()) filters.set(key, value.trim());
  }
  void load([]);
}

function labels() {
  options(form.elements.action, actions);
  options(form.elements.result, results);
  if (status.dataset.key) message(status.dataset.key);
  render();
}

function showAudit(active, diagnostics = false, selectedNode) {
  showSystem(diagnostics);
  system.setAttribute("aria-current", String(diagnostics));
  closeAdminCheck();
  request?.abort();
  page = undefined;
  list.replaceChildren();
  nodes.setAttribute("aria-current", String(!active && !diagnostics));
  audit.setAttribute("aria-current", String(active));
  view.hidden = !active;
  document.querySelector("#admin-check").hidden = true;
  document.querySelector("#admin-inactive").hidden = true;
  if (active) {
    labels();
    apply();
  } else if (!diagnostics) void openAdminCheck(selectedNode);
}

export function openAdministration(selectedNode) {
  audit.hidden = !can("admin.audit.read");
  system.hidden = !can("admin.system.read");
  nav.hidden = audit.hidden && system.hidden;
  nodes.hidden = !profile?.adminActions;
  nodes.dataset.i18n = profile?.adminQueueActions ? "adminManage" : "auditConfirm";
  nodes.textContent = t(nodes.dataset.i18n);
  showAudit(!audit.hidden && nodes.hidden && system.hidden, nodes.hidden && !system.hidden, selectedNode);
}

export function closeAdministration() {
  showSystem(false);
  request?.abort();
  closeAdminCheck();
  page = undefined;
  list.replaceChildren();
  view.hidden = true;
  form.reset();
}

system.onclick = () => showAudit(false, true);
audit.onclick = () => showAudit(true);
nodes.onclick = () => showAudit(false);
form.onsubmit = event => { event.preventDefault(); apply(); };
form.onreset = () => queueMicrotask(() => { if (!view.hidden) apply(); });
previous.onclick = () => load(cursors.slice(0, -1));
next.onclick = () => load([...cursors, page.next]);
document.addEventListener("languagechange", () => { if (!view.hidden) labels(); });
