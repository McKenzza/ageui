import { readFilter, readSelection, saveFilter, saveSelection } from "./filter-state.js";
import { t } from "./i18n.js";
import { attachTooltip } from "./tooltip.js";

export function bindFilterReset(button, reset) {
  attachTooltip(button, { label: () => t("resetFilters") });
  button.addEventListener("click", () => {
    if (button.getAttribute("aria-disabled") === "false") reset();
  });
  return active => button.setAttribute("aria-disabled", String(!active));
}

export function bindFilterSearch(input, onChange) {
  const clear = input.parentElement.querySelector(".filter-search-clear");
  function sync() {
    clear.hidden = input.value === "";
    input.toggleAttribute("data-filter-active", input.value.trim() !== "");
  }

  function reset() {
    input.value = "";
    saveFilter(input.id, "");
    sync();
  }

  input.value = readFilter(input.id);
  sync();
  input.addEventListener("input", () => {
    saveFilter(input.id, input.value);
    sync();
    onChange();
  });
  clear.addEventListener("click", () => {
    input.focus();
    reset();
    onChange();
  });
  return reset;
}

export function updateFilterOptions(select, values, collator) {
  const selected = select.value;
  const options = new Set(values.filter(Boolean));
  if (selected) options.add(selected);
  const names = [...options].sort(collator.compare);
  const current = [...select.options].slice(1).map(option => option.value);
  if (names.length === current.length && names.every((name, i) => name === current[i])) return;
  select.replaceChildren(select.options[0], ...names.map(name => new Option(name, name)));
  select.value = selected;
}

export function createFilterPicker(picker, onChange, {
  allLabel = "allQueues",
  selectedLabel = "queueSelectedCount",
  numeric = false,
  storageName,
} = {}) {
  const summary = picker.querySelector("summary");
  const caption = summary.querySelector("span");
  const options = picker.querySelector(".queue-picker-options");
  const clear = picker.querySelector(".queue-picker-clear");
  const selected = readSelection(storageName);

  function selectionChanged() {
    saveSelection(storageName, selected);
    onChange();
  }

  options.addEventListener("change", ({ target }) => {
    if (target.checked) selected.add(target.value);
    else selected.delete(target.value);
    selectionChanged();
  });

  clear.addEventListener("click", () => {
    selected.clear();
    summary.focus();
    selectionChanged();
  });

  picker.addEventListener("keydown", event => {
    if (event.key !== "Escape" || !picker.open) return;
    event.preventDefault();
    picker.open = false;
    summary.focus();
  });

  document.addEventListener("click", event => {
    if (picker.open && !picker.contains(event.target)) picker.open = false;
  });

  return {
    selected,
    reset() {
      selected.clear();
      saveSelection(storageName, selected);
    },
    update(values) {
      const language = document.documentElement.lang;
      const available = new Set([...selected, ...values.filter(Boolean)]);
      picker.hidden = available.size === 0;
      if (picker.hidden) picker.open = false;
      clear.disabled = selected.size === 0;
      caption.textContent = selected.size
        ? t(selectedLabel, { count: new Intl.NumberFormat(language).format(selected.size) })
        : t(allLabel);

      const compare = new Intl.Collator(language, { numeric }).compare;
      const names = [...available].sort(compare);
      const inputs = [...options.querySelectorAll("input")];
      if (inputs.length === names.length && inputs.every((input, index) => input.value === names[index])) {
        for (const input of inputs) input.checked = selected.has(input.value);
        return;
      }

      options.replaceChildren(...names.map(name => {
        const label = document.createElement("label");
        const input = document.createElement("input");
        input.type = "checkbox";
        input.value = name;
        input.checked = selected.has(name);
        label.append(input, name);
        return label;
      }));
    },
  };
}
