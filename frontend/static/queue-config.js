import { setQueueEditor } from "./queue-edit.js";
import { t } from "./i18n.js";
import { can } from "./permissions.js";
import { profile } from "./time-zone.js";

const panel = document.querySelector("#queue-config");
const search = panel.querySelector('[type="search"]');
const overrides = panel.querySelector('[type="checkbox"]');
const refresh = panel.querySelector("button");
const status = panel.querySelector('[role="status"]');
const list = panel.querySelector("dl");
let queue, request, settings, message;

export function resetQueueConfig(name) {
  setQueueEditor();
  request?.abort();
  request = settings = message = undefined;
  queue = name;
  panel.open = false;
  panel.hidden = !(name && profile?.queueConfig && can("admin.open") && can("queues.read") && can("nodes.read"));
  search.value = "";
  overrides.checked = refresh.disabled = false;
  render();
}

// Only split a complete override suffix. Leave other bracketed text intact.
function splitValue(raw) {
  const start = raw.indexOf("[");
  if (start < 0 || (start && !raw.slice(0, start).trimEnd().endsWith(","))) return null;
  const suffix = raw.slice(start);
  const pattern = /\[(@?[\w.-]+)\s*=([^\[\]]*)\]/g;
  const matches = [...suffix.matchAll(pattern)];
  if (!matches.length || suffix.replace(pattern, "").replace(/[\s,]/g, "")) return null;
  const rows = matches.map(([, target, value]) => [target, value.trim()]);
  const base = raw.slice(0, start).trimEnd().slice(0, -1).trim();
  if (base) rows.unshift([t("queueConfigDefault"), base]);
  return rows;
}

function render() {
  const filter = search.value.trim().toLowerCase();
  const fragment = document.createDocumentFragment();
  for (const { name, value } of settings || []) {
    if (filter && !(name + " " + value).toLowerCase().includes(filter)) continue;
    const rows = splitValue(value);
    if (overrides.checked && !rows) continue;
    const term = document.createElement("dt");
    term.textContent = name;
    const description = document.createElement("dd");
    if (rows) {
      for (const [target, setting] of rows) {
        const row = document.createElement("div");
        const scope = document.createElement("strong");
        scope.textContent = target;
        row.append(scope, " · ", setting);
        description.append(row);
      }
    } else description.textContent = value;
    fragment.append(term, description);
  }
  list.replaceChildren(fragment);
  status.textContent = message ? t(message) : settings && !list.childElementCount ? t("searchEmpty") : "";
  status.hidden = !status.textContent;
}

async function load(saved = false) {
  if (!queue || panel.hidden || !panel.open) return;
  request?.abort();
  setQueueEditor();
  const controller = request = new AbortController();
  settings = undefined;
  message = "catalogLoading";
  refresh.disabled = true;
  render();
  try {
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(22000)]);
    const response = await fetch("/api/queues/config?" + new URLSearchParams({ queue }), { signal });
    if (controller.signal.aborted) return;
    if (response.status === 401) return location.replace("/login");
    if (response.status === 403) message = "accessDenied";
    else {
      if (!response.ok) throw new Error();
      const data = await response.json();
      if (controller.signal.aborted) return;
      if (data.queue !== queue || !Array.isArray(data.settings) || !data.settings.length ||
          data.settings.some(row => typeof row.name !== "string" || typeof row.value !== "string")) throw new Error();
      settings = data.settings;
      message = saved === true ? "queueEditSaved" : undefined;
      setQueueEditor(data, () => load(true));
    }
  } catch {
    if (controller.signal.aborted) return;
    message = "queueConfigFailed";
  }
  refresh.disabled = false;
  render();
}

panel.ontoggle = () => {
  if (panel.open) void load();
  else { request?.abort(); setQueueEditor(); }
};
refresh.onclick = () => load();
search.oninput = overrides.onchange = render;
document.addEventListener("languagechange", render);
document.addEventListener("permissionschange", () => resetQueueConfig(queue));
