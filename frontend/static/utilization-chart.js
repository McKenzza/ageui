import { metricValue } from "./metric-value.js";
import "./vendor/chart.js/chart.umd.min.js";
import { usageLevel } from "./usage-meter.js";

const charts = new Map();

function ringColors(ring) {
  const style = getComputedStyle(ring);
  return [style.getPropertyValue("--usage-fill").trim(), style.getPropertyValue("--usage-track").trim()];
}

document.addEventListener("themechange", () => {
  for (const [ring, chart] of charts) {
    chart.data.datasets[0].backgroundColor = ringColors(ring);
    chart.update();
  }
});

export function renderUtilizationRing(ring, used, total) {
  const ratio = used / (total || 1);
  const percent = new Intl.NumberFormat(document.documentElement.lang, { style: "percent", maximumFractionDigits: 1 });
  ring.querySelector(".utilization-percent").replaceChildren(metricValue(total > 0 ? percent.format(ratio) : "—"));
  ring.dataset.usage = usageLevel(ratio);

  const dataset = {
    data: [used, Math.max(0, total - used)],
    backgroundColor: ringColors(ring),
    borderWidth: 0,
  };
  const existing = charts.get(ring);
  if (existing) {
    Object.assign(existing.data.datasets[0], dataset);
    existing.update();
    return;
  }

  const chart = new globalThis.Chart(ring.querySelector("canvas"), {
    type: "doughnut",
    plugins: [{
      id: "utilizationRemainder",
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
  charts.set(ring, chart);
}
