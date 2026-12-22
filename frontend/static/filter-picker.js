import { readFilter, readSelection, saveFilter, saveSelection } from "./filter-state.js";
import { t } from "./i18n.js";
import { attachTooltip } from "./tooltip.js";

export function bindFilterReset(button, reset) {
  attachTooltip(button, { label: () => t("resetFilters") });
  button.addEventListener("click", () => {
    if (button.getAttribute("aria-disabled") === "false") reset();
  });
  return active => {
    button.toggleAttribute("data-has-filters", active);
    syncResetButton(button);
  };
}

export function syncResetButton(button) {
  button.setAttribute("aria-disabled", String(!button.matches("[data-has-filters], [data-has-set]")));
}

export function bindFilterSearch(input, onChange) {
  const clear = input.parentElement.querySelector(".filter-search-clear");
  function sync() {
    clear.hidden = input.value === "";
    input.toggleAttribute("data-filter-active", input.value.trim() !== "");
  }

  function setSearch(value = "") {
    input.value = value;
    saveFilter(input.id, value);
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
    setSearch();
    onChange();
  });
  return setSearch;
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

function createOptionSearch(picker, options, searchThreshold) {
  const field = document.createElement("div");
  field.className = "filter-search";
  field.innerHTML = `<input type="search" autocomplete="off">
    <button type="button" class="filter-search-clear" hidden>
      <span class="semantic-icon icon-close" aria-hidden="true"></span>
    </button>`;
  const input = field.querySelector("input");
  const clear = field.querySelector("button");
  const status = document.createElement("div");
  status.className = "picker-count";
  status.setAttribute("role", "status");
  options.before(field);
  options.after(status);

  function filter() {
    const query = input.value.trim().toLowerCase();
    clear.hidden = !input.value;
    let matches = 0;
    for (const label of options.children) {
      label.hidden = !!query && !label.textContent.toLowerCase().includes(query);
      if (!label.hidden) matches++;
    }
    status.textContent = matches ? status.dataset.count : t("searchEmpty") + " · " + status.dataset.count;
  }

  function reset() {
    input.value = "";
    options.scrollTop = 0;
    filter();
  }

  input.addEventListener("input", () => {
    options.scrollTop = 0;
    filter();
  });
  clear.addEventListener("click", () => {
    reset();
    input.focus();
  });
  picker.addEventListener("toggle", () => {
    if (!picker.open) reset();
  });

  return {
    reset,
    update(count, total) {
      field.hidden = status.hidden = total <= searchThreshold;
      options.classList.toggle("picker-searchable", !field.hidden);
      if (field.hidden) input.value = "";
      input.placeholder = t("pickerSearch");
      input.setAttribute("aria-label", input.placeholder);
      clear.setAttribute("aria-label", t("clearSearch"));
      status.dataset.count = t("pickerCount", { count, total });
      filter();
    },
  };
}

export function createFilterPicker(picker, onChange, {
  searchable = false,
  searchThreshold = 10,
  keepVisible = false,
  allLabel = "allQueues",
  selectedLabel = "queueSelectedCount",
  numeric = false,
  storageName,
  optionLabel = name => name,
  optionGroup = () => "",
  defaults = [],
} = {}) {
  const summary = picker.querySelector("summary");
  const caption = summary.querySelector("span");
  const options = picker.querySelector(".queue-picker-options");
  const clear = picker.querySelector(".queue-picker-clear");
  let search;
  function updateSearch(total) {
    if (searchable && total > searchThreshold) search ??= createOptionSearch(picker, options, searchThreshold);
    search?.update(selected.size, total);
  }
  const selected = storageName ? readSelection(storageName) : new Set();
  if (!selected.size) defaults.forEach(name => selected.add(name));
  selected.delete("");

  function selectionChanged() {
    if (storageName) saveSelection(storageName, selected.size || !defaults.length ? selected : [""]);
    onChange();
  }

  options.addEventListener("change", ({ target }) => {
    if (target.checked) selected.add(target.value);
    else selected.delete(target.value);
    selectionChanged();
  });

  clear.addEventListener("click", () => {
    search?.reset();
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
      search?.reset();
      selected.clear();
      defaults.forEach(name => selected.add(name));
      if (storageName) saveSelection(storageName, []);
    },
    update(values) {
      const language = document.documentElement.lang;
      const available = new Set([...values.filter(Boolean), ...selected]);
      picker.hidden = !keepVisible && available.size === 0;
      if (picker.hidden) picker.open = false;
      clear.disabled = selected.size === 0;
      caption.textContent = selected.size
        ? t(selectedLabel, { count: new Intl.NumberFormat(language).format(selected.size) })
        : t(allLabel);

      const compare = new Intl.Collator(language, { numeric }).compare;
      const groups = new Map();
      for (const name of available) {
        const group = optionGroup(name);
        if (!groups.has(group)) groups.set(group, []);
        groups.get(group).push(name);
      }
      for (const names of groups.values()) names.sort(compare);
      const names = [...groups.values()].flat();
      const inputs = [...options.querySelectorAll("input")];
      if (inputs.length === names.length && inputs.every((input, index) => input.value === names[index])) {
        for (const legend of options.querySelectorAll("legend")) {
          const label = t(legend.dataset.i18n);
          if (legend.textContent !== label) legend.textContent = label;
        }
        for (const input of inputs) {
          input.checked = selected.has(input.value);
          const text = optionLabel(input.value);
          if (input.nextSibling.textContent !== text) input.nextSibling.textContent = text;
        }
        updateSearch(names.length);
        return;
      }

      const contents = document.createDocumentFragment();
      for (const [group, names] of groups) {
        let container = contents;
        if (group) {
          container = document.createElement("fieldset");
          const legend = document.createElement("legend");
          legend.dataset.i18n = group;
          legend.textContent = t(group);
          container.append(legend);
          contents.append(container);
        }
        for (const name of names) {
          const label = document.createElement("label");
          const input = document.createElement("input");
          input.type = "checkbox";
          input.value = name;
          input.checked = selected.has(name);
          label.append(input, document.createTextNode(optionLabel(name)));
          container.append(label);
        }
      }
      options.replaceChildren(contents);
      updateSearch(names.length);
    },
  };
}
