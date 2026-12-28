import { t } from "./i18n.js";
import { profile } from "./time-zone.js";
import { attachTooltip } from "./tooltip.js";

const trigger = document.querySelector("#job-watch-trigger");
const form = document.querySelector("#job-watch");
const home = form.parentElement;
const inbox = form.elements.inbox;
const email = form.elements.email;
const save = form.querySelector("button[type=submit]");
const remove = form.querySelector("button[type=button]");
const note = form.querySelector("[role=status]");
const refreshTooltip = attachTooltip(trigger);
let current;
let pageRequest;
const verified = new WeakSet();

function markWatch(button, active) {
  button.dataset.active = String(active);
  button.setAttribute("aria-label", t(active ? "watchEdit" : "watchTitle") + " · #" + button.dataset.watchId);
}

export async function refreshRowWatches(rows) {
  pageRequest?.abort();
  const buttons = [...rows.querySelectorAll("[data-watch-id]")];
  if (!buttons.length) return;
  const controller = pageRequest = new AbortController();
  const ids = buttons.map(button => button.dataset.watchId).join(",");
  try {
    const response = await fetch("/api/job-watches?ids=" + ids, {
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(6000)]),
    });
    if (!response.ok) return;
    const watches = await response.json();
    if (controller.signal.aborted) return;
    for (const button of buttons) {
      if (verified.has(button)) continue;
      const { watchId, submitted } = button.dataset;
      markWatch(button, watches.some(([id, stamp]) => id === Number(watchId) && (!submitted || stamp === Number(submitted))));
    }
  } catch {
    // The card still loads the authoritative channels for the selected job.
  }
}

function syncRowWatch() {
  const { id, submitted, inbox, email } = current;
  for (const button of document.querySelectorAll("#jobs [data-watch-id]")) {
    if (Number(button.dataset.watchId) === id && (!button.dataset.submitted || Number(button.dataset.submitted) === submitted)) {
      verified.add(button);
      markWatch(button, inbox || email);
    }
  }
}

function render() {
  const active = current.inbox || current.email;
  trigger.setAttribute("aria-label", t(active ? "watchEdit" : "watchTitle"));
  trigger.dataset.active = String(active);
  refreshTooltip();
  inbox.checked = current.inbox || !active;
  email.checked = current.email;
  email.disabled = !profile.email?.address;
  remove.hidden = !active;
  note.textContent = "";
  save.disabled = !inbox.checked && (!email.checked || email.disabled);
}

function expand(open) {
  form.hidden = !open;
  trigger.setAttribute("aria-expanded", String(open));
}

export function resetJobWatch() {
  if (form.parentElement !== home) home.prepend(form);
  current = undefined;
  trigger.disabled = form.querySelector("fieldset").disabled = false;
  trigger.hidden = true;
  expand(false);
}

export async function loadJobWatch(job, fields, signal, dialog) {
  if (!profile?.persistent || job.tasks || (job.owner && job.owner !== profile.user)) return;
  const submitted = fields.find(f => f.name === "submission_time")?.timestamp || job.submitted_at;
  if (!submitted || signal.aborted) return;
  const url = "/api/job-watches?" + new URLSearchParams({ id: job.id, submitted });
  try {
    const response = await fetch(url, { signal });
    if (!response.ok) return;
    const state = await response.json();
    if (signal.aborted) return;
    current = { url, signal, dialog, id: job.id, submitted, ...state };
    render();
    trigger.hidden = Boolean(dialog);
    syncRowWatch();
    if (dialog) {
      dialog.querySelector(".job-details-content").append(form);
      expand(true);
      inbox.focus();
    }
    return true;
  } catch {
    // The rest of the job card remains usable without the inbox.
  }
}

trigger.addEventListener("click", () => {
  render();
  expand(form.hidden);
});
form.addEventListener("change", () => {
  save.disabled = !inbox.checked && (!email.checked || email.disabled);
});

async function update(cancel) {
  const target = current;
  if (!target || trigger.disabled) return;
  const body = new URLSearchParams({
    inbox: cancel || !inbox.checked ? "0" : "1",
    email: cancel || !email.checked || email.disabled ? "0" : "1",
    language: document.documentElement.lang,
  });
  const controls = form.querySelector("fieldset");
  trigger.disabled = controls.disabled = true;
  note.textContent = "";
  try {
    const response = await fetch(target.url, { method: "POST", body, signal: target.signal });
    if (!response.ok) throw new Error();
    const state = await response.json();
    if (target !== current) return;
    Object.assign(current, state);
    syncRowWatch();
    render();
    expand(false);
    target.dialog?.close();
  } catch {
    if (target === current) note.textContent = t("notifyError");
  } finally {
    if (target === current) {
      trigger.disabled = controls.disabled = false;
      if (form.hidden && !target.dialog) trigger.focus();
    }
  }
}

form.addEventListener("submit", event => {
  event.preventDefault();
  void update(false);
});
remove.addEventListener("click", () => void update(true));
