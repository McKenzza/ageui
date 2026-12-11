import { complexLabel, knownComplex } from "./complex-help.js";
import { t } from "./i18n.js";
import { dismissTooltipWithin } from "./tooltip.js";

export function renderWaitingReasons(list, reasons = []) {
  const number = new Intl.NumberFormat(document.documentElement.lang);
  dismissTooltipWithin(list);
  list.replaceChildren(...reasons.map(({ key, count, environment, values }) => {
    const item = document.createElement("li");
    if (knownComplex(values?.resource)) {
      const marker = "\u0000";
      const [before, after] = t(key, { ...values, resource: marker }).split(marker);
      item.append(before, complexLabel(values.resource, values.resource), after ?? "");
    } else {
      item.textContent = t(key, values ?? { environment });
    }
    if (count) item.textContent += ` · ${t("jobWaitingQueueCount", { count: number.format(count) })}`;
    return item;
  }));
  list.hidden = reasons.length === 0;
}
