import { openMaintenance, closeMaintenance } from "./maintenance.js";
import { bindFilterReset } from "./filter-picker.js";
import { showRoles, showUsers } from "./admin-users.js";
import { showAnnouncements } from "./announcements.js";
import { canAdministerQueues, showQueueAdmin } from "./queue-admin.js";
import { showAgents } from "./agents.js";
import { showSystem } from "./system.js";
import { t } from "./i18n.js";
import { can } from "./permissions.js";
import { mountDateRangeCalendar } from "./date-range-calendar.js";
import { dateFormat, dayStart, profile } from "./time-zone.js";
import { openAdminCheck, closeAdminCheck } from "./admin-actions.js";

const nav = document.querySelector("#admin-nav");
const agents = document.querySelector("#admin-agents");
const system = document.querySelector("#admin-system");
const nodes = document.querySelector("#admin-nodes");
const queues = document.querySelector("#admin-queues");
const audit = document.querySelector("#admin-audit");
const view = document.querySelector("#audit");
const form = view.querySelector("form");
const status = view.querySelector("#audit-status");
const list = view.querySelector("#audit-list");
const [previous, next] = view.querySelectorAll("#audit-pages > button");
const actions = {
  "add-manager.preview": "gridAddManager", "remove-manager.preview": "gridRemoveManager",
  "add-operator.preview": "gridAddOperator", "remove-operator.preview": "gridRemoveOperator",
  "add-manager.confirm": "gridAddManager", "remove-manager.confirm": "gridRemoveManager",
  "add-operator.confirm": "gridAddOperator", "remove-operator.confirm": "gridRemoveOperator",
  mapping: "mappingTitle", "mapping.create": "mappingCreate", "mapping.update": "mappingUpdate", "mapping.delete": "mappingDelete",
  roles: "roleCustom", "roles.create": "roleCreate", "roles.assign": "roleAssign", "roles.remove": "roleRemove",
  sessions: "activeSessions", "sessions.end": "endSession", "sessions.others": "endOthers", "sessions.all": "endAllSessions",
  "users.block": "userBlock", "users.unblock": "userUnblock",
  users: "adminUsers", "users.grant": "userGrant", "users.extend": "userExtend", "users.revoke": "userRevoke", announcements: "announcements", "announcements.save": "announcements", "announcements.remind": "annRemind",
  "announcements.finish": "annFinish", hold: "jobHold", resume: "jobResume", cancel: "jobCancel", job: "auditJob",
  "suspend-job.preview": "jobOperatorSuspend", "suspend-job.confirm": "jobOperatorSuspend",
  "cancel-job.preview": "jobCancel", "cancel-job.confirm": "jobCancel",
  "job-priority.preview": "jobAssignedPriority",
  "set-job-priority.preview": "jobSetPriority", "set-job-priority.confirm": "jobSetPriority",
  "reschedule-job.preview": "jobOperatorReschedule", "reschedule-job.confirm": "jobOperatorReschedule",
  "resume-job.preview": "jobOperatorResume", "resume-job.confirm": "jobOperatorResume",
  "hold-job.preview": "jobOperatorHold", "hold-job.confirm": "jobOperatorHold",
  "release-job.preview": "jobOperatorRelease", "release-job.confirm": "jobOperatorRelease",
  "drain.preview": "drainPreview", "drain.confirm": "drainStart",
  "cancel-drain.preview": "drainCancelPreview", "cancel-drain.confirm": "drainCancel",
  "disable-queues.preview": "adminDisablePreview", "disable-queues.confirm": "adminDisable",
  "suspend-queues.preview": "adminSuspendPreview", "suspend-queues.confirm": "adminSuspend",
  "resume-queues.preview": "adminResumePreview", "resume-queues.confirm": "adminResume",
  "configure-queue.preview": "queueEditPreview", "configure-queue.confirm": "queueEditApply",
  "job-batch.preview": "batchPreview", "job-batch.confirm": "batchTitle",
  "batch.preview": "batchPreview", "batch.confirm": "batchTitle",
  "set-queue-slots.preview": "adminSlotsPreview", "set-queue-slots.confirm": "adminSetSlots",
  "clear-queue-errors.preview": "adminClearErrorsPreview", "clear-queue-errors.confirm": "adminClearErrors",
  "enable-queues.preview": "adminEnablePreview", "enable-queues.confirm": "adminEnable",
  "check-node.preview": "auditPreview", "check-node.confirm": "auditConfirm" };
const results = { success: "auditSuccess", denied: "auditDenied", failed: "auditFailure" };
const headings = ["auditTime", "auditUser", "auditAction", "eventsObject", "auditResult"];
let request, page, filters, inputTimer;
const setResetActive = bindFilterReset(form.querySelector(".filter-reset"), () => form.reset());
let cursors = [];
const calendarToggle = view.querySelector("#audit-calendar-toggle");
calendarToggle.onclick = () => {
  calendarToggle.setAttribute("aria-expanded", String(calendarToggle.getAttribute("aria-expanded") !== "true"));
};
const dateRange = mountDateRangeCalendar(view.querySelector("#audit-calendar"),
  view.querySelector("#audit-calendar-status"), "eventsDate", () => {
    if (!view.hidden) apply();
  });

function auditLabel(id, key) {
  const label = key ? t(key) : id;
  return /-(manager|operator)\.preview$/.test(id) ? t("adminPreview") + " · " + label : label;
}

function options(select, choices) {
  const value = select.value;
  select.replaceChildren(new Option(t("inboxAll"), ""));
  for (const [id, key] of Object.entries(choices)) select.add(new Option(auditLabel(id, key), id));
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
    cell(summary, auditLabel(e.action, actions[e.action]));
    cell(summary, e.object);
    cell(summary, t(results[e.result])).className = "audit-" + e.result;
    const dl = document.createElement("dl");
    const assignment = value => {
      if (!e.action.startsWith("users.") || !value) return state(value);
      if (value === "permanent") return t("userPermanent");
      return Number.isFinite(Date.parse(value)) ? format.format(new Date(value)) : value;
    };
    const queueAction = e.action.startsWith("clear-queue-errors.") || e.action.includes("-queues.") || e.action.includes("drain.");
    for (const [label, value] of [["IP", e.ip], [t("auditMethod"), e.method?.toUpperCase()],
      [t("auditRole"), t("profileRole_" + e.role)], [t(e.result === "success" && e.action.startsWith("cancel-job.") ? "jobCancelReason" : e.action.includes("drain.") && e.result === "success" ? "drainReason" : "auditReason"), e.reason],
      [t(queueAction ? "queuesTab" : "auditPrevious"), queueAction ? e.before : assignment(e.before)],
      [t(e.action.startsWith("sessions.") ? "sessionsRevokedCount" : "auditCurrent"), assignment(e.after)], [t("auditRequest"), e.requestId]]) {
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

async function load(stack, paging = false) {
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
    if (paging) form.scrollIntoView({ block: "start" });
  } catch {
    if (!controller.signal.aborted) message("auditFailed");
  }
}

function syncFilters() {
  let active = Boolean(dateRange.from || dateRange.to);
  for (const field of form.querySelectorAll("input, select")) {
    const filled = field.value.trim() !== "";
    field.toggleAttribute("data-filter-active", filled);
    active ||= filled;
  }
  setResetActive(active);
}

function apply() {
  clearTimeout(inputTimer);
  syncFilters();
  filters = new URLSearchParams();
  for (const [key, value] of new FormData(form)) {
    if (key === "action" && value === "account") filters.set("objectType", "user");
    else if (value.trim()) filters.set(key, value.trim());
  }
  if (dateRange.from) filters.set("from", Math.max(1, dayStart(dateRange.from)));
  if (dateRange.to) {
    const end = new Date(dateRange.to);
    end.setDate(end.getDate() + 1);
    filters.set("to", dayStart(end));
  }
  void load([]);
}

function labels() {
  options(form.elements.action, { account: "auditForUser", ...actions });
  options(form.elements.result, results);
  if (status.dataset.key) message(status.dataset.key);
  render();
}

const notices = document.querySelector("#admin-announcements");
const roles = document.querySelector("#admin-roles");
const users = document.querySelector("#admin-users");
const maintenance = document.querySelector("#admin-maintenance");
const tabs = [nodes, maintenance, queues, system, agents, users, roles, notices, audit];

function openUserAudit(field, name) {
  if (!can("admin.audit.read")) return;
  form.reset();
  calendarToggle.setAttribute("aria-expanded", "false");
  // Wait for the reset handler to clear the date range before the first request.
  queueMicrotask(() => {
    if (!can("admin.audit.read")) return;
    showTab(audit, { field, name });
    form.elements[field].focus();
  });
}

function showTab(tab, selection) {
  for (const button of tabs) button.setAttribute("aria-current", String(button === tab));
  showQueueAdmin(tab === queues ? selection ?? "" : undefined);
  showSystem(tab === system);
  showAgents(tab === agents);
  showUsers(tab === users, openUserAudit);
  showRoles(tab === roles);
  showAnnouncements(tab === notices);
  closeAdminCheck();
  closeMaintenance();
  clearTimeout(inputTimer);
  request?.abort();
  page = undefined;
  list.replaceChildren();
  view.hidden = tab !== audit;
  document.querySelector("#admin-check").hidden = true;
  document.querySelector("#admin-inactive").hidden = true;
  if (tab === audit) {
    const jobHistory = document.querySelector("#job-batch-history");
    const nodeHistory = document.querySelector("#batch-history");
    jobHistory.hidden = !profile.adminJobBatch || !can("jobs.manage.all");
    nodeHistory.hidden = !profile.adminBatch || !can("nodes.manage") || !can("nodes.read") || !can("queues.read");
    document.querySelector("#audit-batches").hidden = jobHistory.hidden && nodeHistory.hidden;
    labels();
    if (selection?.field) {
      form.elements[selection.field].value = selection.name;
      if (selection.field === "object") form.elements.action.value = "account";
    }
    apply();
  } else if (tab === maintenance && !maintenance.hidden) {
    openMaintenance(name => {
      showTab(nodes, name);
      nodes.focus();
    });
  } else if (tab === nodes || !tab) void openAdminCheck(selection);
}

export function openAdministration(selectedNode, selectedQueue) {
  roles.hidden = !can("admin.roles.manage");
  users.hidden = !can("admin.users.manage");
  notices.hidden = !profile?.announcements || !can("admin.announcements.manage");
  audit.hidden = !can("admin.audit.read");
  agents.hidden = system.hidden = !can("admin.system.read");
  queues.hidden = !canAdministerQueues();
  maintenance.hidden = !(profile?.adminActions && profile?.adminQueueActions && profile?.adminDrain &&
    can("nodes.read") && can("queues.read") && can("nodes.manage") && can("admin.announcements.manage"));
  nav.hidden = users.hidden && roles.hidden && notices.hidden && audit.hidden && system.hidden && queues.hidden && maintenance.hidden;
  nodes.hidden = !profile?.adminActions;
  nodes.dataset.i18n = !queues.hidden || !maintenance.hidden ? "nodesTab" : profile?.adminQueueActions ? "adminManage" : "auditConfirm";
  nodes.textContent = t(nodes.dataset.i18n);
  if (selectedQueue && !queues.hidden) showTab(queues, selectedQueue);
  else showTab(tabs.find(button => !button.hidden), selectedNode);
}

export function closeAdministration() {
  showQueueAdmin();
  showSystem(false);
  showAgents(false);
  showUsers(false);
  showRoles(false);
  showAnnouncements(false);
  clearTimeout(inputTimer);
  request?.abort();
  closeAdminCheck();
  closeMaintenance();
  page = undefined;
  list.replaceChildren();
  view.hidden = true;
  calendarToggle.setAttribute("aria-expanded", "false");
  form.reset();
}

for (const tab of tabs) tab.onclick = () => showTab(tab);
form.oninput = event => {
  if (!event.target.matches("input")) return;
  syncFilters();
  clearTimeout(inputTimer);
  inputTimer = setTimeout(apply, 300);
};
form.onchange = event => {
  if (event.target.matches("select")) apply();
};
form.onsubmit = event => { event.preventDefault(); apply(); };
form.onreset = () => queueMicrotask(() => dateRange.setRange({}));
previous.onclick = () => load(cursors.slice(0, -1), true);
next.onclick = () => load([...cursors, page.next], true);
document.addEventListener("languagechange", () => { if (!view.hidden) labels(); });
