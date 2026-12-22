import { t } from "./i18n.js";
import { attachTooltip } from "./tooltip.js";

const counter = document.querySelector("#api-traffic");
const sentLabel = counter.querySelector("[data-sent]");
const receivedLabel = counter.querySelector("[data-received]");
const refreshTooltip = attachTooltip(counter, { content: () => t("trafficHint") });
const units = ["byte", "kilobyte", "megabyte", "gigabyte", "terabyte"];
let sent = 0;
let received = 0;
let formats;

function size(bytes) {
  let index = 0;
  while (bytes >= 1000 && index < units.length - 1) {
    bytes /= 1000;
    index++;
  }
  return formats[index].format(bytes);
}

function render() {
  const up = size(sent);
  const down = size(received);
  sentLabel.textContent = "↑ " + up;
  receivedLabel.textContent = "↓ " + down;
  counter.setAttribute("aria-label", t("traffic", { up, down }));
  refreshTooltip();
}

function localize() {
  formats = units.map(unit => new Intl.NumberFormat(document.documentElement.lang, {
    style: "unit", unit, maximumFractionDigits: 1,
  }));
  render();
}

if (globalThis.PerformanceObserver?.supportedEntryTypes?.includes("resource")) {
  localize();
  counter.hidden = false;
  document.addEventListener("languagechange", localize);
  const observer = new PerformanceObserver(list => {
    let changed = false;
    for (const entry of list.getEntries()) {
      if (!entry.name.startsWith(location.origin + "/api/")) continue;
      const url = new URL(entry.name);
      // The serialized path and query are ASCII, including percent escapes.
      const upload = Number(entry.serverTiming?.find(metric => metric.name === "ageui-body")?.description);
      sent += url.pathname.length + url.search.length;
      if (Number.isSafeInteger(upload) && upload > 0) sent += upload;
      received += entry.encodedBodySize || 0;
      changed = true;
    }
    if (changed) render();
  });
  observer.observe({ type: "resource", buffered: true });
}
