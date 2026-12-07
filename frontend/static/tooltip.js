let tooltip;
let anchor;
let closeTimer;

function closeTooltip() {
  clearTimeout(closeTimer);
  if (!anchor) return;
  tooltip.hidden = true;
  anchor = undefined;
}

export function dismissTooltipWithin(container) {
  if (anchor && container.contains(anchor)) closeTooltip();
}

function scheduleClose() {
  clearTimeout(closeTimer);
  closeTimer = setTimeout(closeTooltip, 150);
}

function showTooltip(trigger, label, content, tone) {
  clearTimeout(closeTimer);
  if (!tooltip) {
    tooltip = document.createElement("div");
    tooltip.className = "table-tooltip";
    // The trigger already exposes the same text to assistive technology.
    tooltip.setAttribute("aria-hidden", "true");
    tooltip.addEventListener("pointerenter", () => clearTimeout(closeTimer));
    tooltip.addEventListener("pointerleave", scheduleClose);
    document.body.append(tooltip);
  }
  anchor = trigger;
  tooltip.dataset.tone = tone;
  const heading = document.createElement("div");
  heading.className = "table-tooltip-heading";
  heading.textContent = label;
  const detail = document.createElement("div");
  detail.textContent = content;
  tooltip.replaceChildren(heading, detail);
  tooltip.hidden = false;

  const edge = 8;
  const rect = trigger.getBoundingClientRect();
  const { offsetWidth: width, offsetHeight: height } = tooltip;
  const left = Math.max(edge, Math.min(rect.left + (rect.width - width) / 2, innerWidth - width - edge));
  const top = rect.top >= height + edge * 2 ? rect.top - height - edge : rect.bottom + edge;
  tooltip.style.left = `${left}px`;
  tooltip.style.top = `${Math.max(edge, Math.min(top, innerHeight - height - edge))}px`;
}

export function attachTooltip(trigger, { label, content, tone = "neutral", onlyWhenClipped = false }) {
  function show() {
    if (!onlyWhenClipped || trigger.scrollWidth > trigger.clientWidth) {
      showTooltip(trigger, label, content, tone);
    }
  }
  function leave() {
    if (anchor === trigger) scheduleClose();
  }
  trigger.addEventListener("pointerenter", show);
  trigger.addEventListener("pointerleave", leave);
  trigger.addEventListener("focus", show);
  trigger.addEventListener("blur", leave);
}

document.addEventListener("keydown", event => {
  if (event.key === "Escape") closeTooltip();
});
window.addEventListener("resize", closeTooltip);
window.addEventListener("scroll", closeTooltip, true);
