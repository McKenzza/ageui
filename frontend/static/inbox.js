import { allowed, serviceCategories, serviceAllowed } from "./permissions.js";
import { eventTypes } from "./event-types.js";
import { eventIndicator } from "./events.js";
import { shortNode } from "./host-name.js";
import { attachTooltip } from "./tooltip.js";
import { t } from "./i18n.js";
import { profile, dateFormat } from "./time-zone.js";
import { dismissOnBackdrop } from "./dialog-backdrop.js";

const trigger = document.querySelector("#open-inbox");
const badge = document.querySelector("#inbox-count");
const dialog = document.querySelector("#inbox");
const filters = document.querySelector("#inbox-filters");
const list = document.querySelector("#inbox-list");
const markAll = document.querySelector("#inbox-all");
const prev = document.querySelector("#inbox-prev");
const next = document.querySelector("#inbox-next");
const endpoint = "/api/notifications";
const cursors = [];
let revision = 0;
let page;
let saving = false;

function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text) node.textContent = text;
  if (className) node.className = className;
  return node;
}

const categories = { jobs: "jobsTab", node: "nodesTab", queue: "queuesTab", sessions: "activeSessions" };
for (const [category, , label, permission] of serviceCategories) {
  if (serviceAllowed(permission)) categories[category] = label;
}

for (const [name, title, choices] of [
  ["state", "status", { unread: "inboxUnread", read: "inboxRead" }],
  ["category", "inboxCategory", categories],
  ["severity", "inboxSeverity", { info: "eventInfo", warning: "eventWarning", error: "error", recovery: "eventRecovery" }],
]) {
  const label = element("label");
  const caption = element("span");
  caption.dataset.i18n = title;
  const select = element("select");
  select.name = name;
  for (const [value, key] of Object.entries({ "": "inboxAll", ...choices })) {
    const option = new Option(t(key), value);
    option.dataset.i18n = key;
    select.add(option);
  }
  caption.textContent = t(title);
  label.append(caption, select);
  filters.append(label);
}

let inboxUnread = 0, announcementUnread = 0;
document.addEventListener("announcementcount", event => { announcementUnread = event.detail; count(inboxUnread); });
function count(n) {
  inboxUnread = n;
  n += announcementUnread;
  badge.hidden = !n;
  badge.textContent = n > 99 ? "99+" : String(n);
  trigger.setAttribute("aria-label", t("inboxTitle") + (n ? " · " + t("inboxUnread") + " " + n : ""));
}

const eventLabels = {
  "queues-ready": "maintenanceQueuesReady",
  "drain-ready": "drainReady",
  load_alarm: "notifyAlarm", load_recovered: "notifyRecovered",
  started: "notifyStarted", succeeded: "notifySucceeded", failed: "notifyFailed", errorState: "notifyErrorState",
  held: "held", suspended: "suspended", resumed: "notifyResumed", waitMinutes: "notifyWait", runMinutes: "notifyRun",
  "cancel-job": "jobOperatorCancelled",
  "set-job-priority": "jobSetPriority",
  "reschedule-job": "jobOperatorReschedule",
  "suspend-job": "jobOperatorSuspend", "resume-job": "jobOperatorResume",
  hold: "jobHold", resume: "jobResume", cancel: "jobCancel",
};

function systemBody(item, stamp) {
  const { kind, severity, details = {} } = item;
  const recovered = severity === "recovery";
  const body = element("div");
  let title;
  if (kind === "import_complete") title = t("inboxImported");
  else if (kind === "ha_leader") title = t("inboxLeader");
  else if (item.category === "data") {
    title = t(kind + "Tab") + " · " + t(recovered ? "inboxFresh" : "inboxStale");
  } else if (item.category === "manager") {
    const source = kind === "smtp_tls" ? "SMTP" : "AgeUI HTTPS";
    const key = recovered ? "inboxRenewed" : severity === "error" ? "inboxExpired" : "inboxExpiring";
    title = source + " · " + t(key);
    body.append(element("div", stamp.format(details.expiry * 1000)));
  } else if (kind === "accounting") {
    title = t(recovered ? "eventHistoryImportRecovered" : "eventHistoryImportFailed");
  } else if (["qstat", "qstat_queues", "qhost"].includes(kind)) {
    title = (kind === "qstat_queues" ? "qstat -g c" : kind) + " · " + t(recovered ? "eventPollRecovered" : "eventPollFailed");
  } else {
    const source = kind === "database" ? t("inboxDatabase") : kind === "inbox_database" ? t("inboxStore") : kind.toUpperCase();
    title = source + " · " + t(recovered ? "inboxRestored" : "authStatus_unavailable");
  }
  body.prepend(element("strong", title));
  if (recovered && details.since) {
    body.append(element("div", stamp.format(details.since * 1000) + " → " + stamp.format(item.created * 1000)));
  }
  return body;
}

function notificationBody(item, stamp, parent = item) {
  if (["data", "admin", "manager"].includes(item.category)) return systemBody(item, stamp);
  if (item.details?.members) {
    const body = element("details", "", "notification-group");
    const { members, count } = item.details;
    const event = t(eventLabels[item.kind] || eventTypes[item.kind]?.[1] || "jobsHeading");
    const recovered = members.filter(m => m.severity === "recovery").length;
    const progress = recovered && recovered < count ? " · " + t("eventRecovery") + " " + recovered + "/" + count : "";
    body.append(element("summary", event + " × " + count + progress));
    for (const member of members) {
      const entry = notificationBody(member, stamp, item);
      if (member.details?.started) entry.prepend(eventIndicator(member.severity));
      body.append(entry);
    }
    if (count > members.length) body.append(element("div", "… +" + (count - members.length)));
    return body;
  }
  const error = item.severity === "error";
  const body = element("div");
  const details = item.details;
  const favorite = item.category === "node" || item.category === "queue";
  const event = t(eventLabels[item.kind] || eventTypes[item.kind]?.[1] || "jobsHeading");
  const id = item.job + (details?.tasks ? "." + (details.tasks === "all" ? t("jobTaskAll") : details.tasks) : "");
  let label = t("inboxRevoked");
  let params;
  if (favorite) {
    label = item.category === "node" ? shortNode(details.name) : details.name;
    if (item.kind === "queues-ready" && details.queues) label += " · " + details.queues;
    params = new URLSearchParams({ [item.category]: details.name });
  } else if (item.job) {
    label = event + (details?.minutes ? " " + details.minutes : "") + " · #" + id;
    if (item.submitted) {
      params = new URLSearchParams({ job: item.job, submitted: item.submitted });
      if (["failed", "succeeded"].includes(item.kind)) params.set("completed", "1");
    }
  }
  const title = element(params ? "a" : "strong", label);
  if (params) {
    title.href = "/?" + params;
    title.addEventListener("click", () => {
      if (!parent.read) save({ id: parent.id });
    });
  }
  body.append(title);
  if (favorite) {
    if (details.started) {
      const finish = details.ended || Math.floor(Date.now() / 1000);
      const seconds = Math.max(0, finish - details.started);
      const duration = [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
        .map(value => String(value).padStart(2, "0")).join(":");
      const range = [stamp.format(details.started * 1000)];
      if (details.ended) range.push(stamp.format(finish * 1000));
      body.append(element("div", range.join(" → ") + " · " + duration));
    }
    const related = item.category === "queue" ? shortNode(details.related) : details.related;
    body.append(element("div", [event, related, details.change].filter(Boolean).join(" · ")));
  } else if (item.kind === "cancel-job" && details?.reason) {
    body.append(element("div", details.name), element("div", t("jobCancelReason") + " · " + details.reason, "job-cancel-note"));
  } else if (details) {
    const info = [details.name];
    if (details.node) info.push(shortNode(details.node));
    if (Number.isFinite(details.runtime)) {
      const seconds = Math.round(details.runtime);
      info.push([Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
        .map(value => String(value).padStart(2, "0")).join(":"));
    }
    if (details.exit) info.push(t("historyExit") + " " + details.exit);
    if (details.failed) info.push(t("historyFailedCode") + " " + details.failed);
    body.append(element("div", info.filter(Boolean).join(" · ")));
  } else if (item.job) body.append(element("div", t(error ? "jobActionFailed" : "jobActionAccepted", { id: item.job })));
  return body;
}

function render() {
  const stamp = dateFormat(document.documentElement.lang, { dateStyle: "short", timeStyle: "medium" });
  const day = dateFormat(document.documentElement.lang, { dateStyle: "long" });
  const time = dateFormat(document.documentElement.lang, { timeStyle: "short" });
  const expanded = new Set([...list.querySelectorAll("details[open]")].map(node => node.closest("article").dataset.id));
  const scroll = list.scrollTop;
  let group;
  list.replaceChildren();
  if (!page.items.length) list.append(element("p", t("inboxEmpty")));
  for (const item of page.items) {
    const when = new Date(item.created * 1000);
    if (day.format(when) !== group) {
      group = day.format(when);
      list.append(element("h3", group));
    }
    const row = element("article", "", item.read ? "" : "unread");
    row.dataset.id = item.id;
    const icon = eventIndicator(item.severity);
    const body = notificationBody(item, stamp);
    if (expanded.has(String(item.id))) body.open = true;
    row.append(icon, body, element("time", time.format(when)));
    if (!item.read) {
      const button = element("button", t("inboxMark"), "settings-action");
      button.type = "button";
      button.addEventListener("click", () => save({ id: item.id }));
      row.append(button);
    }
    list.append(row);
  }
  list.scrollTop = scroll;
  markAll.disabled = !page.unread;
  prev.disabled = !cursors.length;
  next.disabled = !page.next;
}

async function load(background = false) {
  background = background === true;
  if (saving || document.hidden) return;
  const request = ++revision;
  const full = dialog.open;
  if (full && !background) prev.disabled = next.disabled = markAll.disabled = true;
  const query = full ? new URLSearchParams(new FormData(filters)) : new URLSearchParams({ count: 1 });
  if (full && cursors.length) query.set("before", cursors.at(-1));
  try {
    const response = await fetch(endpoint + "?" + query, { signal: AbortSignal.timeout(8000) });
    if (!response.ok) throw new Error();
    const data = await response.json();
    if (request !== revision) return;
    count(data.unread);
    if (!full || !dialog.open) return;
    if (!data.items.length && cursors.length) {
      cursors.length = 0;
      return load();
    }
    page = data;
    render();
  } catch {
    if (request === revision && full && !background) list.replaceChildren(element("p", t("inboxUnavailable")));
  }
}

async function save(fields) {
  if (saving) return;
  saving = true;
  revision++;
  dialog.setAttribute("aria-busy", "true");
  try {
    const response = await fetch(endpoint, { method: "POST", body: new URLSearchParams(fields),
      keepalive: true, signal: AbortSignal.timeout(8000) });
    if (!response.ok) throw new Error();
  } catch {
    list.prepend(element("p", t("inboxUnavailable")));
    return;
  } finally {
    saving = false;
    dialog.removeAttribute("aria-busy");
  }
  load();
}

function reset() {
  cursors.length = 0;
  list.replaceChildren(element("p", t("catalogLoading")));
  markAll.disabled = prev.disabled = next.disabled = true;
  load();
}

dismissOnBackdrop(dialog);
trigger.addEventListener("click", () => {
  dialog.showModal();
  reset();
});
document.querySelector("#inbox-close").addEventListener("click", () => dialog.close());
filters.addEventListener("change", reset);
markAll.addEventListener("click", () => save({ through: page.latest }));
prev.addEventListener("click", () => { cursors.pop(); load(); });
next.addEventListener("click", () => { cursors.push(page.next); load(); });

if (profile?.persistent && allowed("notifications.own")) {
  trigger.hidden = false;
  attachTooltip(trigger);
  document.addEventListener("inboxchange", load);
  load();
  document.addEventListener("visibilitychange", load);
  document.addEventListener("languagechange", load);
  setInterval(() => {
    if (!dialog.open || (!list.contains(document.activeElement) && !list.matches(":hover"))) load(true);
  }, 30000);
}
