import { t } from "./i18n.js";
import { dateFormat, timeZone, wallSeconds, wallTime } from "./time-zone.js";

const panel = document.querySelector("#maintenance");
const tools = panel.querySelector(".maintenance-tools");
const days = panel.querySelector(".maintenance-days");
const status = panel.querySelector('[role="status"]');
const list = panel.querySelector(".maintenance-list");
const form = panel.querySelector("form");
let nodes, request, records = [], timer, day;
let weekly = false;
const filters = { node: "", queue: "", state: "" };
const states = { planned: "annScheduled", active: "annActive", failed: "maintenanceFailed", cancelled: "maintenanceCancelled", done: "annEnded" };
const dates = ["warn", "drain", "start", "end"];
const fields = ["annTitle", "annBody", "annStart", "maintenanceDrain", "maintenanceStart", "maintenanceEnd"];

function el(tag, text = "") {
  const item = document.createElement(tag);
  item.textContent = text;
  return item;
}

function button(key, action) {
  const b = el("button", t(key));
  b.type = "button";
  b.className = "settings-action";
  b.onclick = action;
  return b;
}

const resources = m => m.targets?.length ? m.targets : [m];
const names = m => resources(m).map(target => target.node).join(", ");

function targetPicker(m) {
  const box = el("div");
  box.className = "maintenance-targets";
  const add = button("maintenanceAdd", () => append({}));
  box.append(add);
  function refresh() {
    const selectors = [...box.querySelectorAll("select")];
    const used = new Set(selectors.map(s => s.value));
    for (const select of selectors) {
      for (const option of select.options) option.disabled = option.value !== select.value && used.has(option.value);
      select.closest("fieldset").querySelector("button").hidden = selectors.length === 1;
    }
    add.disabled = selectors.length >= Math.min(64, nodes.length);
  }
  function append(target) {
    const row = el("fieldset");
    const legend = el("legend", t("node"));
    const select = el("select");
    select.required = true;
    select.setAttribute("aria-label", t("node"));
    const used = new Set([...box.querySelectorAll("select")].map(s => s.value));
    for (const n of nodes) select.add(new Option(n.name, n.name));
    select.value = target.node || nodes.find(n => !used.has(n.name))?.name || "";
    const choices = el("div");
    const remove = button("queueHostRemove", () => { row.remove(); refresh(); });
    function populate(saved) {
      choices.replaceChildren();
      const current = nodes.find(n => n.name === select.value);
      if (!current) {
        choices.textContent = target.node + " · " + t("nodeSnapshotUnavailable");
        return;
      }
      for (const q of current.queues) {
        const label = el("label");
        const check = el("input");
        check.type = "checkbox";
        check.value = q.name;
        check.checked = !saved || saved.includes(q.name);
        label.append(check, q.name);
        choices.append(label);
      }
    }
    select.onchange = () => { populate(); refresh(); };
    populate(target.queues);
    row.append(legend, select, choices, remove);
    box.insertBefore(row, add);
    refresh();
  }
  for (const target of resources(m)) append(target);
  return box;
}

const reminderOptions = [[1440, "maintenanceDay"], [60, "maintenanceHour"]];

function reminderPicker(m, warning, drain) {
  const box = el("fieldset");
  box.className = "maintenance-reminders";
  function caption(tag, key) {
    const item = el(tag, t(key));
    item.dataset.i18n = key;
    return item;
  }
  box.append(caption("legend", "maintenanceReminders"));
  for (const [minutes, key] of reminderOptions) {
    const label = el("label");
    const check = el("input");
    check.type = "checkbox";
    check.value = minutes;
    check.checked = m.reminders?.includes(minutes) ?? false;
    const when = el("small");
    label.append(check, caption("span", key), when);
    box.append(label);
  }
  box.append(caption("small", "maintenanceReminderHint"));
  function refresh() {
    const stamp = dateFormat(document.documentElement.lang, { dateStyle: "short", timeStyle: "short" });
    for (const check of box.querySelectorAll("input")) {
      const due = wallSeconds(drain.value) - Number(check.value) * 60;
      check.disabled = !(due > Math.max(Date.now() / 1000, wallSeconds(warning.value)));
      check.parentElement.querySelector("small").textContent = check.disabled ? "" : stamp.format(due * 1000);
    }
  }
  warning.oninput = drain.oninput = refresh;
  refresh();
  return box;
}

function edit(m = {}) {
  const picker = targetPicker(m);
  const inputs = [picker, el("input"), el("textarea")];
  inputs[1].type = "text";
  inputs[1].value = m.title || "";
  inputs[2].value = m.body || "";
  const now = Date.now();
  for (const [i, key] of dates.entries()) {
    const input = el("input");
    input.type = "datetime-local";
    input.value = wallTime(m[key] ? m[key] * 1000 : now + [0, 60, 120, 180][i] * 60000).slice(0, 16);
    inputs.push(input);
  }
  form.replaceChildren(el("strong", timeZone), picker);
  inputs.slice(1).forEach((input, i) => {
    const label = el("label");
    label.append(el("span", t(fields[i])), input);
    input.required = true;
    form.append(label);
  });
  const reminders = reminderPicker(m, inputs[3], inputs[4]);
  form.append(reminders);
  const save = button("matrixSave", null);
  save.type = "submit";
  form.append(el("p", t("maintenanceHint")), save, button("cancel", () => { form.hidden = true; }));
  form.onsubmit = event => {
    event.preventDefault();
    const [warn, drain, start, end] = inputs.slice(3).map(i => wallSeconds(i.value));
    if (!(warn <= drain && drain > Date.now() / 1000 && drain <= start && start < end)) {
      status.textContent = t("maintenanceError");
      return;
    }
    const targets = [...picker.querySelectorAll("fieldset")].map(row => {
      const queues = [...row.querySelectorAll("input:checked")].map(check => check.value);
      return { node: row.querySelector("select").value, queues, partial: queues.length < row.querySelectorAll("input").length };
    });
    if (targets.some(target => !target.node || !target.queues.length)) {
      status.textContent = t("maintenanceChoose");
      return;
    }
    const overlap = records.find(other => (!m.id || other.id !== m.id) && ["active", "planned"].includes(other.state) &&
      drain < other.end && other.drain < end && resources(other).some(o => targets.some(t => t.node === o.node)));
    if (overlap) {
      status.textContent = t("maintenanceOverlap") + " · " + names(overlap) + " · " + overlap.title;
      return;
    }
    const offsets = [...reminders.querySelectorAll("input:checked:enabled")].map(check => Number(check.value));
    if (offsets.some(minutes => drain - minutes * 60 <= Math.max(warn, Date.now() / 1000))) {
      inputs[4].oninput();
      status.textContent = t("maintenanceReminderHint");
      return;
    }
    update({ action: "save", id: m.id, revision: m.revision, targets, reminders: offsets,
      title: inputs[1].value, body: inputs[2].value, warn, drain, start, end });
  };
  form.hidden = false;
  picker.querySelector("select").focus();
}

function windowActions(card, m, stamp) {
  const request = { id: m.id, revision: m.revision };
  const now = Date.now() / 1000;
  const targets = resources(m).filter(r => !r.restored).map(r => r.node + " · " + r.queues.join(", ")).join("\n");
  function drainAction(action, key) {
    const run = button(key, () => {
      const hint = m.retryPending ? "maintenanceRetryHint" : "maintenanceStartHint";
      if (confirm([t(key) + " · " + m.title, targets, t(hint)].join("\n\n"))) {
        update({ ...request, action, confirm: true });
      }
    });
    run.dataset.maintenanceAction = action;
    card.append(run);
  }
  if (m.state === "planned" && m.drain > now) drainAction("start", "maintenanceStartNow");
  if (m.state === "active" && m.retryPending) card.append(el("p", t("adminUncertain")));
  if ((m.state === "failed" || m.retryPending) && m.end > now) drainAction("retry", "maintenanceRetry");
  if (m.state !== "active") return;

  const editor = el("form");
  editor.className = "maintenance-extend";
  editor.hidden = true;
  const open = button("maintenanceExtend", () => {
    editor.hidden = false;
    open.hidden = true;
    input.focus();
  });
  open.dataset.maintenanceAction = "extend";
  const label = el("label", t("maintenanceEnd") + " · " + timeZone);
  const input = el("input");
  input.type = "datetime-local";
  input.required = true;
  input.value = wallTime((Math.max(m.end, now) + 3600) * 1000).slice(0, 16);
  label.append(input);
  const submit = button("maintenanceExtend", null);
  submit.type = "submit";
  const error = el("p");
  error.role = "alert";
  editor.append(label, error, submit, button("cancel", () => {
    editor.hidden = true;
    open.hidden = false;
    open.focus();
  }));
  editor.onsubmit = event => {
    event.preventDefault();
    const end = wallSeconds(input.value);
    if (!(end > Math.max(m.end, Date.now() / 1000))) {
      error.textContent = t("maintenanceLater");
      return;
    }
    const overlap = records.find(other => other.id !== m.id && ["active", "planned"].includes(other.state) &&
      other.drain < end && other.end > m.drain && resources(other).some(o => resources(m).some(r => r.node === o.node)));
    if (overlap) {
      error.textContent = t("maintenanceOverlap") + " · " + names(overlap) + " · " + overlap.title;
      return;
    }
    if (confirm([t("maintenanceExtend") + " · " + m.title, targets, stamp(m.end) + " → " + stamp(end) + " · " + timeZone,
      t("maintenanceRepublish")].join("\n\n"))) update({ ...request, action: "extend", end });
  };
  card.append(open, editor);
}

function render() {
  const lang = document.documentElement.lang;
  const format = dateFormat(lang, { dateStyle: "short", timeStyle: "short" });
  const stamp = seconds => format.format(seconds * 1000);
  const filter = (key, label, values) => {
    const select = el("select");
    select.setAttribute("aria-label", t(label));
    select.add(new Option(t(label), ""));
    for (const value of [...new Set(values)].sort()) {
      select.add(new Option(key === "state" ? t(states[value]) : value, value));
    }
    select.value = filters[key];
    select.onchange = () => { filters[key] = select.value; render(); };
    return select;
  };
  const visible = records.filter(m => resources(m).some(r => (!filters.node || filters.node === r.node) &&
    (!filters.queue || r.queues.includes(filters.queue))) && (!filters.state || filters.state === m.state));
  const month = el("input");
  month.type = weekly ? "date" : "month";
  month.value = (day || wallTime(Date.now())).slice(0, weekly ? 10 : 7);
  month.onchange = () => { day = month.value ? month.value + (weekly ? "" : "-01") : undefined; render(); };
  tools.replaceChildren(month, button("maintenanceAll", () => { day = undefined; weekly = false; render(); }),
    button("maintenanceNew", () => edit()), button("refreshNow", () => update()),
    button(weekly ? "eventsMonth" : "reportWeek", () => { weekly = !weekly; day ||= wallTime(Date.now()).slice(0, 10); render(); }),
    filter("node", "allNodes", records.flatMap(resources).map(r => r.node)),
    filter("queue", "allQueues", records.flatMap(resources).flatMap(r => r.queues)),
    filter("state", "status", Object.keys(states)));
  month.setAttribute("aria-label", t("maintenance"));
  days.replaceChildren();
  const first = new Date(month.value + (weekly ? "" : "-01") + "T00:00:00Z");
  if (weekly) first.setUTCDate(first.getUTCDate() - (first.getUTCDay() + 6) % 7);
  const weekday = new Intl.DateTimeFormat(lang, { weekday: "short", timeZone: "UTC" });
  for (let i = 0; i < 7; i++) days.append(el("small", weekday.format(Date.UTC(2024, 0, i + 1))));
  const stampDay = date => date.toISOString().slice(0, 10);
  const intervals = visible.map(m => ({ m, from: wallTime(m.drain * 1000).slice(0, 10),
    to: wallTime((m.end - 1) * 1000).slice(0, 10) }));
  const at = i => new Date(first.getTime() + i * 86400000);
  for (let i = 0; i < (weekly ? 7 : 31); i++) {
    const current = at(i);
    if (!weekly && current.getUTCMonth() !== first.getUTCMonth()) break;
    const date = stampDay(current);
    const b = el("button", current.getUTCDate());
    b.setAttribute("aria-label", date);
    b.type = "button";
    if (!i) b.style.gridColumnStart = (first.getUTCDay() + 6) % 7 + 1;
    const matches = intervals.filter(({ m, from, to }) => m.state !== "cancelled" && from <= date && to >= date).map(x => x.m);
    if (matches.length) {
      b.className = "scheduled";
      b.title = matches.map(m => names(m) + " · " + m.title).join("\n");
    }
    b.setAttribute("aria-pressed", String(day === date));
    b.onclick = () => { day = date; weekly = false; render(); };
    days.append(b);
  }
  list.replaceChildren();
  const begin = weekly ? stampDay(first) : day;
  const end = weekly ? stampDay(at(6)) : day;
  for (const { m, from, to } of intervals) {
    if (begin && (from > end || to < begin)) continue;
    const card = el("article");
    card.append(el("strong", t(states[m.state]) + " · " + m.title), el("p", m.owner + " · " + m.body),
      el("p", t("annStart") + " " + stamp(m.warn) + " · Drain " + stamp(m.drain)),
      el("p", stamp(m.start) + " — " + stamp(m.end) + " · " + timeZone));
    if (m.reminders?.length) {
      const times = m.reminders.map(minutes => stamp(m.drain - minutes * 60));
      card.append(el("p", t("maintenanceReminders") + " · " + times.join(" · ")));
    }
    for (const target of resources(m)) {
      const line = el("p", target.node + " · " + target.queues.join(", "));
      if (m.state === "active") {
        const p = target.progress;
        const key = target.restored ? "annEnded" : !p || !p.disabled || Date.now() / 1000 - p.checked > 60 ?
          "drainIncomplete" : p.jobs || p.slots ? "drainWaiting" : target.partial ? "maintenanceQueuesReady" : "drainReady";
        line.append(el("br"), el("strong", t(key)));
        if (p) line.append(" · " + t("drainJobs") + " " + p.jobs + " · " + t("slots") + " " + p.slots);
      }
      card.append(line);
    }
    card.append(el("small", m.actor + " · " + stamp(m.changed)));
    if (m.state === "active") card.append(el("p", t("maintenanceRestore")));
    if (["planned", "failed"].includes(m.state)) {
      card.append(button("annEdit", () => edit(m)), button("cancel", () => {
        if (confirm(t("cancel") + " · " + names(m) + " · " + m.title + "?"))
          update({ action: "cancel", id: m.id, revision: m.revision, node: m.node });
      }));
    }
    windowActions(card, m, stamp);
    list.append(card);
  }
  if (!list.childElementCount) list.append(el("p", t("maintenanceEmpty")));
}

async function update(data) {
  if (panel.hidden || !panel.open) return;
  if (request) {
    if (data) status.textContent = t("catalogLoading");
    return;
  }
  const controller = request = new AbortController();
  status.textContent = t("catalogLoading");
  try {
    let uncertain = false;
    const options = { signal: AbortSignal.any([controller.signal, AbortSignal.timeout(30000)]) };
    const path = "/api/admin/maintenance";
    if (data) {
      const result = await fetch(path, { ...options, method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(data) });
      if (result.status === 409) {
        status.textContent = t("maintenanceError");
        return;
      }
      if (result.status === 502 && data.confirm) uncertain = true;
      else if (!result.ok) throw new Error();
      form.hidden = true;
      day = undefined;
      weekly = false;
      filters.node = filters.queue = filters.state = "";
    }
    const response = await fetch(path, options);
    if (!response.ok) throw new Error();
    const rows = await response.json();
    if (controller.signal.aborted) return;
    records = rows;
    render();
    status.textContent = uncertain ? t("adminUncertain") : "";
  } catch {
    if (!controller.signal.aborted) {
      records = [];
      render();
      status.textContent = t(data?.confirm ? "adminUncertain" : "maintenanceError");
    }
  } finally {
    if (request === controller) request = null;
  }
}

export function closeMaintenance() {
  clearInterval(timer);
  request?.abort();
  request = null;
  panel.hidden = form.hidden = true;
  records = [];
  list.replaceChildren();
  days.replaceChildren();
  tools.replaceChildren();
}

export function openMaintenance(snapshot) {
  nodes = snapshot;
  panel.hidden = false;
  panel.ontoggle = () => { if (panel.open) update(); };
  timer = setInterval(() => { if (form.hidden && !list.querySelector("form:not([hidden])") && !panel.contains(document.activeElement)) update(); }, 60000);
  update();
}

document.addEventListener("languagechange", () => {
  if (panel.hidden) return;
  render();
  if (!form.hidden) {
    form.querySelector("p:last-of-type").textContent = t("maintenanceHint");
    form.querySelector('[type="submit"]').textContent = t("matrixSave");
    form.lastElementChild.textContent = t("cancel");
    form.querySelector(".maintenance-targets > button").textContent = t("maintenanceAdd");
    form.querySelector('input[type="datetime-local"]').oninput();
    for (const row of form.querySelectorAll(".maintenance-targets fieldset")) {
      row.querySelector("legend").textContent = t("node");
      row.querySelector("select").setAttribute("aria-label", t("node"));
      row.querySelector("button").textContent = t("queueHostRemove");
    }
  }
  form.querySelectorAll(":scope > label span").forEach((span, i) => { span.textContent = t(fields[i]); });
});
