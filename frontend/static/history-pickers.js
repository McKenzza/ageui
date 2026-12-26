import { allowed } from "./permissions.js";
import { createFilterPicker } from "./filter-picker.js";
import { shortNode } from "./host-name.js";
import { dayStart } from "./time-zone.js";
import { t } from "./i18n.js";

const labels = {
  owner: ["allOwners", "ownersSelectedCount"],
  queue: ["allQueues", "queueSelectedCount"],
  node: ["allNodes", "jobNodesSelectedCount"],
};

// Fetch once per range and scope, independently of the current list page.
export function historyPickers(form, range, changed) {
  const fields = {};
  const pickers = new Map();
  let options = {};
  let status = "";
  let key;
  let request;
  let expires = 0;

  function render() {
    for (const [name, { picker, message }] of pickers) {
      const values = options[name] ?? [];
      picker.update(values);
      message.textContent = status ? t(status) : values.length ? "" : t("searchEmpty");
      message.hidden = !message.textContent;
    }
  }

  async function load() {
    const { from, to } = range();
    const params = new URLSearchParams({ options: "1" });
    if (from) params.set("ended_from", dayStart(from));
    if (to) {
      const end = new Date(to);
      end.setDate(end.getDate() + 1);
      params.set("ended_before", dayStart(end));
    }
    if (pickers.has("owner") && !pickers.get("owner").field.hidden) params.set("scope", "all");
    const next = params.toString();
    if (key === next && (request || expires > Date.now())) return;
    request?.abort();
    if (key !== next) options = {};
    key = next;
    const controller = new AbortController();
    request = controller;
    status = "historyLoading";
    render();
    try {
      const response = await fetch("/api/jobs/history?" + next, {
        signal: AbortSignal.any([controller.signal, AbortSignal.timeout(20000)]),
      });
      if (!response.ok) throw new Error();
      const data = await response.json();
      if (request !== controller) return;
      options = data;
      expires = Date.now() + 60000;
      status = "";
    } catch {
      if (request !== controller) return;
      status = "historyError";
      expires = 0;
    } finally {
      if (request === controller) {
        request = undefined;
        render();
      }
    }
  }

  for (const field of form.querySelectorAll("[data-history-picker]")) {
    const name = field.dataset.historyPicker;
    const details = document.querySelector("#history-picker").content.firstElementChild.cloneNode(true);
    details.querySelector(".queue-picker-options").setAttribute("aria-labelledby", field.querySelector("span").id);
    details.querySelector(".queue-picker-clear").textContent = t("historyClearFilters");
    field.append(details);
    if (!allowed("history.read.own")) field.hidden = true;
    const [allLabel, selectedLabel] = labels[name];
    // Older saved sets used substring searches. Keep them until cleared or replaced.
    const previous = document.createElement("button");
    previous.type = "button";
    previous.className = "picker-previous";
    previous.hidden = true;
    details.before(previous);
    function legacy(value = "") {
      previous.value = value;
      previous.hidden = !value;
      previous.textContent = value ? "…" + value + "… ×" : "";
    }
    previous.addEventListener("click", () => {
      legacy();
      changed();
    });
    fields[name] = {
      read: () => [previous.value],
      write([value]) {
        picker.selected.clear();
        legacy(value);
        render();
      },
    };
    const picker = createFilterPicker(details, () => {
      legacy();
      render();
      changed();
    }, {
      allLabel, selectedLabel, numeric: true, searchable: true, keepVisible: true,
      optionLabel: name === "node" ? shortNode : undefined,
    });
    pickers.set(name, { picker, field, legacy, previous, message: field.querySelector('[role="status"]') });
    fields[name + "_is"] = {
      read: () => [...picker.selected].sort(),
      write(values) {
        picker.selected.clear();
        for (const value of values) if (value) picker.selected.add(value);
        render();
      },
    };
    details.addEventListener("toggle", () => { if (details.open) void load(); });
    // Searching inside the menu must not submit or invalidate the outer form.
    details.addEventListener("input", event => event.stopPropagation());
    details.addEventListener("keydown", event => {
      if (event.key === "Enter" && event.target.type === "search") event.preventDefault();
    });
  }

  form.addEventListener("formdata", ({ formData }) => {
    for (const [name, { field, picker, previous }] of pickers) {
      if (field.hidden) continue;
      if (previous.value) formData.append(name, previous.value);
      for (const value of picker.selected) formData.append(name + "_is", value);
    }
  });
  form.addEventListener("reset", () => {
    for (const { picker, legacy } of pickers.values()) {
      picker.reset();
      legacy();
    }
    render();
  });
  document.addEventListener("languagechange", render);
  render();
  return {
    fields,
    restore(values) {
      for (const [key, binding] of Object.entries(fields)) binding.write(values.getAll(key));
    },
  };
}
