import { warningPercent, criticalPercent } from "./usage-meter.js";

// Paint behind the grid so comparison lines, event markers and tooltips stay distinct.
export const usageBands = {
  id: "usageBands",
  beforeDraw({ ctx, chartArea: { left, right, top, bottom }, scales: { y } }) {
    const dark = document.documentElement.dataset.theme === "dark";
    const warning = y.getPixelForValue(warningPercent);
    const critical = y.getPixelForValue(criticalPercent);
    ctx.save();
    ctx.fillStyle = dark ? "#34d39914" : "#16a34a10";
    ctx.fillRect(left, warning, right - left, bottom - warning);
    ctx.fillStyle = dark ? "#fbbf2429" : "#eab30826";
    ctx.fillRect(left, critical, right - left, warning - critical);
    ctx.fillStyle = dark ? "#fb718535" : "#dc262622";
    ctx.fillRect(left, top, right - left, critical - top);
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
