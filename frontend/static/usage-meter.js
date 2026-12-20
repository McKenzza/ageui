export const warningPercent = 70;
export const criticalPercent = 90;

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
