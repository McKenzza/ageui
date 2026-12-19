import { attachTooltip } from "./tooltip.js";
import { syncResetButton } from "./filter-picker.js";
import { profile } from "./time-zone.js";
import { readFilter, saveFilter, saveSelection } from "./filter-state.js";
import { t } from "./i18n.js";

export function selection(key, selected, empty = []) {
  return {
    read: () => [...selected].sort(),
    write(values) {
      selected.clear();
      for (const value of values) selected.add(value);
      saveSelection(key, selected.size ? selected : empty);
    },
  };
}

export function field(input, persist = false) {
  const check = input.type === "checkbox";
  return {
    read: () => [check ? (input.checked ? "1" : "") : input.value],
    write([value = ""]) {
      if (check) input.checked = value === "1";
      else {
        input.value = value;
        if (input instanceof HTMLSelectElement && input.selectedIndex < 0) input.selectedIndex = 0;
      }
      if (persist) saveFilter(input.id, check ? (input.checked ? "1" : "") : input.value);
    },
  };
}

export function formFields(form) {
  return Object.fromEntries([...form.elements].filter(el => el.name).map(el => [el.name, field(el)]));
}

function button(label, action, text = label) {
  const control = document.createElement("button");
  control.type = "button";
  control.textContent = text;
  control.setAttribute("aria-label", label);
  if (text !== label) attachTooltip(control);
  control.addEventListener("click", action);
  return control;
}

const collections = new Map();

export function savedFilters() {
  return [...collections.values()].flatMap(list => list());
}

export function mountFilterSets(scope, anchor, fields, refresh = () => {}, reset) {
  const key = "ageui.filterSets." + JSON.stringify([profile?.cluster, profile?.user, scope]);
  const empty = { revision: 0, items: [] };
  const local = () => JSON.parse(localStorage.getItem(key)) ?? empty;
  let collection = empty;
  let available = Boolean(profile && (!profile.persistent || profile.filterSets));
  try {
    if (available) collection = profile.persistent ? profile.filterSets[scope] ?? empty : local();
    if (!collection.items.every(item => typeof item.name === "string" && item.values)) throw new Error();
  } catch {
    collection = empty;
    available = false;
  }
  const menu = document.createElement("div");
  menu.className = "filter-sets";
  menu.id = scope + "-filter-sets";
  menu.popover = "auto";
  const trigger = document.createElement("button");
  trigger.className = "icon-button filter-apply filter-bookmark";
  trigger.type = "button";
  attachTooltip(trigger);
  trigger.popoverTargetElement = menu;
  trigger.setAttribute("aria-controls", menu.id);
  const icon = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  icon.setAttribute("viewBox", "0 0 24 24");
  const path = document.createElementNS(icon.namespaceURI, "path");
  path.setAttribute("d", "M5 3H19V21L12 16L5 21Z");
  icon.append(path);
  icon.setAttribute("aria-hidden", "true");
  trigger.append(icon);
  const actions = document.createElement("div");
  actions.className = "filter-set-actions mobile-filter-wide";
  if (reset) {
    anchor.append(actions);
    actions.append(trigger, button(t("resetFilters"), reset, ""));
    const clear = actions.lastChild;
    clear.className = "icon-button filter-reset";
    const eraser = document.createElement("span");
    eraser.className = "semantic-icon icon-eraser";
    eraser.setAttribute("aria-hidden", "true");
    clear.append(eraser);
    document.addEventListener("languagechange", () => {
      clear.setAttribute("aria-label", t("resetFilters"));
    });
  } else {
    anchor.before(actions);
    actions.append(trigger, anchor);
  }
  document.body.append(menu);
  const panel = actions.closest(".cluster-view");
  const entries = Object.entries(fields);
  const snapshot = () => Object.fromEntries(entries.map(([name, binding]) => [name, binding.read()]));
  const clearButton = reset ? actions.lastChild : anchor;
  const boundReset = clearButton.hasAttribute("aria-disabled");
  let cleared = readFilter(key) === "reset";
  let last;
  function active() {
    if (cleared) return;
    const current = snapshot();
    const matches = item => entries.every(([name]) => {
      const values = item.values[name];
      return values?.length === current[name].length && current[name].every((v, i) => v === values[i]);
    });
    return collection.items.find(item => item.name === last && matches(item)) ?? collection.items.find(matches);
  }
  function sync() {
    const item = collection.items.length ? active() : undefined;
    trigger.toggleAttribute("data-filter-active", !!item);
    if (boundReset) {
      clearButton.toggleAttribute("data-has-set", !!item);
      syncResetButton(clearButton);
    }
    trigger.setAttribute("aria-label", t("savedFilters") + (item ? " · " + item.name : ""));
  }
  function markApplied() {
    cleared = false;
    saveFilter(key, "1");
  }
  clearButton.addEventListener("click", () => {
    if (clearButton.getAttribute("aria-disabled") === "true") return;
    fields.sort?.write(["name"]);
    fields.order?.write(["asc"]);
    // A reset may still match an empty or display-only set. Keep it deselected.
    cleared = true;
    last = undefined;
    saveFilter(key, "reset");
    queueMicrotask(sync);
  }, true);
  function apply(item) {
    markApplied();
    for (const [name, binding] of entries) {
      if (Array.isArray(item.values[name])) binding.write(item.values[name]);
    }
    last = item.name;
    refresh();
    sync();
  }
  // Resolve the live collection on each search, including changes made since login.
  collections.set(scope, () => collection.items.map(item => ({
    name: item.name, scope, isDefault: item.default,
    activate() {
      apply(item);
      const tab = document.querySelector(`.cluster-nav [aria-controls="${panel.id}"]`);
      tab.click();
      if (scope === "history") document.querySelector("#show-job-history").click();
      if (scope === "jobs") document.querySelector("#show-active-jobs").click();
      trigger.focus();
    },
  })));
  let busy = false;
  function error(key) {
    menu.querySelector('[role="alert"]').textContent = t(key);
  }
  async function save(items, savedSnapshot = false) {
    if (busy) return;
    const data = JSON.stringify(items);
    const encoder = new TextEncoder();
    if (items.length > 30 || encoder.encode(data).length > 32768 ||
        items.some(item => Object.values(item.values).some(values =>
          values.length > 2048 || values.some(value => encoder.encode(value).length > 1024)))) {
      return error("filterLimit");
    }
    busy = true;
    menu.setAttribute("aria-busy", "true");
    const next = { revision: collection.revision + 1, items };
    try {
      if (profile.persistent) {
        const response = await fetch("/api/profile", {
          method: "POST", signal: AbortSignal.timeout(5000),
          body: new URLSearchParams({ user: profile.user, scope, revision: collection.revision, filters: data }),
        });
        if (response.status === 409) return error("filterConflict");
        if (!response.ok) throw new Error();
      } else {
        if (local().revision !== collection.revision) return error("filterConflict");
        localStorage.setItem(key, JSON.stringify(next));
      }
      if (savedSnapshot) markApplied();
      collection = next;
      sync();
      render();
    } catch {
      error("filterFailed");
    } finally {
      busy = false;
      menu.removeAttribute("aria-busy");
    }
  }

  function render(edit, index = -1) {
    const items = collection.items;
    const item = items[index];
    const title = document.createElement("strong");
    title.textContent = t(edit || "savedFilters");
    const alert = document.createElement("div");
    alert.setAttribute("role", "alert");
    menu.replaceChildren(title, alert);
    if (!available) return error("filterFailed");
    if (edit === "filterManage") {
      title.textContent = item.name;
      for (const action of ["filterRename", "filterUpdate", "filterDelete"]) {
        menu.append(button(t(action), () => render(action, index)));
      }
      menu.append(button(t("cancel"), () => render()));
      return;
    }
    if (edit) {
      const input = document.createElement("input");
      input.placeholder = t("filterName");
      input.setAttribute("aria-label", input.placeholder);
      input.maxLength = 64;
      input.value = item?.name ?? "";
      const submit = () => {
        if (edit === "filterDelete") return save(items.filter(entry => entry !== item));
        if (edit === "filterUpdate") return save(items.map(entry => entry === item ? { ...item, values: snapshot() } : entry), true);
        const name = input.value.trim();
        if (!name || items.some(entry => entry !== item && entry.name.toLowerCase() === name.toLowerCase())) {
          error("filterDuplicate");
          return;
        }
        const next = item ? items.map(entry => entry === item ? { ...entry, name } : entry)
          : [...items, { name, values: snapshot() }];
        save(next, !item);
      };
      if (edit === "filterAdd" || edit === "filterRename") {
        input.addEventListener("keydown", event => {
          if (event.key === "Enter" && !event.isComposing) submit();
        });
        menu.append(input);
        input.focus();
        input.select();
      } else {
        const name = document.createElement("div");
        name.textContent = item.name;
        menu.append(name);
      }
      menu.append(button(t(edit), submit), button(t("cancel"), () => render()));
      return;
    }
    const current = active();
    items.forEach((entry, i) => {
      const row = document.createElement("div");
      row.className = "filter-set-row";
      const star = button(t(entry.default ? "filterUnset" : "filterDefault"), () =>
        save(items.map(other => ({ ...other, default: other === entry && !entry.default }))), entry.default ? "★" : "☆");
      star.setAttribute("aria-pressed", String(!!entry.default));
      const use = button(entry.name, () => {
        if (entry === active()) clearButton.click();
        else apply(entry);
        menu.hidePopover();
        trigger.focus();
      });
      use.setAttribute("aria-pressed", String(entry === current));
      if (entry === current) {
        use.setAttribute("aria-label", t("resetFilters") + " · " + entry.name);
        attachTooltip(use);
      }
      const more = button(t("filterManage") + " · " + entry.name, () => render("filterManage", i), "⋮");
      row.append(star, use, more);
      menu.append(row);
    });
    menu.append(button(t("filterAdd"), () => render("filterAdd"), "+ " + t("filterAdd")));
  }

  function position() {
    if (!menu.matches(":popover-open")) return;
    const rect = trigger.getBoundingClientRect();
    menu.style.left = Math.max(8, Math.min(innerWidth - menu.offsetWidth - 8, rect.right - menu.offsetWidth)) + "px";
    menu.style.top = Math.max(8, Math.min(innerHeight - menu.offsetHeight - 8, rect.bottom + 5)) + "px";
  }
  menu.addEventListener("beforetoggle", event => {
    if (event.newState === "open" && !busy) render();
  });
  menu.addEventListener("toggle", () => {
    position();
    menu.querySelector("input")?.focus();
  });
  new ResizeObserver(position).observe(menu);
  window.addEventListener("resize", position);
  for (const event of ["click", "input", "change", "reset"]) {
    panel.addEventListener(event, () => queueMicrotask(sync), true);
  }
  document.addEventListener("languagechange", sync);
  // Preserve session filters, including an explicit reset, across reloads.
  const restoresSession = scope !== "reports" && scope !== "events";
  if (available && !cleared && (!restoresSession || !readFilter(key))) {
    const initial = collection.items.find(item => item.default);
    if (initial) apply(initial);
    if (restoresSession) saveFilter(key, "1");
  }
  new MutationObserver(sync).observe(panel, { attributes: true, attributeFilter: ["hidden"] });
  sync();
}
