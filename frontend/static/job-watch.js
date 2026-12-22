import { t } from "./i18n.js";
import { profile } from "./time-zone.js";
import { attachTooltip } from "./tooltip.js";

const trigger = document.querySelector("#job-watch-trigger");
const form = document.querySelector("#job-watch");
const inbox = form.elements.inbox;
const email = form.elements.email;
const save = form.querySelector("button[type=submit]");
const remove = form.querySelector("button[type=button]");
const note = form.querySelector("[role=status]");
const refreshTooltip = attachTooltip(trigger);
let current;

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
  current = undefined;
  trigger.disabled = form.querySelector("fieldset").disabled = false;
  trigger.hidden = true;
  expand(false);
}

export async function loadJobWatch(job, fields, signal) {
  if (!profile?.persistent || job.tasks || (job.owner && job.owner !== profile.user)) return;
  const submitted = fields.find(f => f.name === "submission_time")?.timestamp || job.submitted_at;
  if (!submitted || signal.aborted) return;
  const url = "/api/job-watches?" + new URLSearchParams({ id: job.id, submitted });
  try {
    const response = await fetch(url, { signal });
    if (!response.ok) return;
    const state = await response.json();
    if (signal.aborted) return;
    current = { url, signal, ...state };
    render();
    trigger.hidden = false;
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
    render();
    expand(false);
  } catch {
    if (target === current) note.textContent = t("notifyError");
  } finally {
    if (target === current) {
      trigger.disabled = controls.disabled = false;
      if (form.hidden) trigger.focus();
    }
  }
}

form.addEventListener("submit", event => {
  event.preventDefault();
  void update(false);
});
remove.addEventListener("click", () => void update(true));
