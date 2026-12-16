import { shortNode } from "./host-name.js";
import { parseCPUTopology, renderCPUTopology } from "./cpu-topology.js";
import { t } from "./i18n.js";

const section = document.querySelector("#job-binding-topology");
const hostSelect = document.querySelector("#job-binding-host");
const hostLabel = document.querySelector("#job-binding-host-label");
const status = document.querySelector("#job-binding-status");
const map = document.querySelector("#job-binding-map");

let assignments;
let request;
const topologies = new Map();

function parseAssignments(fields) {
  const hosts = new Map();
  for (const { name, value } of fields) {
    if (!/^(binding|exec_binding_list)(?:\s+\d+)?$/.test(name)) continue;
    for (const [, host, raw] of value.matchAll(/([\w.:%-]+)=([^=]*?)(?=,\s*[\w.:%-]+=|$)/g)) {
      const allocation = raw.replace(/\s/g, "");
      const coordinates = /^\d+,\d+(?::\d+,\d+)*$/.test(allocation);
      if (!coordinates && !/^[NSXYCET]+$/i.test(allocation)) continue;
      const entry = hosts.get(host) ?? { cores: new Set(), masks: new Set() };
      if (coordinates) {
        for (const pair of allocation.split(":")) {
          entry.cores.add(pair.split(",").map(Number).join(","));
        }
      } else {
        entry.masks.add(allocation);
      }
      hosts.set(host, entry);
    }
  }
  return hosts;
}

function setStatus(key, fallback = "") {
  status.textContent = key ? [t(key), fallback].filter(Boolean).join(" · ") : "";
  status.hidden = !key;
}

function renderTopology(topology, binding) {
  const match = topology && parseCPUTopology(topology, binding);
  if (!match?.sockets.some(({ tiles }) => tiles.some(threads => threads.includes(true)))) {
    map.replaceChildren();
    setStatus("jobBindingTopologyUnavailable", [...binding.cores].join(" · "));
    return;
  }
  setStatus(undefined);
  renderCPUTopology(map, match.sockets, {
    legendLabel: "jobBindingLegend", countLabel: "jobBindingCoreCount", coreLabel: "jobBindingCoreDetail",
  });
}

async function showHost() {
  const host = hostSelect.value;
  const binding = assignments?.get(host);
  if (!binding || !section.open) return;
  request?.abort();
  if (topologies.has(host)) {
    renderTopology(topologies.get(host), binding);
    return;
  }
  const controller = new AbortController();
  request = controller;
  map.replaceChildren();
  setStatus("catalogLoading");
  try {
    const query = new URLSearchParams({ name: host });
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]);
    const response = await fetch(`/api/nodes/topology?${query}`, { signal });
    if (controller.signal.aborted) return;
    if (response.status === 401) {
      location.replace("/login");
      return;
    }
    const topology = response.ok ? await response.json() : null;
    if (controller.signal.aborted) return;
    if (response.ok) topologies.set(host, topology);
    renderTopology(topology, binding);
  } catch {
    if (!controller.signal.aborted) renderTopology(null, binding);
  }
}

export function resetJobBinding() {
  request?.abort();
  assignments = undefined;
  topologies.clear();
  section.open = false;
  section.hidden = true;
  hostSelect.replaceChildren();
  map.replaceChildren();
  setStatus(undefined);
}

export function renderJobBinding(fields, node) {
  assignments = parseAssignments(fields);
  section.hidden = !assignments.size;
  hostLabel.hidden = assignments.size < 2;
  const hosts = [...assignments.keys()];
  hostSelect.replaceChildren(...hosts.map(host => new Option(shortNode(host), host)));
  const primary = node?.toLowerCase();
  const matching = primary && !primary.includes(":") && !/^\d+(?:\.\d+){3}$/.test(primary)
    ? hosts.filter(host => {
      const name = host.toLowerCase();
      return primary.includes(".") ? name === primary.split(".", 1)[0] : name.split(".", 1)[0] === primary;
    })
    : [];
  const preferred = hosts.find(host => host.toLowerCase() === primary) ?? (matching.length === 1 ? matching[0] : undefined);
  if (preferred) hostSelect.value = preferred;
  section.open = !section.hidden;
}

section.addEventListener("toggle", () => {
  if (section.open) void showHost();
  else request?.abort();
});
hostSelect.addEventListener("change", () => { void showHost(); });
