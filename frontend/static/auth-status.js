import { t } from "./i18n.js";
import { attachTooltip } from "./tooltip.js";

export function watchAuthStatus({ mode, provider = "SSO", timeZone } = {}) {
  const indicators = [...document.querySelectorAll("[data-auth-provider]")].map(dot => {
    const key = dot.dataset.authProvider;
    const label = key === "ldap" ? "LDAP" : provider;
    const refresh = attachTooltip(dot, { label, content: () => dot.getAttribute("aria-description"), onClick: true });
    dot.setAttribute("aria-label", label);
    return states => {
      const state = states?.[key];
      if (mode ? mode !== "both" && mode !== key : states && !state) {
        dot.hidden = true;
        return;
      }
      if (!mode && !state && dot.hidden) return;
      dot.hidden = false;
      dot.dataset.status = state?.status || (states ? "checking" : "unknown");
      let text = t("authStatus_" + dot.dataset.status);
      if (state?.checked_at) {
        const time = new Intl.DateTimeFormat(document.documentElement.lang, {
          timeZone, dateStyle: "short", timeStyle: "medium",
        }).format(new Date(state.checked_at));
        text += "\n" + t("authChecked", { time, ms: state.latency_ms });
      }
      dot.setAttribute("aria-description", text);
      refresh();
    };
  });

  let states = {}, timer, pending = false;
  const render = () => indicators.forEach(update => update(states));
  async function poll() {
    clearTimeout(timer);
    if (pending || document.hidden) return;
    pending = true;
    try {
      const response = await fetch("/api/auth/status", { cache: "no-store", signal: AbortSignal.timeout(6000) });
      states = response.ok ? await response.json() : null;
    } catch {
      states = null;
    }
    pending = false;
    render();
    const checking = Object.values(states ?? {}).some(s => s.status === "checking");
    timer = setTimeout(poll, checking ? 6000 : 60000);
  }
  document.addEventListener("languagechange", render);
  document.addEventListener("visibilitychange", poll);
  render();
  void poll();
}
