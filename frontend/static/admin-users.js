import { formatMemory } from "./memory-size.js";
import { showUserJobs } from "./jobs.js";
import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";
import { dismissOnBackdrop } from "./dialog-backdrop.js";
import { adminSessionPanel } from "./active-sessions.js";
import { can, renderPermissionGroups } from "./permissions.js";
import { t } from "./i18n.js";
import { dateFormat, profile, timeZone, wallSeconds, wallTime } from "./time-zone.js";

const panel = document.querySelector("#user-admin");
const form = panel.querySelector("form");
const search = form.querySelector("input");
const list = panel.querySelector(".user-list");
const registryStatus = panel.querySelector(':scope > [role="status"]');
const dialog = panel.querySelector("#user-details");
const heading = dialog.querySelector("h2");
const content = dialog.querySelector(".job-details-content");
const cardStatus = dialog.querySelector('[role="status"]');
const status = () => dialog.open ? cardStatus : registryStatus;
let version = 0;
let query = "";
let selectedUser = "";
let openAudit;


function node(tag, text) {
  const item = document.createElement(tag);
  item.textContent = text;
  return item;
}

const rolesURL = "/api/admin/roles";
const preview = document.querySelector("#user-preview");

async function permissionsFor(user) {
  const response = await fetch("/api/admin/users?" + new URLSearchParams({ permissions: user.name }),
    { cache: "no-store", signal: AbortSignal.timeout(6000) });
  if (!response.ok) throw new Error();
  const data = await response.json();
  if (!data.permissions || !data.reasons || !data.changes) throw new Error();
  if (data.name !== user.name || data.revision !== user.revision || data.grid !== user.grid ||
      data.active !== user.active || data.configured !== user.configured) return null;
  return data;
}

function explanation(reason, granted) {
  const role = {
    administrator: "AgeUI · " + t("profileAdministrator"),
    manager: "Grid Engine · " + t("profileRole_manager"),
    operator: "Grid Engine · " + t("profileRole_operator"),
    user: t("profileRole_user"),
    configured: "AGEUI_ADMIN_USERS / --admin-users"
  }[reason];
  if (role) return granted ? role : t("userRequires", { source: role });
  if (reason?.includes(".")) return t("userRequires", { source: t("permission." + reason) });
  const key = {
    unknown: "profileRole_unknown", planned: "permissionPlanned", missing: "userMissing",
    denied: "userDenied", override: "userOverride", combined: "userCombined"
  }[reason];
  if (key) return t(key);
  if (reason === "clusterLists" || reason === "jobChanges") {
    return t("userRequires", { source: reason === "clusterLists" ? "--jobs-visibility=all" : "--admin-job-actions" });
  }
  return t("permissionsUnavailable");
}

function permissionPanel(user) {
  const section = document.createElement("details");
  section.className = "user-permissions";
  const content = document.createElement("div");
  section.append(node("summary", t("permissionsTitle")), content);
  let request = 0;
  section.ontoggle = async () => {
    const id = ++request;
    content.replaceChildren();
    if (!section.open) return;
    content.textContent = t("permissionsLoading");
    try {
      const data = await permissionsFor(user);
      if (request !== id || !section.isConnected) return;
      if (!data) {
        content.textContent = t("userStale");
        return;
      }
      renderPermissionGroups(content, key => data.permissions[key] === true,
        (key, granted) => explanation(data.reasons[key], granted));
    } catch {
      if (request === id) content.textContent = t("permissionsUnavailable");
    }
  };
  return section;
}

async function previewRole(change) {
  const { name, role } = change;
  const response = await fetch(rolesURL + "?" + new URLSearchParams({ name, role }),
    { cache: "no-store", signal: AbortSignal.timeout(6000) });
  if (response.status === 409) return null;
  if (!response.ok) throw new Error();
  const data = await response.json();
  if (data.name !== name || data.role !== role || data.action !== change.action || !data.revision) return null;
  change.revision = data.revision;
  return data;
}

async function previewChange(user, change, title, description = "") {
  const card = content.firstElementChild;
  const id = ++version;
  status().textContent = t("permissionsLoading");
  try {
    const data = change.role ? await previewRole(change) : await permissionsFor(user);
    if (id !== version || !card.isConnected) return;
    if (!data) {
      status().textContent = t("userStale");
      return;
    }
    status().textContent = "";
    const heading = node("h2", title);
    heading.id = "user-preview-title";
    preview.replaceChildren(heading, node("strong", [user.name, description].filter(Boolean).join(" · ")));
    const changes = change.action === "extend" ? [] : Object.entries(data.changes);
    if (!changes.length) preview.append(node("p", t("userUnchanged")));
    for (const granted of [true, false]) {
      const items = changes.filter(([, value]) => value === granted);
      if (!items.length) continue;
      const ul = document.createElement("ul");
      for (const [key] of items) ul.append(node("li", t("permission." + key)));
      preview.append(node("h3", t(granted ? "userAdded" : "userRemoved")), ul);
    }
    const cancel = node("button", t("cancel"));
    const apply = node("button", title);
    cancel.className = apply.className = "settings-action";
    cancel.autofocus = true;
    cancel.onclick = () => preview.close();
    apply.onclick = () => {
      preview.close();
      if (id === version) load(change);
    };
    preview.append(cancel, apply);
    preview.showModal();
  } catch {
    if (id === version && card.isConnected) status().textContent = t("permissionsUnavailable");
  }
}

function termForm(user) {
  const editor = document.createElement("form");
  editor.className = "user-term";
  const label = node("label", t("userTerm"));
  const select = document.createElement("select");
  const language = document.documentElement.lang;
  for (const [value, count, unit] of [["1h", 1, "hour"], ["1d", 1, "day"], ["7d", 7, "day"], ["30d", 30, "day"]]) {
    const text = new Intl.NumberFormat(language, { style: "unit", unit, unitDisplay: "long" }).format(count);
    select.add(new Option(text, value));
  }
  select.add(new Option(t("userUntil"), "custom"));
  if (!user.active) select.add(new Option(t("userPermanent"), "permanent"));
  label.append(select);
  const custom = node("label", timeZone);
  const input = document.createElement("input");
  input.type = "datetime-local";
  custom.append(input);
  custom.hidden = true;
  select.onchange = () => {
    custom.hidden = select.value !== "custom";
    input.required = !custom.hidden;
    input.setCustomValidity("");
    if (!custom.hidden) input.focus();
  };
  input.oninput = () => input.setCustomValidity("");
  const submit = node("button", t(user.active ? "userExtend" : "userGrant"));
  submit.className = "settings-action";
  editor.append(label, custom, submit);
  editor.onsubmit = event => {
    event.preventDefault();
    const change = { name: user.name, action: user.active ? "extend" : "grant", revision: user.revision };
    let description = select.selectedOptions[0].text;
    if (select.value === "custom") {
      const end = wallSeconds(input.value) * 1000;
      const minimum = user.active ? Date.parse(user.expires) : Date.now();
      if (!Number.isFinite(end) || end <= Math.max(minimum, Date.now()) || input.value.length !== 16) {
        input.setCustomValidity(t("userInvalidEnd"));
        input.reportValidity();
        return;
      }
      change.term = new Date(end).toISOString();
      description = input.value.replace("T", " ") + " · " + timeZone;
    } else if (select.value !== "permanent") {
      change.term = select.value;
      if (user.active) description = "+ " + description;
    }
    previewChange(user, change, submit.textContent, description);
  };
  return editor;
}

function roleForm(user, roles) {
  const editor = node("form", "");
  editor.className = "custom-role";
  const label = node("label", t("roleCustom"));
  const select = node("select", "");
  for (const role of roles) select.add(new Option(role, role));
  label.append(select);
  const submit = node("button", "");
  submit.className = "settings-action";
  const assigned = () => user.customRoles?.includes(select.value);
  select.onchange = () => {
    submit.textContent = t(assigned() ? "roleRemove" : "roleAssign");
  };
  select.onchange();
  editor.append(label, submit);
  editor.onsubmit = event => {
    event.preventDefault();
    const change = { name: user.name, role: select.value, action: assigned() ? "remove" : "assign" };
    previewChange(user, change, submit.textContent, select.value);
  };
  return editor;
}

const gridLabels = {
  "add-manager": "gridAddManager", "remove-manager": "gridRemoveManager",
  "add-operator": "gridAddOperator", "remove-operator": "gridRemoveOperator",
};

function membershipLabel(membership) {
  const roles = ["manager", "operator"].filter(key => membership[key]);
  return roles.length ? roles.map(key => t("profileRole_" + key)).join(", ") : t("profileRole_user");
}

function gridControls(user) {
  const group = node("div", "");
  group.className = "grid-membership";
  group.append(node("strong", "Grid Engine · " + user.name));
  for (const [role, member] of [["operator", user.gridOperator], ["manager", user.gridManager]]) {
    const action = (member ? "remove-" : "add-") + role;
    const button = node("button", t(gridLabels[action]));
    button.className = "settings-action";
    button.type = "button";
    button.dataset.gridAction = action;
    button.onclick = () => gridChange(user.name, action);
    group.append(button);
  }
  return group;
}

function editableLogin(name) {
  return profile?.user && name !== profile.user && name.toLowerCase() !== "root" &&
    /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,254}$/.test(name);
}

async function gridChange(user, action, confirmation) {
  const id = ++version;
  const body = new URLSearchParams({ action, user });
  if (confirmation) body.set("confirmation", confirmation);
  const card = content.firstElementChild;
  const phase = confirmation ? "confirm" : "preview";
  status().textContent = t("catalogLoading");
  list.inert = form.inert = content.inert = true;
  try {
    const response = await fetch("/api/admin/actions/" + phase, {
      method: "POST", body, signal: AbortSignal.timeout(33000)
    });
    if (id !== version || (card && !card.isConnected && !confirmation)) return;
    if (!response.ok) {
      const key = response.status === 403 ? "accessDenied" : response.status === 409 ? "adminChanged"
        : confirmation ? "gridRoleUncertain" : "gridRoleFailed";
      if (confirmation || response.status === 409) await load(null, key);
      else status().textContent = t(key);
      return;
    }
    if (confirmation) {
      await load(null, "gridRoleSaved");
      return;
    }
    const plan = await response.json();
    if (id !== version || (card && !card.isConnected && !confirmation)) return;
    if (!plan.confirmation || plan.user !== user || plan.action !== action) throw new Error();
    status().textContent = "";
    const title = node("h2", t(gridLabels[action]));
    title.id = "user-preview-title";
    const cancel = node("button", t("cancel"));
    const apply = node("button", t(gridLabels[action]));
    cancel.className = apply.className = "settings-action";
    cancel.autofocus = true;
    cancel.onclick = () => preview.close();
    apply.onclick = () => {
      preview.close();
      if (id === version) gridChange(user, action, plan.confirmation);
    };
    preview.replaceChildren(title, node("strong", "Grid Engine · " + user),
      node("p", membershipLabel(plan.before) + " → " + membershipLabel(plan.after)),
      node("p", t("gridRoleWarning")), cancel, apply);
    preview.showModal();
  } catch {
    if (id === version && (!card || card.isConnected || confirmation)) {
      status().textContent = t(confirmation ? "gridRoleUncertain" : "gridRoleFailed");
    }
  } finally {
    if (id === version) list.inert = form.inert = content.inert = false;
  }
}

function blockForm(user) {
  const section = node("details", "");
  section.className = "account-block";
  const title = t(user.blocked ? "userUnblock" : "userBlock");
  const editor = node("form", "");
  const reason = node("input", "");
  reason.placeholder = t("blockReason");
  reason.setAttribute("aria-label", reason.placeholder);
  reason.required = true;
  reason.pattern = ".*\\S.*";
  reason.maxLength = 300;
  editor.append(reason);
  const term = node("select", "");
  const until = node("input", "");
  if (!user.blocked) {
    term.setAttribute("aria-label", t("userTerm"));
    term.add(new Option(t("userUntil"), "custom"));
    term.add(new Option(t("blockPermanent"), "permanent"));
    const label = node("label", timeZone);
    until.type = "datetime-local";
    until.required = true;
    until.oninput = () => until.setCustomValidity("");
    term.onchange = () => {
      label.hidden = until.disabled = term.value === "permanent";
      until.setCustomValidity("");
    };
    label.append(until);
    editor.append(term, label);
  }
  const submit = node("button", title);
  submit.className = "settings-action";
  editor.append(submit);
  editor.onsubmit = event => {
    event.preventDefault();
    const change = { name: user.name, action: user.blocked ? "unblock" : "block",
      revision: user.blockRevision, reason: reason.value.trim() };
    let description = t("blockPermanent");
    if (!user.blocked && term.value === "custom") {
      const end = wallSeconds(until.value) * 1000;
      if (!Number.isFinite(end) || end <= Date.now() || until.value.length !== 16) {
        until.setCustomValidity(t("userInvalidEnd"));
        until.reportValidity();
        return;
      }
      change.until = new Date(end).toISOString();
      description = until.value.replace("T", " ") + " · " + timeZone;
    }
    const id = ++version;
    const heading = node("h2", title);
    heading.id = "user-preview-title";
    const cancel = node("button", t("cancel"));
    const apply = node("button", title);
    cancel.className = apply.className = "settings-action";
    cancel.autofocus = true;
    cancel.onclick = () => preview.close();
    apply.onclick = () => {
      preview.close();
      if (id === version) load(change);
    };
    preview.replaceChildren(heading, node("strong", user.name), node("p", change.reason));
    if (!user.blocked) preview.append(node("p", description), node("p", t("blockWarning")));
    preview.append(cancel, apply);
    preview.showModal();
  };
  section.append(node("summary", title), editor);
  return section;
}

function signInHistory(events) {
  const section = node("div", "");
  section.className = "user-sign-ins";
  if (!events?.length) {
    section.append(node("p", t("noSignIns")));
    return section;
  }
  const format = dateFormat(document.documentElement.lang, { dateStyle: "medium", timeStyle: "medium" });
  function eventTime(event) {
    const time = node("time", format.format(new Date(event.at)) + " · " + event.method.toUpperCase());
    time.dateTime = event.at;
    return time;
  }
  const latest = node("p", "");
  latest.append(node("strong", t("lastSignIn")), " · ", eventTime(events[0]), " · " + timeZone);
  section.append(latest);
  if (events.length > 1) {
    const history = node("details", "");
    const list = node("ol", "");
    for (const event of events.slice(1)) {
      const row = node("li", "");
      row.append(eventTime(event));
      list.append(row);
    }
    history.append(node("summary", t("previousSignIns")), list);
    section.append(history);
  }
  return section;
}

function roleNames(user) {
  const role = t(user.configured || user.active ? "profileAdministrator" : "profileRole_user");
  const grid = user.gridManager && user.gridOperator
    ? membershipLabel({ manager: true, operator: true }) : t("profileRole_" + user.grid);
  return [[role, ...(user.customRoles || [])].join(", "), grid];
}

function blockLabel(user) {
  if (!user.blocked) return node("span", t("userUnblocked"));
  const label = node("strong", t("userBlocked"));
  label.className = "blocked-account";
  if (user.blockedUntil) {
    const format = dateFormat(document.documentElement.lang, { dateStyle: "medium", timeStyle: "short" });
    label.append(" · " + format.format(new Date(user.blockedUntil)) + " · " + timeZone);
  }
  return label;
}

function rolePanel(user, roles, gridActions) {
  const details = node("section", "");
  details.className = "user-access";
  const format = dateFormat(document.documentElement.lang, { dateStyle: "medium", timeStyle: "short" });
  const admin = t("profileAdministrator");
  if (user.configured) details.append(node("p", admin + " · AGEUI_ADMIN_USERS / --admin-users"));
  function showGrant(role, grant, term) {
    const row = node("p", "");
    row.className = "user-grant";
    row.append(node("strong", role), " · " + t("mappingDirect") + " · PostgreSQL",
      node("br", ""), t("userGrantedBy", { name: grant.grantedBy }) + " · " +
      format.format(new Date(grant.grantedAt)) + " · " + timeZone, node("br", ""), term);
    details.append(row);
  }
  if (user.grantedAt) {
    showGrant(admin, user, user.expires
      ? t(user.active ? "sessionExpires" : "userExpired") + " · " + format.format(new Date(user.expires)) + " · " + timeZone
      : t("userPermanent"));
  }
  for (const grant of user.customGrants || []) showGrant(grant.role, grant, t("userPermanent"));
  if (user.mappedRoles?.length) {
    details.append(node("p", t("mappingScope")));
    details.append(node("strong", t("mappingActive")));
    details.append(node("small", t("mappingPreview")));
    for (const rule of user.mappedRoles) details.append(node("p", sources[rule.source] + " · " + rule.name + " → " + rule.roles.map(roleTitle).join(", ")));
  }
  if (!user.configured && (user.registered || user.active)) {
    if (!user.active || user.expires) details.append(termForm(user));
    if (user.active) {
      const button = node("button", t("userRevoke"));
      button.type = "button";
      button.className = "settings-action";
      button.onclick = () => previewChange(user,
        { name: user.name, action: "revoke", revision: user.revision }, button.textContent);
      details.append(button);
    }
  } else if (!user.configured && !user.grantedAt) {
    details.append(node("p", t("usersHint")));
  }
  const choices = user.registered ? roles : user.customRoles;
  if (choices?.length && can("admin.roles.manage")) details.append(roleForm(user, choices));
  if (gridActions && editableLogin(user.name)) details.append(gridControls(user));
  details.append(permissionPanel(user));
  return details;
}

let quotaRequest;

function quotaPanel(name) {
  const section = node("section", "");
  section.className = "user-quotas";
  const details = node("details", "");
  const refresh = node("button", t("refreshNow"));
  refresh.type = "button";
  refresh.className = "settings-action";
  const status = node("small", "");
  status.setAttribute("role", "status");
  const header = node("div", "");
  header.className = "user-activity-header";
  header.append(status, refresh);
  const list = node("div", "");
  details.append(node("summary", t("userQuotas")), header, list);
  section.append(details);

  async function load() {
    quotaRequest?.abort();
    quotaRequest = new AbortController();
    const { signal } = quotaRequest;
    refresh.disabled = true;
    list.replaceChildren();
    status.textContent = t("catalogLoading");
    try {
      const response = await fetch("/api/admin/users/quotas?" + new URLSearchParams({ name }),
        { cache: "no-store", signal: AbortSignal.any([signal, AbortSignal.timeout(12000)]) });
      if (signal.aborted) return;
      if (response.status === 403) {
        section.remove();
        return;
      }
      if (!response.ok) throw new Error();
      const data = await response.json();
      if (signal.aborted) return;
      if (data.name !== name || !Array.isArray(data.rules)) throw new Error();
      const rows = document.createDocumentFragment();
      for (const rule of data.rules) {
        const row = node("div", "");
        row.className = "quota-rule";
        row.append(node("strong", rule.name));
        if (rule.filters?.length) {
          row.append(node("small", rule.filters.map(f => f.kind + "=" + f.value).join(" · ")));
        }
        const metrics = node("dl", "");
        metrics.className = "activity-metrics";
        for (const limit of rule.limits) {
          const item = node("div", "");
          item.append(node("dt", limit.resource), node("dd", (limit.used || "—") + " / " + limit.limit));
          metrics.append(item);
        }
        row.append(metrics);
        rows.append(row);
      }
      list.replaceChildren(rows);
      status.textContent = t(data.rules.length ? "userQuotasScope" : "userQuotasEmpty");
    } catch {
      if (!signal.aborted) status.textContent = t("userQuotasFailed");
    } finally {
      if (!signal.aborted) refresh.disabled = false;
    }
  }
  refresh.onclick = load;
  details.ontoggle = () => {
    if (!section.isConnected) return;
    if (details.open) load();
    else quotaRequest?.abort();
  };
  return section;
}

let usageRequest;

function usagePanel(name) {
  const section = node("section", "");
  section.className = "user-usage";
  const controls = node("form", "");
  const today = wallTime(Date.now()).slice(0, 10);
  const shift = (date, days) => new Date(Date.parse(date + "T00:00:00Z") + days * 86400000).toISOString().slice(0, 10);
  function dateInput(key, value) {
    const label = node("label", t(key));
    const input = node("input", "");
    input.type = "date";
    input.required = true;
    input.value = value;
    input.max = today;
    label.append(input);
    controls.append(label);
    return input;
  }
  const from = dateInput("historyReportFrom", shift(today, -29));
  const through = dateInput("historyReportThrough", today);
  through.min = from.value;
  const show = node("button", t("historyReportShow"));
  show.className = "settings-action";
  controls.append(show);
  const status = node("small", "");
  status.setAttribute("role", "status");
  const metrics = node("dl", "");
  metrics.className = "activity-metrics";
  const details = node("details", "");
  details.append(node("summary", t("userUsage")), controls, node("small", timeZone), status, metrics);
  section.append(details);

  function clear() {
    usageRequest?.abort();
    through.min = from.value;
    status.textContent = "";
    metrics.replaceChildren();
  }
  controls.oninput = clear;
  controls.onsubmit = async event => {
    event.preventDefault();
    clear();
    usageRequest = new AbortController();
    const { signal } = usageRequest;
    status.textContent = t("catalogLoading");
    try {
      const query = new URLSearchParams({ name, from: from.value, until: shift(through.value, 1), timezone: timeZone });
      const response = await fetch("/api/admin/users/usage?" + query,
        { cache: "no-store", signal: AbortSignal.any([signal, AbortSignal.timeout(30000)]) });
      if (signal.aborted) return;
      if (response.status === 403) {
        section.remove();
        return;
      }
      if (!response.ok) throw new Error();
      const data = await response.json();
      if (signal.aborted) return;
      if (data.name !== name) throw new Error();
      status.textContent = data.executions ? "" : t("historyEmpty");
      if (!data.executions) return;
      const number = new Intl.NumberFormat(document.documentElement.lang, { maximumSignificantDigits: 6 });
      const hours = seconds => number.format(seconds / 3600);
      function metric(key, value, format) {
        const item = node("div", "");
        item.append(node("dt", t(key)), node("dd", value == null ? "—" : format(value)));
        metrics.append(item);
      }
      metric("historyReportExecutions", data.executions, new Intl.NumberFormat(document.documentElement.lang).format);
      metric("historyReportCPU", data.cpu_seconds, hours);
      metric("reportHours", data.runtime_seconds, hours);
      metric("reportSlotHours", data.slot_seconds, hours);
      metric("userPeakVMEM", data.peak_vmem_bytes, bytes => formatMemory(bytes, number));
    } catch {
      if (!signal.aborted) status.textContent = t("userUsageFailed");
    }
  };
  return section;
}

let activityRequest;

function activityPanel(name) {
  activityRequest = new AbortController();
  const { signal } = activityRequest;
  const section = node("section", "");
  section.className = "user-activity";
  const header = node("div", "");
  header.className = "user-activity-header";
  const jobs = node("button", t("userOpenJobs"));
  jobs.className = "settings-action";
  jobs.disabled = true;
  jobs.onclick = () => {
    closeUser();
    showUserJobs(name);
  };
  const refresh = node("button", "");
  refresh.className = "icon-button";
  refresh.setAttribute("aria-label", t("refreshNow"));
  const icon = node("span", "");
  icon.className = "semantic-icon icon-sync";
  icon.setAttribute("aria-hidden", "true");
  refresh.append(icon);
  attachTooltip(refresh);
  header.append(node("h3", t("userActivity")), jobs, refresh);
  const body = node("div", "");
  const note = node("small", t("catalogLoading"));
  note.setAttribute("role", "status");
  section.append(header, body, note);

  function render(data) {
    const number = new Intl.NumberFormat(document.documentElement.lang);
    const metrics = node("dl", "");
    metrics.className = "activity-metrics";
    const metric = (label, value) => {
      const item = node("div", "");
      item.append(node("dt", t(label)), node("dd", number.format(value)));
      metrics.append(item);
    };
    for (const key of ["running", "pending", "held", "suspended", "error", "unknown"]) {
      if ((key === "error" || key === "unknown") && !data.counts[key]) continue;
      metric(key, data.counts[key] ?? 0);
    }
    metric("queueDetailsUsedSlots", data.slots);
    const expanded = new Set([...body.querySelectorAll("details[open]")].map(row => row.dataset.resource));
    body.replaceChildren(metrics);
    for (const [label, values] of [["queuesTab", data.queues], ["nodesTab", data.nodes]]) {
      if (!values.length) continue;
      const row = node(values.length > 5 ? "details" : "p", "");
      if (values.length > 5) {
        row.dataset.resource = label;
        row.open = expanded.has(label);
      }
      row.append(node(values.length > 5 ? "summary" : "strong", t(label) + " · " + number.format(values.length)),
        "  " + values.join(", "));
      body.append(row);
    }
    const format = dateFormat(document.documentElement.lang, { dateStyle: "medium", timeStyle: "medium" });
    note.textContent = t(data.stale ? "nodeSnapshotStale" : "nodeSnapshotUpdated",
      { time: format.format(new Date(data.updatedAt)) + " · " + timeZone });
    note.classList.toggle("activity-stale", data.stale);
  }

  async function update() {
    if (refresh.disabled) return;
    refresh.disabled = true;
    try {
      const response = await fetch("/api/admin/users/activity?" + new URLSearchParams({ name }),
        { cache: "no-store", signal: AbortSignal.any([signal, AbortSignal.timeout(6000)]) });
      if (signal.aborted) return;
      if (response.status === 403) {
        activityRequest.abort();
        section.remove();
        return;
      }
      if (!response.ok) throw new Error();
      const data = await response.json();
      if (signal.aborted) return;
      if (data.name !== name) throw new Error();
      render(data);
      jobs.disabled = false;
    } catch {
      if (signal.aborted) return;
      body.replaceChildren();
      note.textContent = t("userActivityFailed");
      jobs.disabled = true;
    } finally {
      refresh.disabled = false;
    }
  }
  refresh.onclick = update;
  document.addEventListener("jobsupdated", update, { signal });
  update();
  return section;
}

function closeUser() {
  activityRequest?.abort();
  usageRequest?.abort();
  quotaRequest?.abort();
  const name = selectedUser;
  selectedUser = "";
  dialog.close();
  content.replaceChildren();
  cardStatus.textContent = "";
  if (name && !panel.hidden) {
    const row = [...list.querySelectorAll(".user-row")].find(item => item.dataset.user === name);
    (row && !list.inert ? row : search).focus();
  }
}

const closeButton = dialog.querySelector(".job-details-header button");
attachTooltip(closeButton);
closeButton.onclick = closeUser;
dialog.oncancel = event => {
  event.preventDefault();
  closeUser();
};
dismissOnBackdrop(dialog, closeUser);

function openUser(page, user) {
  const scroll = dialog.open ? content.scrollTop : 0;
  selectedUser = user.name;
  heading.textContent = user.name;
  cardStatus.textContent = "";
  const overview = node("section", "");
  const [age, grid] = roleNames(user);
  const memberships = node("p", "");
  memberships.className = "user-memberships";
  memberships.append(node("span", "AgeUI · " + age), node("span", "Grid Engine · " + grid), blockLabel(user));
  overview.append(node("h3", t("overviewTab")), memberships,
    node("p", t(user.registered ? "userRegistered" : "userUnregistered")), signInHistory(user.signIns));
  if (can("admin.audit.read")) {
    const links = node("div", "");
    links.className = "user-audit";
    for (const [field, label] of [["user", "auditByUser"], ["object", "auditForUser"]]) {
      const button = node("button", t(label));
      button.type = "button";
      button.className = "settings-action";
      button.dataset.auditField = field;
      button.onclick = () => openAudit?.(field, user.name);
      links.append(button);
    }
    overview.append(links);
  }
  if (!user.configured && user.blockRevision) overview.append(blockForm(user));

  const access = rolePanel(user, page.customRoles, page.gridRoleActions);
  access.prepend(node("h3", t("adminRoles")));
  activityRequest?.abort();
  usageRequest?.abort();
  quotaRequest?.abort();
  dismissTooltipWithin(content);
  content.replaceChildren(overview);
  if (can(user.name === profile.user ? "jobs.read.own" : "jobs.read.all")) {
    content.append(activityPanel(user.name));
  }
  if (can(user.name === profile.user ? "history.read.own" : "history.read.all")) {
    content.append(usagePanel(user.name));
  }
  if (can("queues.read") && can("nodes.read") && can(user.name === profile.user ? "jobs.read.own" : "jobs.read.all")) {
    content.append(quotaPanel(user.name));
  }
  content.append(access);
  if (can("admin.sessions.manage")) content.append(adminSessionPanel(user.name));
  if (!dialog.open) dialog.showModal();
  content.scrollTop = scroll;
}

function renderRegistry(page) {
  list.replaceChildren();
  const labels = [t("username"), "AgeUI", "Grid Engine", t("lastSignIn") + " · " + timeZone, t("status")];
  const format = dateFormat(document.documentElement.lang, { dateStyle: "medium", timeStyle: "short" });
  if (page.users.length) {
    const head = node("div", "");
    head.className = "user-columns";
    head.append(...labels.map(label => node("strong", label)));
    list.append(head);
  }
  for (const user of page.users) {
    const row = node("button", "");
    row.className = "user-row";
    row.dataset.user = user.name;
    row.setAttribute("aria-haspopup", "dialog");
    row.setAttribute("aria-controls", dialog.id);
    const latest = user.signIns?.[0];
    const last = latest ? format.format(new Date(latest.at)) : t("noSignIns");
    const cells = [node("strong", user.name), ...roleNames(user).map(role => node("span", role)),
      node("span", last), blockLabel(user)];
    cells.forEach((cell, index) => {
      if (index) {
        const label = node("small", labels[index] + " · ");
        cell.prepend(label);
      }
      row.append(cell);
    });
    row.onclick = () => openUser(page, user);
    list.append(row);
  }
  const filters = form.elements;
  if (!filters.state.value && !filters.gridRole.value && page.gridRoleActions && editableLogin(query) &&
      !page.users.some(user => user.name === query)) {
    const manual = node("details", "");
    manual.append(node("summary", t("gridExactLogin", { name: query })), gridControls({ name: query }));
    list.append(manual);
  }
  registryStatus.textContent = page.more ? t("usersMore") : !page.users.length ? t("searchEmpty") : "";
}

async function load(change, message = "") {
  const id = ++version;
  preview.close();
  form.inert = false;
  list.inert = content.inert = dialog.open;
  if (!dialog.open) list.replaceChildren();
  status().textContent = t("catalogLoading");
  form.querySelector("button").disabled = !!change;
  try {
    if (change) {
      const blocking = change.action === "block" || change.action === "unblock";
      const result = await fetch(blocking ? "/api/admin/users/block" : change.role ? rolesURL : "/api/admin/users", {
        method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(change)
      });
      if (id !== version) return;
      if (result.status === 409) {
        status().textContent = t("userStale");
        return;
      }
      if (!result.ok) throw new Error();
    }
    const params = new URLSearchParams({
      q: query, state: form.elements.state.value, gridRole: form.elements.gridRole.value
    });
    const response = await fetch("/api/admin/users?" + params, { cache: "no-store" });
    if (!response.ok) throw new Error();
    const page = await response.json();
    if (id !== version) return;
    renderRegistry(page);
    if (dialog.open) {
      const user = page.users.find(item => item.name === selectedUser);
      if (user) openUser(page, user);
      else closeUser();
    }
    if (message || change) status().textContent = t(message || "userUpdated");
  } catch {
    if (id === version) status().textContent = t(message === "gridRoleUncertain" ? message : "usersError");
  } finally {
    if (id === version) {
      form.querySelector("button").disabled = false;
      list.inert = content.inert = false;
    }
  }
}

export function showUsers(open, onAudit) {
  openAudit = onAudit;
  version++;
  preview.close();
  panel.hidden = !open;
  list.replaceChildren();
  if (dialog.open) closeUser();
  form.reset();
  query = "";
  if (open) load();
}

form.onchange = event => {
  if (event.target.matches("select")) form.requestSubmit();
};
form.querySelector('[type="reset"]').onclick = event => {
  event.preventDefault();
  form.reset();
  form.requestSubmit();
  search.focus();
};
form.onsubmit = event => {
  event.preventDefault();
  query = search.value.trim();
  load();
};
document.addEventListener("languagechange", () => {
  if (!panel.hidden && !form.querySelector("button").disabled) load();
});

const matrix = document.querySelector("#role-matrix");
const matrixURL = "/api/admin/permissions";
const builtins = ["user", "operator", "manager", "administrator"];
const roleTitle = role => builtins.includes(role)
  ? t(role === "administrator" ? "profileAdministrator" : "profileRole_" + role) : role;

function createRoleForm(body) {
  const editor = node("form", "");
  editor.className = "create-role";
  const label = node("label", t("roleCustom"));
  const name = node("input", "");
  name.required = true;
  name.maxLength = 48;
  name.pattern = "[a-z][a-z0-9_\\-]{0,47}";
  name.placeholder = "reviewer";
  name.title = t("roleHint");
  name.oninput = () => name.setCustomValidity("");
  label.append(name);
  const submit = node("button", t("roleCreate"));
  submit.className = "settings-action";
  editor.append(label, submit, node("small", t("roleHint")));
  editor.onsubmit = async event => {
    event.preventDefault();
    const role = name.value;
    submit.disabled = name.disabled = true;
    try {
      const result = await fetch(rolesURL, { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action: "create", role }), signal: AbortSignal.timeout(10000) });
      if (!editor.isConnected) return;
      if (!result.ok) {
        name.setCustomValidity(t(result.status === 400 || result.status === 409 ? "roleInvalid" : "usersError"));
        return;
      }
      await loadMatrix(body, role, t("matrixSaved"));
    } catch {
      name.setCustomValidity(t("usersError"));
    } finally {
      submit.disabled = name.disabled = false;
      if (editor.isConnected) name.reportValidity();
    }
  };
  return editor;
}

export function showRoles(open) {
  matrix.hidden = !open;
  matrix.replaceChildren();
  if (!open) return;
  const body = node("div", "");
  matrix.append(body);
  loadMatrix(body);
}

async function loadMatrix(body, role = "user", message = "") {
  const status = node("p", t("catalogLoading"));
  status.setAttribute("role", "status");
  body.replaceChildren(status);
  try {
    const response = await fetch(matrixURL, { cache: "no-store" });
    if (!response.ok) throw new Error();
    const rows = await response.json();
    if (!body.isConnected) return;
    if (!Object.keys(rows).length) throw new Error();
    const roles = node("select", "");
    roles.setAttribute("aria-label", t("matrixTitle"));
    const custom = Object.keys(Object.values(rows)[0]).filter(key => !builtins.includes(key)).sort();
    for (const key of [...builtins, ...custom]) {
      roles.add(new Option(roleTitle(key), key));
    }
    roles.value = role;
    const rules = node("div", "");
    body.append(createRoleForm(body), mappingPanel(custom), node("p", t("matrixHint")), roles, rules);
    const render = () => {
      let resetPending;
      rules.replaceChildren();
      for (const permission of Object.keys(rows).sort()) {
        const previous = rows[permission][roles.value];
        const row = node("div", "");
        row.className = "matrix-rule";
        const title = t("permission." + permission);
        const label = node("label", title);
        const select = node("select", "");
        for (const value of ["default", "allow", "deny"]) {
          select.add(new Option(t("matrix_" + value), value));
        }
        select.value = previous;
        label.append(select);
        const save = node("button", t("matrixSave"));
        save.className = "settings-action";
        save.disabled = true;
        select.onchange = () => {
          if (resetPending?.select !== select) resetPending?.reset();
          status.textContent = "";
          save.disabled = select.value === previous;
          resetPending = { select, reset() { select.value = previous; save.disabled = true; } };
        };
        save.onclick = async () => {
          const value = select.value;
          const role = roles.value;
          const lines = [roleTitle(role), title, t("matrix_" + previous) + " → " + t("matrix_" + value)];
          try {
            if (!builtins.includes(role)) {
              body.inert = true;
              status.textContent = t("permissionsLoading");
              const params = new URLSearchParams({ role, permission, value });
              const response = await fetch(matrixURL + "?" + params, { cache: "no-store", signal: AbortSignal.timeout(6000) });
              if (!response.ok) throw new Error();
              const impact = await response.json();
              if (!save.isConnected) return;
              lines.push(t("roleImpact", impact));
              for (const [label, totals] of [["userAdded", impact.gains], ["userRemoved", impact.losses]]) {
                if (Object.keys(totals).length) lines.push(t(label));
                for (const [key, count] of Object.entries(totals)) lines.push(t("permission." + key) + " · " + count);
              }
            }
            if (!confirm(lines.join("\n"))) {
              status.textContent = "";
              return;
            }
            status.textContent = t("catalogLoading");
            body.replaceChildren(status);
            const result = await fetch(matrixURL, { method: "POST", headers: { "Content-Type": "application/json" },
              body: JSON.stringify({ role, permission, previous, value }) });
            if (!body.isConnected) return;
            if (!result.ok && result.status !== 409) throw new Error();
            await loadMatrix(body, role, t(result.ok ? "matrixSaved" : "matrixStale"));
          } catch {
            status.textContent = t("permissionsUnavailable");
          } finally {
            body.inert = false;
            if (save.isConnected) save.focus();
          }
        };
        row.append(label, save);
        rules.append(row);
      }
    };
    roles.onchange = () => {
      status.textContent = "";
      render();
    };
    render();
    status.textContent = message;
    if (message) roles.focus();
  } catch {
    status.textContent = t("permissionsUnavailable");
  }
}

document.addEventListener("languagechange", () => {
  if (!matrix.hidden) showRoles(true);
});

const mappingURL = "/api/admin/role-mappings";
const sources = {
  "ldap.memberOf": "LDAP · memberOf",
  "oidc.groups": "OIDC · groups",
  "oidc.roles": "OIDC · roles",
  "oidc.realm": "OIDC · realm_access.roles",
  "oidc.client": "OIDC · resource_access.<client>.roles"
};

function mappingPanel(custom) {
  const panel = node("details", "");
  panel.className = "role-mappings";
  const content = node("div", "");
  panel.append(node("summary", t("mappingTitle")), content);
  panel.ontoggle = () => { if (panel.open) refresh(); };
  async function refresh(message = "") {
    const status = node("p", t("catalogLoading"));
    status.setAttribute("role", "status");
    content.replaceChildren(status);
    try {
      const result = await fetch(mappingURL, { cache: "no-store", signal: AbortSignal.timeout(10000) });
      if (!result.ok) throw new Error();
      const rules = await result.json();
      status.textContent = message || (rules.length ? "" : t("mappingEmpty"));
      if (!status.isConnected) return;
      content.append(node("p", t("mappingHint")), editor({ enabled: true }), ...rules.map(editor));
    } catch {
      status.textContent = t("permissionsUnavailable");
    }
  }
  function editor(rule) {
    const row = node("form", "");
    const source = node("select", "");
    source.setAttribute("aria-label", t("mappingTitle"));
    for (const [key, title] of Object.entries(sources)) source.add(new Option(title, key));
    if (rule.source) source.value = rule.source;
    const name = node("input", "");
    name.required = true;
    name.maxLength = 512;
    name.value = rule.name || "";
    name.placeholder = t("mappingName");
    name.setAttribute("aria-label", name.placeholder);
    row.append(source, name);
    function checkbox(title, checked) {
      const label = node("label", "");
      const box = node("input", "");
      box.type = "checkbox";
      box.checked = checked;
      label.append(box, title);
      row.append(label);
      return box;
    }
    const roles = ["user", "administrator", ...custom];
    const boxes = roles.map(key => checkbox(roleTitle(key), rule.roles?.includes(key) || false));
    const enabled = checkbox(t("nodeQueueEnabled"), rule.enabled);
    const save = node("button", t("matrixSave"));
    const remove = node("button", t("queueHostRemove"));
    remove.type = "button";
    const error = node("span", "");
    error.setAttribute("role", "alert");
    row.append(save);
    if (rule.id) row.append(remove);
    row.append(error);
    row.onsubmit = event => {
      event.preventDefault();
      const selected = roles.filter((_, i) => boxes[i].checked);
      if (!selected.length) {
        error.textContent = t("mappingChoose");
        boxes[0].focus();
        return;
      }
      submit({ id: rule.id, source: source.value, name: name.value.trim(), roles: selected, enabled: enabled.checked });
    };
    remove.onclick = () => submit({ ...rule, delete: true });
    async function submit(change) {
      const action = change.delete ? remove.textContent : save.textContent;
      if (!window.confirm([action, sources[change.source], change.name, change.roles.map(roleTitle).join(", "),
        t(change.enabled ? "nodeQueueEnabled" : "nodeQueueDisabled"), t("mappingHint")].join("\n"))) return;
      save.disabled = remove.disabled = true;
      try {
        const result = await fetch(mappingURL, { method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify(change), signal: AbortSignal.timeout(10000) });
        if (!row.isConnected) return;
        if (result.status === 409) return refresh(t("matrixStale"));
        if (!result.ok) throw new Error();
        await refresh(t("matrixSaved"));
        panel.querySelector("summary").focus();
      } catch {
        error.textContent = t("usersError");
      } finally {
        save.disabled = remove.disabled = false;
      }
    }
    return row;
  }
  return panel;
}
