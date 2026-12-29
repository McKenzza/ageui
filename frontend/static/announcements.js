import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";
import { t } from "./i18n.js";
import { can } from "./permissions.js";
import { profile, wallTime, wallSeconds, dateFormat, timeZone, calendarDate } from "./time-zone.js";
import { mountDateRangeCalendar, dateKey } from "./date-range-calendar.js";

const panel = document.querySelector("#announcement-admin");
const banner = document.querySelector("#announcement-banner");
const inbox = document.querySelector("#announcement-inbox");
const levels = { error: "annCritical", warning: "eventWarning", info: "eventInfo" };
const states = ["annActive", "annScheduled", "annDraft", "annEnded"];
let editorCalendar;
let version = 0, poll = 0, filter = "", notices = [];

function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text) node.textContent = text;
  if (className) node.className = className;
  return node;
}

function button(key, action) {
  const node = element("button", t(key), "settings-action");
  node.type = "button";
  node.dataset.i18n = key;
  node.onclick = action;
  return node;
}

function select(options, value) {
  const node = element("select");
  for (const [id, key] of Object.entries(options)) {
    const option = new Option(t(key), id);
    option.dataset.i18n = key;
    node.add(option);
  }
  node.value = value;
  return node;
}

function date(seconds) {
  return seconds ? dateFormat(document.documentElement.lang, { dateStyle: "short", timeStyle: "short" }).format(seconds * 1000) : "—";
}

async function request(admin, data, query = "") {
  const response = await fetch((admin ? "/api/admin/announcements" : "/api/announcements") + query, {
    signal: AbortSignal.timeout(8000),
    ...(data && { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(data) }),
  });
  if (!response.ok) throw new Error(response.status === 409 ? "adminChanged" : response.status === 400 ? "annInvalid" : "inboxUnavailable");
  return response.json();
}

function error(parent, reason) {
  parent.querySelector(".ann-error")?.remove();
  const message = element("p", t(["adminChanged", "annInvalid"].includes(reason.message) ? reason.message : "inboxUnavailable"), "ann-error");
  message.role = "alert";
  parent.append(message);
}

function card(n) {
  const box = element("article", "", "ann-card ann-" + n.level);
  box.append(element("small", t(levels[n.level]) + " · " + date(n.starts) + " – " + date(n.ends)),
    element("strong", n.reminder ? t("maintenanceReminder") + " · " + n.title : n.title), element("p", n.body));
  return box;
}

function userCard(n) {
  const box = card(n);
  if (n.body.length > 300 || n.body.split("\n").length > 5) {
    const details = element("details");
    const body = box.querySelector("p");
    details.append(element("summary", t("annBody")), body);
    box.append(details);
  }
  if (n.acknowledged) box.append(element("small", "✓ " + t("annAck") + " · " + date(n.acknowledged)));
  else if (n.require || !n.seen) {
    const action = button(n.require ? "annAck" : "annRead", async () => {
      action.disabled = true;
      try {
        await request(false, { action: n.require ? "ack" : "read", revision: n.revision });
        await loadNotices();
      } catch (reason) { error(box, reason); }
      finally { action.disabled = false; }
    });
    box.append(action);
    if (n.require && !n.seen) {
      box.append(button("annRead", async () => {
        try {
          await request(false, { action: "read", revision: n.revision });
          await loadNotices();
        } catch (reason) { error(box, reason); }
      }));
    }
  } else box.append(element("small", "✓ " + t("inboxRead")));
  return box;
}

function renderNotices() {
  const active = notices.filter(n => n.ends * 1000 > Date.now());
  const unread = active.filter(n => n.require ? !n.acknowledged : !n.seen);
  document.dispatchEvent(new CustomEvent("announcementcount", { detail: unread.length }));
  inbox.hidden = !active.length;
  inbox.querySelector("summary").textContent = t("announcements") + " · " + unread.length + "/" + active.length;
  inbox.querySelector("div").replaceChildren(...active.map(userCard));
  const important = unread.filter(n => n.banner);
  banner.hidden = !important.length;
  banner.replaceChildren();
  if (!important.length) return;
  const first = userCard(important[0]);
  if (important.length > 1) {
    const more = button("announcements", () => {
      document.querySelector("#open-inbox").click();
      inbox.open = true;
      inbox.querySelector("summary").focus();
    });
    more.textContent += " +" + (important.length - 1);
    first.append(more);
  }
  banner.append(first);
}

async function loadNotices() {
  const id = ++poll;
  try {
    const data = await request(false);
    if (id !== poll) return;
    data.sort((a, b) => Object.keys(levels).indexOf(a.level) - Object.keys(levels).indexOf(b.level));
    if (!inbox.querySelector(".ann-error[role=alert]") && JSON.stringify(notices) === JSON.stringify(data) && notices.every(n => n.ends * 1000 > Date.now())) return;
    notices = data;
    renderNotices();
  } catch {
    if (id === poll) {
      notices = [];
      renderNotices();
      inbox.hidden = false;
      error(inbox.querySelector("div"), {});
    }
  }
}

function state(n) {
  if (n.finished || n.ends * 1000 <= Date.now()) return "annEnded";
  return n.draft ? "annDraft" : n.published ? "annActive" : "annScheduled";
}

async function save(data, parent) {
  const id = version;
  if (parent.ariaBusy === "true") return;
  parent.ariaBusy = "true";
  try {
    await request(true, data);
    if (version === id) showAnnouncements(true);
    loadNotices();
  } catch (reason) { error(parent, reason); }
  finally { parent.ariaBusy = "false"; }
}

function download(rows) {
  const csv = rows.map(row => row.map(value => '"' + String(value).replace(/^[=+@\-\s]/, "'$&").replaceAll('"', '""') + '"').join(",")).join("\r\n");
  const link = element("a");
  link.href = URL.createObjectURL(new Blob(["\ufeff" + csv], { type: "text/csv;charset=utf-8" }));
  link.download = "announcements.csv";
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 1000);
}

async function statistics(box, n) {
  const area = element("div", t("catalogLoading"));
  if (box.querySelector(".ann-stats")) { box.querySelector(".ann-stats").remove(); return; }
  area.className = "ann-stats";
  box.append(area);
  try {
    const rows = await request(true, null, "?revision=" + encodeURIComponent(n.revision));
    const seen = rows.filter(r => r.seen).length;
    const confirmed = rows.filter(r => r.acknowledged).length;
    const table = [[t("auditUser"), t("inboxRead"), t("annConfirmed")], ...rows.map(r => [r.owner, date(r.seen), date(r.acknowledged)])];
    const search = element("input");
    search.type = "search";
    search.placeholder = t("auditUser");
    const list = element("div", "", "ann-rows");
    search.oninput = () => list.replaceChildren(...table.filter(([user], i) => !i || user.includes(search.value))
      .map(row => element("div", row.join(" · "))));
    search.oninput();
    const csv = element("button", "CSV", "settings-action");
    csv.type = "button";
    csv.onclick = () => download(table);
    area.replaceChildren(element("p", t("inboxRead") + " " + seen + "/" + rows.length + " · " + t("annConfirmed") + " " + confirmed + "/" + rows.length), search, csv);
    if (profile.email && n.require && state(n) === "annActive" && confirmed < rows.length) {
      area.append(button("annRemind", () => save({ ...n, action: "remind" }, box)));
    }
    area.append(list);
  } catch (reason) { area.replaceChildren(); error(area, reason); }
}

function adminCard(n) {
  const box = card(n);
  const target = n.audience === "all" ? t("inboxAll") : n.targets.map(v => n.audience === "roles" ? t("profileRole_" + v) : v).join(", ");
  box.prepend(element("strong", t(state(n)) + " · " + target));
  if (n.published) box.append(button("annStats", () => statistics(box, n)));
  if (state(n) !== "annEnded") {
    box.append(button("annEdit", () => edit(n)), button("annFinish", () => {
      if (confirm(t("annFinish") + " — " + n.title + "?")) save({ ...n, action: "finish" }, box);
    }));
  }
  return box;
}

export async function showAnnouncements(open) {
  const id = ++version;
  editorCalendar?.destroy();
  editorCalendar = undefined;
  panel.classList.add("panel");
  dismissTooltipWithin(panel);
  panel.hidden = !open;
  panel.replaceChildren();
  if (!open) return;
  const options = Object.fromEntries(states.map(key => [key, key]));
  const status = select({ "": "inboxAll", ...options }, filter);
  status.setAttribute("aria-label", t("announcements"));
  const list = element("div", t("catalogLoading"));
  const toolbar = element("div", "", "ann-toolbar");
  const refresh = element("button", "", "icon-button");
  refresh.type = "button";
  refresh.setAttribute("aria-label", t("refreshNow"));
  const icon = element("span", "", "semantic-icon icon-sync");
  icon.setAttribute("aria-hidden", "true");
  refresh.append(icon);
  attachTooltip(refresh, { label: () => t("refreshNow") });
  refresh.onclick = () => {
    const focused = document.activeElement === refresh;
    void showAnnouncements(true);
    if (focused) panel.querySelector(".ann-toolbar .icon-button").focus({ preventScroll: true });
  };
  toolbar.append(button("annNew", () => edit({})), status, refresh);
  panel.append(toolbar, list);
  try {
    const data = await request(true);
    if (id !== version) return;
    status.onchange = () => {
      filter = status.value;
      const items = data.filter(n => !filter || state(n) === filter);
      list.replaceChildren(...items.map(adminCard));
      if (!items.length) list.textContent = t("inboxEmpty");
    };
    status.onchange();
  } catch (reason) { list.replaceChildren(); error(list, reason); }
}

function edit(n) {
  version++;
  panel.classList.remove("panel");
  const form = element("form", "", "ann-form panel");
  panel.replaceChildren(form);
  function field(key, control, type, value) {
    const label = element("label");
    if (type) control.type = type;
    if (type === "checkbox") {
      control.checked = !!value;
      label.append(control, element("span", t(key)));
    } else {
      if (value !== undefined) control.value = value;
      control.required = true;
      label.append(element("span", t(key)), control);
    }
    label.querySelector("span").dataset.i18n = key;
    form.append(label);
    return control;
  }
  const title = field("annTitle", element("input"), "text", n.title);
  const body = field("annBody", element("textarea"), null, n.body);
  body.rows = 4;
  const level = field("inboxSeverity", select(levels, n.level ?? "warning"));
  const audience = field("annAudience", select({ all: "inboxAll", roles: "auditRole", queues: "queuesTab" }, n.audience ?? "all"));
  const targets = element("div", "", "ann-targets");
  form.append(targets);
  audience.onchange = async () => {
    const mode = audience.value;
    targets.replaceChildren();
    if (mode === "all") return;
    let names = ["user", "operator", "manager"];
    if (mode === "queues") {
      try {
        const response = await fetch("/api/queues", { signal: AbortSignal.timeout(8000) });
        if (!response.ok) throw new Error();
        names = (await response.json()).map(q => q.name ?? q);
        if (mode !== audience.value) return;
      } catch { if (mode === audience.value) error(targets, {}); return; }
    }
    targets.replaceChildren();
    for (const name of names) {
      const label = element("label");
      const check = element("input");
      Object.assign(check, { type: "checkbox", value: name, checked: n.audience === mode && n.targets.includes(name) });
      label.append(check, mode === "roles" ? t("profileRole_" + name) : name);
      targets.append(label);
    }
  };
  audience.onchange();
  const starts = field("annStart", element("input"), "datetime-local", wallTime(n.starts ? n.starts * 1000 : Date.now()).slice(0, 16));
  const ends = field("annEnd", element("input"), "datetime-local", wallTime(n.ends ? n.ends * 1000 : Date.now() + 86400000).slice(0, 16));
  const dates = element("div", "", "ann-period"), calendar = element("div"), hint = element("small");
  const toggle = element("button", t("eventsDate"), "settings-action");
  calendar.id = "ann-calendar";
  toggle.type = "button";
  toggle.setAttribute("aria-controls", calendar.id);
  toggle.setAttribute("aria-expanded", "false");
  toggle.onclick = () => toggle.setAttribute("aria-expanded", String(toggle.getAttribute("aria-expanded") !== "true"));
  dates.append(toggle, calendar, element("div", timeZone), hint);
  panel.prepend(dates);
  function selectedDates() {
    const from = wallSeconds(starts.value), to = wallSeconds(ends.value);
    return from && to && from <= to ? { from: calendarDate(from * 1000), to: calendarDate(to * 1000) } : {};
  }
  const range = mountDateRangeCalendar(calendar, hint, "eventsDate", ({ from, to }) => {
    if (!from) return;
    for (const [input, day] of [[starts, from], [ends, to]]) {
      const key = String(dateKey(day));
      input.value = key.slice(0, 4) + "-" + key.slice(4, 6) + "-" + key.slice(6) + input.value.slice(10);
    }
  }, selectedDates());
  editorCalendar = range;
  starts.onchange = ends.onchange = () => range.setRange(selectedDates());
  const display = field("annBanner", element("input"), "checkbox", n.banner ?? true);
  const require = field("annRequire", element("input"), "checkbox", n.require);
  const email = field("notifyTitle", element("input"), "checkbox", n.email);
  email.disabled = !profile.email;
  if (email.disabled) email.checked = false;
  level.onchange = () => {
    display.disabled = require.disabled = level.value === "error";
    display.checked = level.value !== "info";
    require.checked = level.value === "error";
  };
  if (level.value === "error") level.onchange();
  const preview = element("div");
  function data() {
    return { action: "save", id: n.id, revision: n.revision, title: title.value.trim(), body: body.value.trim(),
      starts: wallSeconds(starts.value), ends: wallSeconds(ends.value), level: level.value, banner: display.checked,
      require: require.checked, email: email.checked, audience: audience.value,
      targets: [...targets.querySelectorAll("input:checked")].map(check => check.value) };
  }
  function submit(draft) {
    if (!form.reportValidity()) return;
    const item = data();
    if (!item.starts || !(item.ends > Math.max(item.starts, Date.now() / 1000)) || (item.audience !== "all" && !item.targets.length)) {
      error(form, new Error("annInvalid"));
      return;
    }
    if (n.published && !confirm(t("annRevision"))) return;
    filter = "";
    save({ ...item, draft }, form);
  }
  form.oninput = () => preview.replaceChildren();
  const actions = element("div");
  actions.append(button("adminPreview", async () => {
    const item = data();
    const query = new URLSearchParams({ audience: item.audience });
    for (const target of item.targets) query.append("target", target);
    const box = card(item);
    preview.replaceChildren(box);
    try {
      const names = await request(true, null, "?" + query);
      const recipients = element("details");
      recipients.append(element("summary", t("annAudience") + " · " + names.length), element("div", names.join(", "), "ann-rows"));
      box.append(recipients);
    } catch (reason) { error(box, reason); }
  }),
    button("cancel", () => showAnnouncements(true)), button("annDraft", () => submit(true)), button("annPublish", () => submit(false)));
  form.onsubmit = event => event.preventDefault();
  form.append(preview, actions);
  title.focus();
}

if (profile?.announcements && can("notifications.own")) {
  loadNotices();
  setInterval(() => { if (!document.hidden) loadNotices(); }, 15000);
  document.addEventListener("visibilitychange", () => { if (!document.hidden) loadNotices(); });
}
document.addEventListener("languagechange", () => {
  renderNotices();
  if (!panel.hidden && !panel.querySelector("form")) showAnnouncements(true);
});
