import { t } from "./i18n.js";

export function createFilterPicker(picker, onChange, {
  allLabel = "allQueues",
  selectedLabel = "queueSelectedCount",
  optionLabel = value => value,
  numeric = false,
} = {}) {
  const summary = picker.querySelector("summary");
  const caption = summary.querySelector("span");
  const options = picker.querySelector(".queue-picker-options");
  const clear = picker.querySelector(".queue-picker-clear");
  const selected = new Set();

  options.addEventListener("change", ({ target }) => {
    if (target.checked) selected.add(target.value);
    else selected.delete(target.value);
    onChange();
  });

  clear.addEventListener("click", () => {
    selected.clear();
    summary.focus();
    onChange();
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
    update(values) {
      const language = document.documentElement.lang;
      const available = new Set(values.filter(Boolean));
      for (const name of selected) {
        if (!available.has(name)) selected.delete(name);
      }
      picker.hidden = available.size === 0;
      if (picker.hidden) picker.open = false;
      clear.disabled = selected.size === 0;
      caption.textContent = selected.size
        ? t(selectedLabel, { count: new Intl.NumberFormat(language).format(selected.size) })
        : t(allLabel);

      const compare = new Intl.Collator(language, { numeric }).compare;
      const choices = [...available].map(value => ({ value, label: optionLabel(value) }));
      choices.sort((a, b) => compare(a.label, b.label));
      const rows = [...options.children];
      if (rows.length === choices.length && rows.every((row, index) => row.firstElementChild.value === choices[index].value)) {
        rows.forEach((row, index) => {
          row.firstElementChild.checked = selected.has(choices[index].value);
          row.lastElementChild.textContent = choices[index].label;
        });
        return;
      }

      options.replaceChildren(...choices.map(choice => {
        const label = document.createElement("label");
        const input = document.createElement("input");
        input.type = "checkbox";
        input.value = choice.value;
        input.checked = selected.has(choice.value);
        const title = document.createElement("span");
        title.textContent = choice.label;
        label.append(input, title);
        return label;
      }));
    },
  };
}
