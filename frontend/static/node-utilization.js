import { metricValue } from "./metric-value.js";
import { t } from "./i18n.js";
import { formatMemory, memoryBytes } from "./memory-size.js";
import { renderUtilizationRing } from "./utilization-chart.js";
import { updateUtilizationSelection } from "./utilization-history.js";

export function summarizeNodes(nodes) {
  const cpu = { used: 0, total: 0, reported: 0 };
  const ram = { used: 0, total: 0, reported: 0 };
  for (const node of nodes) {
    if (Number.isFinite(node.cpu_percent) && node.processors > 0) {
      cpu.used += node.cpu_percent / 100 * node.processors;
      cpu.total += node.processors;
      cpu.reported++;
    }
    const usedMemory = memoryBytes(node.memory_used);
    const totalMemory = memoryBytes(node.memory_total);
    if (usedMemory !== undefined && totalMemory > 0) {
      ram.used += usedMemory;
      ram.total += totalMemory;
      ram.reported++;
    }
  }
  return { cpu, ram };
}

export function renderNodeUtilization(overview, nodes, snapshot) {
  updateUtilizationSelection("node", nodes.map(({ name }) => name), {
    nodes: new Map(nodes.map(node => [node.name, node])),
    updated_at: snapshot.updated_at, stale: snapshot.stale,
  });
  const number = new Intl.NumberFormat(document.documentElement.lang, { maximumFractionDigits: 1 });
  const result = summarizeNodes(nodes);
  overview.hidden = false;
  for (const [metric, { used, total, reported }] of Object.entries(result)) {
    const section = overview.querySelector(`[data-node-utilization="${metric}"]`);
    const labels = metric === "cpu"
      ? t("nodeOverviewCPUCount", { used: number.format(used), total: number.format(total) })
      : t("nodeMemoryUsage", { used: formatMemory(used, number), total: formatMemory(total, number) });
    section.querySelector(".utilization-count").replaceChildren(metricValue(reported ? labels : "—"));
    const coverage = section.querySelector(".utilization-coverage");
    coverage.hidden = reported === nodes.length;
    coverage.textContent = t("queueResourceCoverage", {
      reported: number.format(reported),
      total: number.format(nodes.length),
    });
    renderUtilizationRing(section.querySelector(".utilization-ring"), used, total);
  }
}
