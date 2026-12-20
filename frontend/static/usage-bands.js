import { warningPercent, criticalPercent } from "./usage-meter.js";

// Paint behind the grid so comparison lines, event markers and tooltips stay distinct.
export const usageBands = {
  id: "usageBands",
  beforeDraw({ ctx, chartArea: { left, right, top, bottom } }) {
    const dark = document.documentElement.dataset.theme === "dark";
    const gradient = ctx.createLinearGradient(0, bottom, 0, top);
    gradient.addColorStop(0, dark ? "#34d3990c" : "#16a34a08");
    gradient.addColorStop(warningPercent / 100 - .15, dark ? "#34d39920" : "#16a34a19");
    gradient.addColorStop(warningPercent / 100, dark ? "#fbbf2429" : "#eab30826");
    gradient.addColorStop(criticalPercent / 100, dark ? "#fb718535" : "#dc262622");
    gradient.addColorStop(1, dark ? "#fb71854a" : "#dc262634");
    ctx.save();
    ctx.fillStyle = gradient;
    ctx.fillRect(left, top, right - left, bottom - top);
    ctx.restore();
  },
};

export function usageAxis(color, gridColor, format) {
  const dark = document.documentElement.dataset.theme === "dark";
  const thresholdColor = ({ tick }) => {
    if (tick?.value === criticalPercent) return dark ? "#ff969f" : "#b42332";
    if (tick?.value === warningPercent) return dark ? "#ffca62" : "#935b00";
  };
  return {
    min: 0, max: 100,
    afterBuildTicks(scale) {
      scale.ticks = [0, 25, 50, warningPercent, criticalPercent, 100].map(value => ({ value }));
    },
    grid: { color: context => thresholdColor(context) ? thresholdColor(context) + "88" : gridColor },
    ticks: { autoSkip: false, color: context => thresholdColor(context) ?? color, callback: format },
  };
}
