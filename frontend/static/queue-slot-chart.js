import { t } from "./i18n.js";
import { renderUtilizationRing } from "./utilization-chart.js";

export function summarizeSlots(queues) {
  const reported = queues.filter(queue => queue.slots != null);
  const used = reported.reduce((sum, { slots }) => sum + slots.used_slots, 0);
  const total = reported.reduce((sum, { slots }) => sum + slots.total_slots, 0);
  return { used, total, reported: reported.length };
}

export function renderQueueSlotChart(overview, queues) {
  const { used, total, reported } = summarizeSlots(queues);
  const language = document.documentElement.lang;
  const number = new Intl.NumberFormat(language);
  overview.querySelector("#queue-overview-slot-count").textContent = reported
    ? t("queueOverviewSlotCount", { used: number.format(used), total: number.format(total) })
    : "—";

  const coverage = overview.querySelector("#queue-overview-slot-coverage");
  coverage.hidden = reported === queues.length;
  coverage.textContent = t("queueOverviewSlotCoverage", {
    known: number.format(reported),
    total: number.format(queues.length),
  });

  overview.hidden = false;
  renderUtilizationRing(overview.querySelector(".utilization-ring"), used, total);
}
