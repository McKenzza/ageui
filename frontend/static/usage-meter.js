export const defaultThresholds = { warning: 70, critical: 90 };
export let warningPercent = defaultThresholds.warning;
export let criticalPercent = defaultThresholds.critical;

export function setThresholds(warning, critical) {
  if (!Number.isInteger(warning) || !Number.isInteger(critical) ||
      warning < 1 || warning >= critical || critical > 100) return false;
  warningPercent = warning;
  criticalPercent = critical;
  return true;
}

export function usageLevel(ratio) {
  return ratio >= criticalPercent / 100 ? "high" : ratio >= warningPercent / 100 ? "medium" : "low";
}

export function usageMeter(used, total, label, { showZeroCapacity = false } = {}) {
  if (!Number.isFinite(used) || !Number.isFinite(total) || used < 0 || total < 0 ||
      (total === 0 && !showZeroCapacity)) return null;
  const max = total || 1;
  const meter = document.createElement("meter");
  meter.className = "usage-meter";
  meter.dataset.usage = usageLevel(used / max);
  meter.max = max;
  meter.value = Math.min(used, max);
  meter.setAttribute("aria-label", label);
  if (total === 0 || used > total) meter.setAttribute("aria-valuetext", label);
  return meter;
}
