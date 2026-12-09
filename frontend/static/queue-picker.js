import { t } from "./i18n.js";

export function createQueuePicker(picker, onChange) {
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
    for (const input of options.querySelectorAll("input:checked")) input.checked = false;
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
        ? t("queueSelectedCount", { count: new Intl.NumberFormat(language).format(selected.size) })
        : t("allQueues");

      const names = [...available].sort(new Intl.Collator(language).compare);
      const inputs = [...options.querySelectorAll("input")];
      if (inputs.length === names.length && inputs.every((input, index) => input.value === names[index])) return;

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
