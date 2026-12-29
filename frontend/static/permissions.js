import { t } from "./i18n.js";
import { profile } from "./time-zone.js";

const groups = [
  ["jobsTab", ["jobs.read.own", "jobs.read.all", "jobs.manage.own", "jobs.manage.all", "jobs.share.own", "jobs.share.resolve", "jobs.watch.own"]],
  ["permissionHistory", ["history.read.own", "history.read.all", "reports.read.own", "search.read"]],
  ["permissionCluster", ["nodes.read", "nodes.manage", "queues.read", "queues.manage", "queues.configure", "events.read", "metrics.read"]],
  ["permissionAccount", ["profile.own", "sessions.own", "notifications.own", "notifications.data", "notifications.infrastructure", "notifications.system", "notifications.certificates"]],
  ["administration", ["admin.open", "admin.users.manage", "admin.roles.manage", "admin.sessions.manage", "admin.audit.read", "admin.announcements.manage", "admin.system.read"]],
  ["permissionPlanned", ["reports.read.all"]],
];
const known = new Set(groups.flatMap(([, keys]) => keys));
// Account badges and the administration panel update in place.
const liveKeys = new Set(["admin.open", "notifications.system"]);
const reloadKeys = [...known].filter(key => !liveKeys.has(key));
const panel = document.querySelector("#permissions-panel");
const status = document.querySelector("#permissions-status");
const list = document.querySelector("#permissions-list");
let pending;
let failed = false;
let hiddenAt;
let lastDenied = -Infinity;

export function can(key) {
  return known.has(key) && profile?.permissions?.[key] === true;
}

export function canOpenAdministration() {
  return profile?.permissions ? can("admin.open") :
    profile?.ageuiAdmin || ["manager", "operator"].includes(profile?.role);
}

// Older servers only expose the two cluster-list flags. Once a map is
// present, missing or malformed grants must never enable a control.
export function allowed(key) {
  if (profile?.permissions) return can(key);
  if (key === "jobs.read.all") return !!profile?.allowClusterJobs;
  if (key === "history.read.all") return !!(profile?.allowClusterHistory ?? profile?.allowClusterJobs);
  return known.has(key);
}

export const serviceCategories = [
  ["data", "serviceData", "inboxData", "notifications.data"],
  ["admin", "serviceInfrastructure", "inboxAdmin", "notifications.infrastructure"],
  ["manager", "serviceCertificates", "inboxCertificates", "notifications.certificates"],
];

export function serviceAllowed(key) {
  if (!profile?.permissions) return profile?.role === "manager" || (profile?.role === "operator" && key !== "notifications.certificates");
  if (!(key in profile.permissions) && key !== "notifications.certificates") return can("notifications.system");
  return can(key);
}

export function canView(name) {
  switch (name) {
    case "overview": return ["summary", "jobs", "recent"].some(canShowBlock);
    case "jobs": return allowed("jobs.read.own") || allowed("history.read.own");
    case "history": return allowed("history.read.own");
    case "reports": return allowed("reports.read.own");
    default: return allowed(name + ".read");
  }
}

export function canShowBlock(name) {
  switch (name) {
    case "summary": return canView("nodes") || canView("queues");
    case "load": return canView("nodes") && canView("queues") && allowed("metrics.read");
    case "jobs": return canView("jobs");
    case "queues": return canView("queues");
    case "problems": return canView("nodes") && canView("queues") && canView("events");
    case "recent": return canView("events");
    default: return false;
  }
}

function render() {
  if (panel.hidden) return;
  const available = !pending && !!profile?.permissions;
  status.hidden = !failed && available;
  status.textContent = t(pending ? "permissionsLoading" : "permissionsUnavailable");
  list.hidden = !available || failed;
  if (list.hidden) return;
  renderPermissionGroups(list, can);
}

export function renderPermissionGroups(container, allowed, explain) {
  container.replaceChildren(...groups.map(([title, keys]) => {
    const section = document.createElement("section");
    const heading = document.createElement("h3");
    heading.textContent = t(title);
    section.append(heading);
    for (const key of keys) {
      const row = document.createElement("div");
      row.dataset.permission = key;
      const label = document.createElement("span");
      label.textContent = t("permission." + key);
      const granted = allowed(key);
      if (explain) {
        const reason = document.createElement("small");
        reason.textContent = explain(key, granted);
        label.append(reason);
      }
      const icon = document.createElement("span");
      icon.className = "semantic-icon " + (granted ? "icon-check-circle" : title === "permissionPlanned" ? "icon-clock" : "icon-times-circle");
      icon.setAttribute("role", "img");
      icon.setAttribute("aria-label", t(granted ? "permissionAllowed" : title === "permissionPlanned" ? "permissionPlanned" : "permissionDenied"));
      row.append(label, icon);
      section.append(row);
    }
    return section;
  }));
}

export function refreshPermissions() {
  if (pending) return pending;
  pending = (async () => {
    try {
      const response = await fetch("/api/profile", { signal: AbortSignal.timeout(4500) });
      if (!response.ok) throw new Error();
      const next = await response.json();
      if (!profile || next.user !== profile.user || next.cluster !== profile.cluster || !next.permissions) throw new Error();
      const changed = !!profile.adminJobBatch !== !!next.adminJobBatch || !!profile.adminJobCancel !== !!next.adminJobCancel || !!profile.queueConfigEdit !== !!next.queueConfigEdit || !!profile.queueState !== !!next.queueState || !!profile.queueConfig !== !!next.queueConfig || !!profile.adminBatch !== !!next.adminBatch || !!profile.adminQueueSlots !== !!next.adminQueueSlots || !!profile.adminQueueClear !== !!next.adminQueueClear || !!profile.adminQueueExecution !== !!next.adminQueueExecution || !!profile.adminDrain !== !!next.adminDrain || !!profile.adminQueueActions !== !!next.adminQueueActions || !!profile.adminActions !== !!next.adminActions || reloadKeys.some(key => can(key) !== (next.permissions[key] === true));
      // Leave unsaved preferences and the current page's time zone alone.
      for (const key of ["permissions", "permissionsRevision", "ageuiAdmin", "adminActions", "adminJobBatch", "adminJobCancel", "queueConfigEdit", "queueState", "queueConfig", "adminQueueActions", "adminBatch", "adminQueueSlots", "adminQueueClear", "adminQueueExecution", "adminDrain", "ageuiRoles", "directRoles", "mappedRoles", "role", "allowClusterJobs", "allowClusterHistory"]) {
        profile[key] = next[key];
      }
      // Rebuild data modules together so late responses from the previous
      // scope cannot repopulate a closed dialog, chart or cached list.
      if (changed) {
        for (const dialog of document.querySelectorAll("dialog[open]")) dialog.close();
        document.body.replaceChildren();
        location.reload();
        return;
      }
      failed = false;
      document.dispatchEvent(new Event("permissionschange"));
    } catch {
      failed = true;
    } finally {
      pending = undefined;
      render();
    }
  })();
  render();
  return pending;
}

export function checkPermissions(response) {
  const revision = response.headers.get("X-AgeUI-Permissions-Revision");
  if (revision && revision !== profile?.permissionsRevision) void refreshPermissions();
  if (response.status === 403) onDenied();
}

function onDenied() {
  if (performance.now() - lastDenied < 5000) return;
  lastDenied = performance.now();
  void refreshPermissions();
}

document.addEventListener("permissiondenied", onDenied);
document.addEventListener("languagechange", render);
document.addEventListener("visibilitychange", () => {
  if (document.hidden) hiddenAt = Date.now();
  else if (Date.now() - hiddenAt >= 60000) void refreshPermissions();
});
