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
const fields = ["node", "annTitle", "annBody", "annStart", "maintenanceDrain", "maintenanceStart", "maintenanceEnd"];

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

function edit(m = {}) {
  const node = el("select");
  for (const n of nodes) node.add(new Option(n.name, n.name));
  if (m.node) node.value = m.node;
  const queues = el("p");
  node.onchange = () => {
    queues.textContent = nodes.find(n => n.name === node.value)?.queues.map(q => q.name).join(", ") || "";
  };
  node.onchange();
  const inputs = [node, el("input"), el("textarea")];
  inputs[1].value = m.title || "";
  inputs[2].value = m.body || "";
  const now = Date.now();
  for (const [i, key] of dates.entries()) {
    const input = el("input");
    input.type = "datetime-local";
    input.value = wallTime(m[key] ? m[key] * 1000 : now + [0, 60, 120, 180][i] * 60000).slice(0, 16);
    inputs.push(input);
  }
  form.replaceChildren(el("strong", timeZone));
  inputs.forEach((input, i) => {
    const label = el("label");
    label.append(el("span", t(fields[i])), input);
    input.required = true;
    form.append(label);
    if (!i) form.append(queues);
  });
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
    const selected = nodes.find(n => n.name === node.value);
    update({ action: "save", id: m.id, revision: m.revision, node: node.value,
      queues: selected.queues.map(q => q.name), title: inputs[1].value, body: inputs[2].value, warn, drain, start, end });
  };
  form.hidden = false;
  node.focus();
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
  const visible = records.filter(m => (!filters.node || filters.node === m.node) &&
    (!filters.queue || m.queues.includes(filters.queue)) && (!filters.state || filters.state === m.state));
  const month = el("input");
  month.type = weekly ? "date" : "month";
  month.value = (day || wallTime(Date.now())).slice(0, weekly ? 10 : 7);
  month.onchange = () => { day = month.value ? month.value + (weekly ? "" : "-01") : undefined; render(); };
  tools.replaceChildren(month, button("maintenanceAll", () => { day = undefined; weekly = false; render(); }),
    button("maintenanceNew", () => edit()), button("refreshNow", () => update()),
    button(weekly ? "eventsMonth" : "reportWeek", () => { weekly = !weekly; day ||= wallTime(Date.now()).slice(0, 10); render(); }),
    filter("node", "allNodes", records.map(m => m.node)),
    filter("queue", "allQueues", records.flatMap(m => m.queues)),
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
      b.title = matches.map(m => m.node + " · " + m.title).join("\n");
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
    const p = m.progress;
    let key = m.state === "active" ? null : states[m.state];
    if (!key) key = !p || !p.disabled || Date.now() / 1000 - p.checked > 60 ? "drainIncomplete" :
      p.jobs || p.slots ? "drainWaiting" : "drainReady";
    card.append(el("strong", t(key) + " · " + m.node + " · " + m.title),
      el("p", m.queues.join(", ") + " · " + m.owner), el("p", m.body),
      el("p", t("annStart") + " " + stamp(m.warn) + " · Drain " + stamp(m.drain)),
      el("p", stamp(m.start) + " — " + stamp(m.end) + " · " + timeZone),
      el("small", m.actor + " · " + stamp(m.changed)));
    if (m.state === "active") {
      if (p) card.append(el("p", t("drainJobs") + " " + p.jobs + " · " + t("slots") + " " + p.slots));
      card.append(el("p", t("maintenanceRestore")));
    }
    if (["planned", "failed"].includes(m.state)) {
      card.append(button("annEdit", () => edit(m)), button("cancel", () => {
        if (confirm(t("cancel") + " · " + m.node + " · " + m.title + "?"))
          update({ action: "cancel", id: m.id, revision: m.revision, node: m.node });
      }));
    }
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
    const options = { signal: AbortSignal.any([controller.signal, AbortSignal.timeout(30000)]) };
    const path = "/api/admin/maintenance";
    if (data) {
      const result = await fetch(path, { ...options, method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(data) });
      if (!result.ok) throw new Error();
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
    status.textContent = "";
  } catch {
    if (!controller.signal.aborted) {
      records = [];
      render();
      status.textContent = t("maintenanceError");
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
  timer = setInterval(() => { if (form.hidden && !panel.contains(document.activeElement)) update(); }, 60000);
  update();
}

document.addEventListener("languagechange", () => {
  if (panel.hidden) return;
  render();
  if (!form.hidden) {
    form.querySelector("p:last-of-type").textContent = t("maintenanceHint");
    form.querySelector('[type="submit"]').textContent = t("matrixSave");
    form.querySelector('[type="button"]').textContent = t("cancel");
  }
  form.querySelectorAll("label span").forEach((span, i) => { span.textContent = t(fields[i]); });
});
