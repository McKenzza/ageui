import { t } from "./i18n.js";
import { tooltipLabel } from "./tooltip.js";

const resources = new Map([
  ["arch", ["nodeArchitecture", "complexArchitecture"]],
  ["cpu", ["nodeCPU", "complexCPU"]],
  ["num_proc", ["nodeProcessors", "complexProcessors"]],
  ["load_avg", ["nodeLoad", "complexLoadMedium"]],
  ["load_short", ["complexLoadShort"]],
  ["load_medium", ["complexLoadMedium"]],
  ["load_long", ["complexLoadLong"]],
  ["np_load_avg", ["complexNormalizedLoad"]],
  ["m_socket", ["complexSockets"]],
  ["m_core", ["complexCores"]],
  ["m_thread", ["complexThreads"]],
  ["mem_total", ["nodeRAMTotal", "complexRAMTotal"]],
  ["mem_used", ["nodeRAM", "complexRAM"]],
  ["mem_free", ["complexFreeRAM"]],
  ["m_mem_free", ["nodeSchedulerMemory", "complexSchedulerMemory"]],
  ["swap_total", ["complexSwapTotal"]],
  ["swap_used", ["complexSwapUsed"]],
  ["swap_free", ["complexSwapFree"]],
  ["virtual_total", ["complexVirtualTotal"]],
  ["virtual_used", ["complexVirtualUsed"]],
  ["virtual_free", ["complexVirtualFree"]],
  ["slots", ["slots", "complexSlots"]],
  ["qtype", ["complexQueueType"]],
  ["pe_list", ["complexParallelEnvironments"]],
  ["calendar", ["complexCalendar"]],
  ["rerun", ["complexRerun"]],
  ["tmpdir", ["complexTmpDir"]],
  ["s_rt", ["complexSoftRuntime", "complexRuntime", "complexSoftLimitEffect"]],
  ["h_rt", ["complexHardRuntime", "complexRuntime", "complexHardLimitEffect"]],
  ["s_vmem", ["complexSoftVirtualMemory", "complexVirtualLimit", "complexSoftLimitEffect"]],
  ["h_vmem", ["complexHardVirtualMemory", "complexVirtualLimit", "complexHardLimitEffect"]],
  ["s_cpu", ["complexSoftCPU", "complexCPUTime", "complexSoftLimitEffect"]],
  ["h_cpu", ["complexHardCPU", "complexCPUTime", "complexHardLimitEffect"]],
  ["s_rss", ["complexSoftRSS", "complexRSS"]],
  ["h_rss", ["complexHardRSS", "complexRSS"]],
  ["s_fsize", ["complexSoftFileSize", "complexFileSize"]],
  ["h_fsize", ["complexHardFileSize", "complexFileSize"]],
]);

export function complexLabel(name, text) {
  const resource = resources.get(name);
  if (!resource) {
    const key = `detail_${name}`;
    const label = t(key);
    return label === key ? document.createTextNode(text ?? name) : tooltipLabel(text ?? label, name, label);
  }

  const [label, help = label, effect] = resource;
  const description = [t(`${help}Help`), effect && t(effect)].filter(Boolean).join(" ");
  return tooltipLabel(text ?? t(label), name, description);
}

export function knownComplex(name) {
  return resources.has(name);
}
