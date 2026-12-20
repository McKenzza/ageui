import { t } from "./i18n.js";
import { dateFormat } from "./time-zone.js";

// The x scale uses Unix seconds. Zoom only changes the viewport, never the source period.
export function timeZoom() {
  const lifetime = new AbortController();
  const options = { signal: lifetime.signal };
  let drag, controls;
  return {
    id: "timeZoom",
    afterInit(chart) {
      const { canvas } = chart;
      const axis = chart.options.scales.x;
      const { min, max } = axis;
      const originalTick = axis.ticks.callback;
      const lang = document.documentElement.lang;
      const clock = dateFormat(lang, { dateStyle: "medium", timeStyle: "medium" });
      controls = document.createElement("div");
      controls.className = "chart-zoom";
      const label = document.createElement("span");
      label.textContent = t("zoomHint");
      const reset = document.createElement("button");
      reset.type = "button";
      reset.className = "settings-action";
      reset.textContent = t("resetZoom");
      reset.hidden = true;
      controls.append(label, reset);
      canvas.parentElement.after(controls);

      function apply(left, right) {
        const full = left === min && right === max;
        const x = chart.options.scales.x;
        x.min = left;
        x.max = right;
        if (full) {
          x.ticks.callback = originalTick;
        } else {
          const span = right - left;
          const time = dateFormat(lang, span > 86400 ? { month: "short", day: "numeric" } :
            { hour: "2-digit", minute: "2-digit", ...(span < 600 ? { second: "2-digit" } : {}) });
          x.ticks.callback = (value, index, ticks) => {
            const text = time.format(value * 1000);
            return index && time.format(ticks[index - 1].value * 1000) === text ? null : text;
          };
        }
        chart.setActiveElements([]);
        chart.tooltip?.setActiveElements([], { x: 0, y: 0 });
        chart.update("none");
        reset.hidden = full;
        label.textContent = full ? t("zoomHint") : clock.formatRange(left * 1000, right * 1000);
      }

      function position(event) {
        const rect = canvas.getBoundingClientRect();
        const x = (event.clientX - rect.left) * chart.width / rect.width;
        const y = (event.clientY - rect.top) * chart.height / rect.height;
        const { left, right, top, bottom } = chart.chartArea;
        return { x: Math.max(left, Math.min(right, x)), inside: x >= left && x <= right && y >= top && y <= bottom };
      }

      function cancel() {
        if (!drag) return;
        const { id } = drag;
        drag = undefined;
        if (canvas.hasPointerCapture(id)) canvas.releasePointerCapture(id);
        chart.draw();
      }

      canvas.addEventListener("pointerdown", event => {
        if (drag || event.button !== 0 || event.pointerType === "touch") return;
        const { x, inside } = position(event);
        if (!inside) return;
        drag = { id: event.pointerId, start: x, end: x };
        if (event.isTrusted) canvas.setPointerCapture(event.pointerId);
      }, options);
      canvas.addEventListener("pointermove", event => {
        const { x, inside } = position(event);
        canvas.style.cursor = inside || drag ? "crosshair" : "";
        if (drag?.id !== event.pointerId) return;
        drag.end = x;
        chart.draw();
      }, options);
      canvas.addEventListener("pointerup", event => {
        if (drag?.id !== event.pointerId) return;
        const { start } = drag;
        const end = position(event).x;
        cancel();
        if (Math.abs(end - start) < 6) return;
        const x = chart.scales.x;
        const left = Math.max(min, x.getValueForPixel(Math.min(start, end)));
        const right = Math.min(max, x.getValueForPixel(Math.max(start, end)));
        if (right - left >= 1) apply(left, right);
      }, options);
      for (const type of ["pointercancel", "lostpointercapture"]) {
        canvas.addEventListener(type, event => {
          if (drag?.id === event.pointerId) cancel();
        }, options);
      }
      window.addEventListener("blur", cancel, options);
      document.addEventListener("keydown", event => {
        if (drag && event.key === "Escape") {
          event.preventDefault();
          cancel();
        }
      }, options);
      canvas.addEventListener("dblclick", event => {
        if (!reset.hidden && position(event).inside) apply(min, max);
      }, options);
      reset.addEventListener("click", () => apply(min, max), options);
    },
    beforeEvent() {
      if (drag) return false;
    },
    beforeTooltipDraw() {
      if (drag) return false;
    },
    afterDraw({ ctx, chartArea }) {
      if (!drag || Math.abs(drag.end - drag.start) < 6) return;
      const left = Math.min(drag.start, drag.end);
      const width = Math.abs(drag.end - drag.start);
      ctx.save();
      ctx.fillStyle = "rgba(70, 135, 250, .22)";
      ctx.strokeStyle = "#528bf2";
      ctx.fillRect(left, chartArea.top, width, chartArea.height);
      ctx.strokeRect(left, chartArea.top, width, chartArea.height);
      ctx.restore();
    },
    afterDestroy() {
      lifetime.abort();
      controls?.remove();
    },
  };
}
