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
    const heading = document.createElement("div");
    heading.className = "table-tooltip-heading";
    tooltip.append(heading, document.createElement("div"));
  }
  const container = trigger.closest("dialog[open], :popover-open") ?? document.body;
  if (tooltip.parentElement !== container) container.append(tooltip);
  anchor = trigger;
  tooltip.dataset.tone = tone;
  tooltip.hidden = false;
  renderTooltip(trigger, label, content);
}

function renderTooltip(trigger, label, content) {
  const title = typeof label === "function" ? label() : label;
  const text = typeof content === "function" ? content() : content;
  const [heading, detail] = tooltip.children;
  heading.textContent = title;
  detail.textContent = text;
  detail.hidden = !text || text === title;

  const edge = 8;
  const rect = trigger.getBoundingClientRect();
  const spaceOnLeft = rect.left - 2 * edge;
  const canPlaceOnLeft = tooltip.parentElement.matches("dialog[open]") &&
    matchMedia("(width > 40rem)").matches && spaceOnLeft >= 144;
  tooltip.style.maxInlineSize = canPlaceOnLeft ? `min(23rem, ${spaceOnLeft}px)` : "";

  const { offsetWidth: width, offsetHeight: height } = tooltip;
  const left = canPlaceOnLeft
    ? rect.left - width - edge
    : Math.max(edge, Math.min(rect.left + (rect.width - width) / 2, document.documentElement.clientWidth - width - edge));
  const top = canPlaceOnLeft
    ? rect.top + (rect.height - height) / 2
    : rect.top >= height + edge * 2 ? rect.top - height - edge : rect.bottom + edge;
  tooltip.style.left = `${left}px`;
  tooltip.style.top = `${Math.max(edge, Math.min(top, innerHeight - height - edge))}px`;
}

export function attachTooltip(trigger, {
  label = () => trigger.getAttribute("aria-label"), content, tone = "neutral", onlyWhenClipped = false, onClick = false,
} = {}) {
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
  if (onClick) trigger.addEventListener("click", show);
  else trigger.addEventListener("click", () => dismissTooltipWithin(trigger));
  return () => {
    if (anchor === trigger) renderTooltip(trigger, label, content);
  };
}

export function tooltipLabel(text, title, description) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "complex-label";
  button.textContent = text;
  button.setAttribute("aria-description", description);
  attachTooltip(button, { label: title, content: description, onClick: true });
  return button;
}

document.addEventListener("keydown", event => {
  if (event.key === "Escape") closeTooltip();
});
document.addEventListener("close", event => dismissTooltipWithin(event.target), true);
document.addEventListener("beforetoggle", event => {
  if (event.newState === "closed") dismissTooltipWithin(event.target);
}, true);
document.addEventListener("languagechange", closeTooltip);
window.addEventListener("resize", closeTooltip);
window.addEventListener("scroll", closeTooltip, true);
