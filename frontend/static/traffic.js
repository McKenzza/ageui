import { t } from "./i18n.js";
import { attachTooltip } from "./tooltip.js";

const counter = document.querySelector("#api-traffic");
const sentLabel = counter.querySelector("[data-sent]");
const receivedLabel = counter.querySelector("[data-received]");
const refreshTooltip = attachTooltip(counter, { content: () => t("trafficHint") });
const latency = document.querySelector("#api-latency");
const refreshLatency = attachTooltip(latency, { content: () => t("latencyHint") });
const units = ["byte", "kilobyte", "megabyte", "gigabyte", "terabyte"];
let sent = 0;
let received = 0;
let formats;
let milliseconds;
let lastResponse = -1;
let delay;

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
  if (delay !== undefined) {
    const value = milliseconds.format(delay);
    latency.hidden = false;
    latency.textContent = "↔ " + value;
    latency.setAttribute("aria-label", t("apiLatency", { value }));
    refreshLatency();
  }
}

function localize() {
  milliseconds = new Intl.NumberFormat(document.documentElement.lang, {
    style: "unit", unit: "millisecond", maximumFractionDigits: 0,
  });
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
      if (entry.responseStatus === 403 && url.pathname !== "/api/profile") {
        document.dispatchEvent(new Event("permissiondenied"));
      }
      // The serialized path and query are ASCII, including percent escapes.
      const upload = Number(entry.serverTiming?.find(metric => metric.name === "ageui-body")?.description);
      sent += url.pathname.length + url.search.length;
      if (Number.isSafeInteger(upload) && upload > 0) sent += upload;
      received += entry.encodedBodySize || 0;
      // Overlapping requests can finish in a different order than they started.
      if (entry.responseEnd >= lastResponse && entry.requestStart > 0 && entry.responseStart >= entry.requestStart) {
        lastResponse = entry.responseEnd;
        delay = entry.responseStart - entry.requestStart;
      }
      changed = true;
    }
    if (changed) render();
  });
  observer.observe({ type: "resource", buffered: true });
}
