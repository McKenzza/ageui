import { t } from "./i18n.js";

const labels = {
  overview: "pdfOverview", diagnosis: "diagTitle", resources: "pdfResources",
  cpu: "pdfCpu", load: "pdfLoad", slots: "queueOverviewSlots", events: "eventsTab",
  accounting: "accounting", binding: "jobFieldBinding", command: "pdfCommand",
  table: "pdfTable", charts: "pdfCharts", stats: "reportAdvanced",
};
const sections = {
  execution: ["overview", "diagnosis", "resources", "cpu", "load", "slots", "events", "accounting", "binding", "command"],
  report: ["overview", "table", "charts", "stats"],
};
const presets = {
  Full: sections.execution.concat(sections.report).filter(key => key !== "command"),
  Brief: ["overview", "diagnosis"],
  Diagnostic: ["diagnosis", "cpu", "load", "events", "accounting"],
  Performance: ["overview", "resources", "cpu", "load", "slots", "charts", "stats"],
  Share: ["overview", "diagnosis", "resources", "cpu", "load", "slots", "charts", "stats"],
};

export function pdfDefaults(type) {
  return { sections: sections[type].filter(key => key !== "command"), privateMode: false };
}

export function choosePDF(type, signal, hasStats = true) {
  const available = sections[type].filter(key => key !== "stats" || hasStats);
  const storageKey = "ageui.pdf." + type;
  let saved;
  try { saved = JSON.parse(localStorage.getItem(storageKey)); } catch { /* Optional storage. */ }
  const dialog = document.createElement("dialog");
  dialog.className = "confirmation pdf-options";
  dialog.setAttribute("aria-labelledby", "pdf-title");
  const heading = document.createElement("h2");
  heading.id = "pdf-title";
  heading.textContent = t("reportCreate") + " · PDF";
  const select = document.createElement("select");
  select.setAttribute("aria-label", t("pdfTemplate"));
  for (const key of [...Object.keys(presets), "Custom"]) {
    if (type !== "execution" && key === "Diagnostic") continue;
    select.add(new Option(t("pdf" + key), key));
  }
  dialog.append(heading, select);
  function checkbox(key, label) {
    const row = document.createElement("label");
    const box = document.createElement("input");
    box.type = "checkbox";
    box.name = key;
    row.append(box, label);
    dialog.append(row);
    return box;
  }
  const boxes = available.map(key => checkbox(key, key === "accounting" ? "Accounting" : t(labels[key])));
  const privacy = checkbox("privacy", t("pdfPrivate"));
  const remember = checkbox("remember", t("pdfRemember"));
  remember.checked = !!saved;
  const actions = document.createElement("div");
  actions.className = "confirmation-actions";
  const cancel = document.createElement("button");
  const download = document.createElement("button");
  cancel.textContent = t("cancel");
  download.textContent = t("reportPDF");
  actions.append(cancel, download);
  dialog.append(actions);
  document.body.append(dialog);

  function sync() {
    for (const box of boxes) {
      box.disabled = privacy.checked && ["command", "binding", "events", "accounting", "table"].includes(box.name);
      if (box.disabled) box.checked = false;
    }
    download.disabled = !boxes.some(box => box.checked);
  }
  function apply(name) {
    select.value = name;
    const keys = presets[name] ?? saved?.sections ?? [];
    privacy.checked = name === "Share" || (name === "Custom" && saved?.privateMode === true);
    for (const box of boxes) box.checked = keys.includes(box.name);
    sync();
  }
  apply(Array.isArray(saved?.sections) && [...select.options].some(o => o.value === saved.template) ? saved.template : "Full");
  if (download.disabled) apply(saved?.privateMode ? "Share" : "Brief");
  select.onchange = () => {
    if (select.value !== "Custom") apply(select.value);
  };
  for (const box of [...boxes, privacy]) box.onchange = () => {
    select.value = "Custom";
    sync();
  };
  return new Promise(resolve => {
    let result;
    const close = () => dialog.close();
    cancel.onclick = close;
    download.onclick = () => {
      result = { template: select.value, sections: boxes.filter(b => b.checked).map(b => b.name), privateMode: privacy.checked };
      // Never restore permission to include the command or working directory.
      try {
        if (remember.checked) localStorage.setItem(storageKey, JSON.stringify({
          ...result, sections: result.sections.filter(key => key !== "command"),
        }));
        else localStorage.removeItem(storageKey);
      } catch { /* Storage can be disabled. */ }
      close();
    };
    dialog.onclose = () => {
      signal?.removeEventListener("abort", close);
      dialog.remove();
      resolve(result);
    };
    dialog.showModal();
    signal?.addEventListener("abort", close, { once: true });
  });
}
