import { parseCPUTopology, renderCPUTopology } from "./cpu-topology.js";
import { t } from "./i18n.js";

export function createNodeTopologyView(name) {
  const element = document.createElement("div");
  element.className = "node-topology";
  let timestamp;
  let language;
  let request;
  let topology;

  function render() {
    const layout = topology && parseCPUTopology(topology, { masks: [topology.in_use] });
    if (!layout) {
      const status = document.createElement("p");
      status.className = "queue-overview-note";
      status.setAttribute("role", "status");
      status.textContent = t(request ? "catalogLoading" : "nodeTopologyUnavailable");
      element.replaceChildren(status);
      return;
    }

    const focused = element.contains(document.activeElement) ? document.activeElement.dataset.topologyCore : undefined;
    renderCPUTopology(element, layout.sockets, {
      legendLabel: layout.hasMask ? "nodeTopologyBindingLegend" : "nodeTopologyBindingUnavailable",
      showMarker: layout.hasMask,
      countLabel: layout.hasMask ? "nodeTopologyBindingCount" : "nodeTopologyCoreTotal",
      coreLabel: layout.hasMask ? "nodeTopologyBindingDetail" : "nodeTopologyCoreDetail",
      selected: element.querySelector('[aria-pressed="true"]')?.dataset.topologyCore,
    });
    if (focused) element.querySelector(`[data-topology-core="${focused}"]`)?.focus({ preventScroll: true });
  }

  async function load() {
    const controller = new AbortController();
    request = controller;
    try {
      const query = new URLSearchParams({ name });
      const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]);
      const response = await fetch(`/api/nodes/topology?${query}`, { signal });
      if (controller.signal.aborted) return;
      if (response.status === 401) {
        location.replace("/login");
        return;
      }
      const result = response.ok ? await response.json() : undefined;
      if (!controller.signal.aborted) topology = result;
    } catch {
      if (!controller.signal.aborted) topology = undefined;
    } finally {
      if (request === controller) {
        request = undefined;
        if (!controller.signal.aborted) render();
      }
    }
  }

  return {
    element,
    update(updatedAt) {
      const locale = document.documentElement.lang;
      if (timestamp !== updatedAt) {
        timestamp = updatedAt;
        request?.abort();
        if (updatedAt) void load();
      }
      if (language !== locale || !element.firstChild) {
        language = locale;
        render();
      }
    },
    close() {
      request?.abort();
    },
  };
}
