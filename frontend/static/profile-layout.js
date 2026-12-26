import { allowed, canView, canShowBlock } from "./permissions.js";
import { profile } from "./time-zone.js";
import { t } from "./i18n.js";

const blocks = {
  summary: "overviewMetrics", load: "clusterLoad", jobs: "jobsHeading",
  queues: "overviewQueueLoad", problems: "activeProblems", recent: "recentEvents",
};
const tabs = [...document.querySelectorAll(".cluster-nav button[aria-pressed]")];
export function tabKey(tab) {
  return tab.getAttribute("aria-controls").replace(/-view$/, "").replace(/^my-jobs$/, "jobs");
}
const options = {
  overview: blocks,
  mobile: Object.fromEntries(tabs.map(tab => [tabKey(tab), tab.querySelector("[data-i18n]").dataset.i18n])),
};
const defaults = { overview: Object.keys(blocks), mobile: ["overview", "jobs", "queues", "nodes"] };
const key = profile && "ageui.layout." + JSON.stringify([profile.cluster, profile.user]);
const form = document.querySelector("#profile-layout");
const error = form.querySelector('[role="alert"]');
const submit = form.querySelector('[type="submit"]');
const reset = form.querySelector('[type="button"]');
let current = defaults;

function valid(layout) {
  return Object.entries(options).every(([group, choices]) => {
    const values = layout?.[group];
    return Array.isArray(values) && values.length && (group !== "mobile" || values.length <= 4) &&
      values.every(value => typeof value === "string" && Object.hasOwn(choices, value)) &&
      new Set(values).size === values.length;
  });
}

function apply(layout) {
  current = layout;
  const visible = layout.overview.filter(canShowBlock);
  for (const block of document.querySelectorAll("#overview-view [data-block]")) {
    block.hidden = !canShowBlock(block.dataset.block) || (visible.length > 0 && !visible.includes(block.dataset.block));
  }
  for (const card of document.querySelectorAll("[data-summary]")) {
    card.hidden = !canView(card.dataset.summary === "slots" ? "queues" : "nodes");
  }
  for (const kind of ["nodes", "queues"]) document.querySelector("#overview-" + kind + "-status").hidden = !canView(kind);
  const more = document.querySelector("#mobile-more");
  more.querySelectorAll('[data-target$="-view"]').forEach(item => item.remove());
  for (const tab of tabs) {
    tab.hidden = tab.disabled = !canView(tabKey(tab));
    if (tab.hidden) continue;
    const secondary = !layout.mobile.includes(tabKey(tab));
    tab.classList.toggle("secondary-tab", secondary);
    if (!secondary) continue;
    const item = document.createElement("button");
    item.type = "button";
    item.className = "settings-option";
    item.dataset.target = tab.getAttribute("aria-controls");
    if (tab.getAttribute("aria-pressed") === "true") item.setAttribute("aria-current", "page");
    item.append(...[...tab.children].map(child => child.cloneNode(true)));
    more.querySelector("hr").before(item);
  }
}

try {
  const saved = profile?.persistent ? profile.layout : profile && JSON.parse(localStorage.getItem(key));
  if (valid(saved)) current = saved;
} catch {
  // Keep the default layout if browser storage is unavailable.
}
apply(current);
for (const button of document.querySelectorAll(".details-events, #node-events")) button.hidden = !canView("events");
if (!allowed("metrics.read")) {
  for (const button of document.querySelectorAll("[data-utilization-history], [data-compare]")) {
    button.hidden = true;
  }
}


for (const [group, choices] of Object.entries(options)) {
  const fieldset = form.querySelector('fieldset[name="' + group + '"]');
  for (const [value, message] of Object.entries(choices)) {
    if (!(group === "mobile" ? canView(value) : canShowBlock(value))) continue;
    const label = document.createElement("label");
    const input = document.createElement("input");
    input.type = "checkbox";
    input.name = group;
    input.value = value;
    const text = document.createElement("span");
    text.dataset.i18n = message;
    text.textContent = t(message);
    label.append(input, text);
    fieldset.append(label);
  }
}

function selection() {
  const layout = { overview: [], mobile: [] };
  for (const input of form.querySelectorAll("input:checked")) layout[input.name].push(input.value);
  // Preserve preferences for a section with no editable options.
  for (const group of Object.keys(layout)) {
    if (!form.querySelector('input[name="' + group + '"]')) layout[group] = current[group];
  }
  return layout;
}

function updateLimits() {
  for (const fieldset of form.querySelectorAll("fieldset")) {
    const count = fieldset.querySelectorAll(":checked").length;
    for (const input of fieldset.querySelectorAll("input")) {
      input.disabled = input.checked ? count === 1 : fieldset.name === "mobile" && count >= 4;
    }
  }
}

export function prepareLayout(layout = current) {
  error.hidden = true;
  for (const input of form.querySelectorAll("input")) input.checked = layout[input.name].includes(input.value);
  for (const fieldset of form.querySelectorAll("fieldset")) {
    if (!fieldset.querySelector(":checked")) {
      const first = fieldset.querySelector("input");
      if (first) first.checked = true;
    }
  }
  updateLimits();
}

export function setupLayout(done) {
  document.querySelector('[data-open-panel="layout"]').disabled = !profile;
  reset.onclick = () => prepareLayout(defaults);
  form.onchange = updateLimits;
  form.onsubmit = async event => {
    event.preventDefault();
    if (submit.disabled || !profile) return;
    const layout = selection();
    if (!valid(layout)) return;
    error.hidden = true;
    form.inert = submit.disabled = true;
    try {
      const data = JSON.stringify(layout);
      if (profile.persistent) {
        const response = await fetch("/api/profile", {
          method: "POST", body: new URLSearchParams({ user: profile.user, layout: data }),
          signal: AbortSignal.timeout(5000),
        });
        if (!response.ok) throw new Error("Profile update failed");
      } else {
        localStorage.setItem(key, data);
      }
      const changed = current.overview.join() !== layout.overview.join();
      apply(layout);
      if (changed) document.dispatchEvent(new Event("overviewlayoutchange"));
      done();
    } catch {
      error.hidden = false;
    } finally {
      form.inert = submit.disabled = false;
    }
  };
}
