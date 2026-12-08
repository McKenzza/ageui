import "./vendor/chart.js/chart.umd.min.js";
import { t } from "./i18n.js";
import { usageLevel } from "./usage-meter.js";

let chart;

function slotColors(ring) {
  const style = getComputedStyle(ring);
  return [style.getPropertyValue("--usage-fill").trim(), style.getPropertyValue("--usage-track").trim()];
}

document.addEventListener("themechange", () => {
  if (!chart) return;
  chart.data.datasets[0].backgroundColor = slotColors(chart.canvas.parentElement);
  chart.update();
});

export function renderQueueSlotChart(overview, queues) {
  const reported = queues.filter(queue => queue.slots != null);
  const used = reported.reduce((sum, { slots }) => sum + slots.used_slots, 0);
  const total = reported.reduce((sum, { slots }) => sum + slots.total_slots, 0);
  const ratio = used / (total || 1);
  const language = document.documentElement.lang;
  const number = new Intl.NumberFormat(language);
  const percent = new Intl.NumberFormat(language, { style: "percent", maximumFractionDigits: 1 });
  overview.querySelector("#queue-overview-slot-percent").textContent = total > 0 ? percent.format(ratio) : "—";
  overview.querySelector("#queue-overview-slot-count").textContent = reported.length
    ? t("queueOverviewSlotCount", { used: number.format(used), total: number.format(total) })
    : "—";

  const coverage = overview.querySelector("#queue-overview-slot-coverage");
  coverage.hidden = reported.length === queues.length;
  coverage.textContent = t("queueOverviewSlotCoverage", {
    known: number.format(reported.length),
    total: number.format(queues.length),
  });

  overview.hidden = false;
  const ring = overview.querySelector(".queue-slot-ring");
  ring.dataset.usage = usageLevel(ratio);
  const dataset = {
    data: [used, Math.max(0, total - used)],
    backgroundColor: slotColors(ring),
    borderWidth: 0,
  };
  if (chart) {
    Object.assign(chart.data.datasets[0], dataset);
    chart.update();
    return;
  }

  chart = new globalThis.Chart(ring.querySelector("canvas"), {
    type: "doughnut",
    plugins: [{
      id: "queueSlotRemainder",
      afterDatasetUpdate(_chart, { meta }) {
        const [occupied, remaining] = meta.data;
        const thickness = occupied.outerRadius - occupied.innerRadius;
        remaining.innerRadius = remaining.outerRadius - thickness * 0.7;
      },
    }],
    data: { datasets: [dataset] },
    options: {
      maintainAspectRatio: false,
      animation: false,
      cutout: "76%",
      rotation: 180,
      events: [],
      plugins: {
        legend: { display: false },
        tooltip: { enabled: false },
      },
    },
  });
}
