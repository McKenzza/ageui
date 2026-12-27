import { updateBatch } from "./node-batch.js";
import { attachTooltip } from "./tooltip.js";
import { readFilter, readSelection, saveFilter, saveSelection } from "./filter-state.js";
import { shortNode } from "./host-name.js";
import { t } from "./i18n.js";

export function createNodeSelection(search, resetSearch, render) {
  const selected = readSelection("selected-nodes");
  const menu = document.querySelector("#node-name-menu");
  const trigger = document.querySelector("#node-name-toggle");
  const options = menu.querySelector(".queue-picker-options");
  const all = document.querySelector("#node-select-all");
  const bar = document.querySelector("#node-selection");
  const chips = document.querySelector("#node-chips");
  const only = document.querySelector("#node-only-selected");
  const clearButtons = document.querySelectorAll("[data-clear-nodes]");
  only.checked = selected.size > 0 && readFilter(only.id) === "1";
  let anchor;
  let candidates = [];
  let visible = [];
  let active = [];

  function showMenu(open) {
    menu.hidden = !open;
    trigger.setAttribute("aria-expanded", String(open));
    if (open) updateOptions();
  }

  function updateOptions() {
    if (menu.hidden) return;
    const names = candidates.map(node => node.name);
    if (options.childElementCount !== names.length ||
        names.some((name, i) => options.children[i].firstChild.value !== name)) {
      options.replaceChildren(...names.map(name => {
        const label = document.createElement("label");
        const check = document.createElement("input");
        check.type = "checkbox";
        check.value = name;
        label.append(check, shortNode(name));
        return label;
      }));
      options.scrollTop = 0;
    }
    for (const label of options.children) label.firstChild.checked = selected.has(label.firstChild.value);
    all.disabled = !names.length || names.every(name => selected.has(name));
    menu.querySelector("p").hidden = !!names.length;
  }

  function reset() {
    selected.clear();
    anchor = undefined;
    only.checked = false;
    saveFilter(only.id, "");
    saveSelection("selected-nodes", []);
  }

  function changed() {
    if (!selected.size) reset();
    else saveSelection("selected-nodes", selected);
    render();
  }

  function toggle(name, shift, focusClass, groupKey) {
    const order = focusClass ? visible : candidates;
    const indexOf = (host, key) => {
      const match = order.findIndex(node => node.name === host && node.groupKey === key);
      return match >= 0 ? match : order.findIndex(node => node.name === host);
    };
    const start = shift && anchor ? indexOf(anchor.name, anchor.groupKey) : -1;
    const end = start >= 0 ? indexOf(name, groupKey) : -1;
    if (shift && start >= 0 && end >= 0 && start !== end) {
      for (const node of order.slice(Math.min(start, end), Math.max(start, end) + 1)) selected.add(node.name);
    } else {
      if (!selected.delete(name)) selected.add(name);
      anchor = { name, groupKey };
    }
    changed();
    if (focusClass) {
      const group = groupKey ? `[data-group-key="${CSS.escape(groupKey)}"]` : "";
      const button = document.querySelector(`.node-card-trigger[data-node-name="${CSS.escape(name)}"]${group}`);
      (button?.closest(".node-card").querySelector("." + focusClass) ?? search).focus({ preventScroll: true });
    }
  }

  trigger.addEventListener("click", () => showMenu(menu.hidden));
  search.addEventListener("click", () => showMenu(true));
  search.addEventListener("input", () => showMenu(true));
  search.parentElement.addEventListener("keydown", event => {
    if (event.key === "Escape" && !menu.hidden) {
      event.preventDefault();
      showMenu(false);
      search.focus();
    } else if (event.target === search && event.key === "ArrowDown") {
      event.preventDefault();
      showMenu(true);
      options.querySelector("input")?.focus();
    } else if (event.target === search && event.key === "Enter" && search.value.includes(",")) {
      event.preventDefault();
      all.click();
      showMenu(false);
    }
  });
  document.addEventListener("click", event => {
    if (!event.composedPath().includes(search.parentElement)) showMenu(false);
  });
  options.addEventListener("click", event => {
    if (event.target.matches("input")) toggle(event.target.value, event.shiftKey);
  });
  all.addEventListener("click", () => {
    for (const node of candidates) selected.add(node.name);
    changed();
  });
  for (const button of clearButtons) button.addEventListener("click", () => {
    reset();
    render();
  });
  only.addEventListener("change", () => {
    if (only.checked) resetSearch();
    saveFilter(only.id, only.checked ? "1" : "");
    render();
  });
  document.querySelector("#node-events").addEventListener("click", () => {
    document.dispatchEvent(new CustomEvent("nodeevents", { detail: active.map(node => node.name) }));
    document.querySelector('[aria-controls="events-view"]').click();
  });

  function update(matches, cards) {
    candidates = matches;
    visible = cards;
    active = matches.filter(node => selected.has(node.name));
    updateBatch(active);
    updateOptions();
    for (const button of clearButtons) button.disabled = !selected.size;
    bar.hidden = !selected.size;
    if (bar.hidden) return active;
    const count = active.length === selected.size ? selected.size : active.length + "/" + selected.size;
    document.querySelector("#node-selection-count").textContent = t("nodesSelected", { count });
    for (const button of bar.querySelectorAll("[data-compare], #node-events")) button.disabled = !active.length;
    const queues = active.flatMap(node => node.queues);
    const sum = field => queues.length && active.every(node => node.queues.length) && queues.every(q => q[field] != null)
      ? queues.reduce((n, q) => n + q[field], 0) : "—";
    document.querySelector("#node-selected-slots").textContent =
      t("slots") + " · " + sum("used_slots") + " / " + sum("total_slots");
    chips.replaceChildren(...Array.from(selected, name => {
      const button = document.createElement("button");
      button.type = "button";
      attachTooltip(button, { label: name });
      button.textContent = shortNode(name) + " ×";
      button.addEventListener("click", () => toggle(name));
      return button;
    }));
    return active;
  }
  function selectGroup(nodes) {
    const remove = nodes.every(node => selected.has(node.name));
    for (const node of nodes) {
      if (remove) selected.delete(node.name);
      else selected.add(node.name);
    }
    changed();
  }
  return { selected, reset, toggle, update, selectGroup, only: () => only.checked };
}
