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

for (const [name, title, choices] of [
  ["state", "status", { unread: "inboxUnread", read: "inboxRead" }],
  ["category", "inboxCategory", { jobs: "jobsTab", sessions: "activeSessions" }],
  ["severity", "inboxSeverity", { info: "eventInfo", error: "error" }],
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

function count(n) {
  badge.hidden = !n;
  badge.textContent = n > 99 ? "99+" : String(n);
  trigger.setAttribute("aria-label", t("inboxTitle") + (n ? " · " + t("inboxUnread") + " " + n : ""));
}

const eventLabels = {
  started: "notifyStarted", succeeded: "notifySucceeded", failed: "notifyFailed", errorState: "notifyErrorState",
  held: "held", suspended: "suspended", resumed: "notifyResumed", waitMinutes: "notifyWait", runMinutes: "notifyRun",
  hold: "jobHold", resume: "jobResume", cancel: "jobCancel",
};

function render() {
  const day = dateFormat(document.documentElement.lang, { dateStyle: "long" });
  const time = dateFormat(document.documentElement.lang, { timeStyle: "short" });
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
    const error = item.severity === "error";
    const icon = element("span", "", "semantic-icon " + (error ? "icon-times-circle" : "icon-info-circle"));
    icon.setAttribute("aria-label", t(error ? "error" : "eventInfo"));
    icon.setAttribute("role", "img");
    const body = element("div");
    const details = item.details;
    const event = t(eventLabels[item.kind] || "jobsHeading");
    const id = item.job + (details?.tasks ? "." + details.tasks : "");
    const label = item.job ? event + (details?.minutes ? " " + details.minutes : "") + " · #" + id : t("inboxRevoked");
    const title = element(item.submitted ? "a" : "strong", label);
    if (item.submitted) {
      const params = new URLSearchParams({ job: item.job, submitted: item.submitted });
      if (["failed", "succeeded"].includes(item.kind)) params.set("completed", "1");
      title.href = "/?" + params;
      title.addEventListener("click", () => {
        if (!item.read) save({ id: item.id });
      });
    }
    body.append(title);
    if (details) {
      const info = [details.name];
      if (details.exit) info.push(t("historyExit") + " " + details.exit);
      if (details.failed) info.push(t("historyFailedCode") + " " + details.failed);
      body.append(element("div", info.filter(Boolean).join(" · ")));
    } else if (item.job) body.append(element("div", t(error ? "jobActionFailed" : "jobActionAccepted", { id: item.job })));
    row.append(icon, body, element("time", time.format(when)));
    if (!item.read) {
      const button = element("button", t("inboxMark"), "settings-action");
      button.type = "button";
      button.addEventListener("click", () => save({ id: item.id }));
      row.append(button);
    }
    list.append(row);
  }
  markAll.disabled = !page.unread;
  prev.disabled = !cursors.length;
  next.disabled = !page.next;
}

async function load() {
  if (saving || document.hidden) return;
  const request = ++revision;
  const full = dialog.open;
  if (full) prev.disabled = next.disabled = markAll.disabled = true;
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
    if (request === revision && full) list.replaceChildren(element("p", t("inboxUnavailable")));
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

if (profile?.persistent) {
  trigger.hidden = false;
  attachTooltip(trigger);
  document.addEventListener("inboxchange", load);
  load();
  document.addEventListener("visibilitychange", load);
  document.addEventListener("languagechange", load);
  setInterval(() => { if (!dialog.open) load(); }, 30000);
}
