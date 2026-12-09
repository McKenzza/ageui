import { t } from "./i18n.js";

const section = document.querySelector("#job-binding-topology");
const hostSelect = document.querySelector("#job-binding-host");
const hostLabel = document.querySelector("#job-binding-host-label");
const status = document.querySelector("#job-binding-status");
const map = document.querySelector("#job-binding-map");

let assignments;
let request;
let selectedButton;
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

function normalizeTopology(value) {
  return typeof value === "string" && /^[NSXYCET]+$/i.test(value) ? value.replace(/[NXY]/gi, "") : "";
}

function parseTopology({ cpu, numa }, { cores, masks }) {
  const layout = normalizeTopology(cpu).toUpperCase();
  if (!/^S(?:[CE]T*)+(?:S(?:[CE]T*)+)*$/.test(layout)) return;
  const flags = [...masks].map(normalizeTopology).filter(mask => mask.toUpperCase() === layout);
  const groups = [...(numa ?? "").matchAll(/\[([^\]]+)\]/g)].map(([, group]) => normalizeTopology(group).toUpperCase());
  const groupsMatch = /^(?:\[[NSXYCET]+\])+$/i.test(numa ?? "") &&
    groups.join("") === layout && groups.every(group => group.startsWith("S"));
  const sockets = [];
  let numaIndex = 0;
  let numaEnd = groups[0]?.length ?? 0;
  for (const socketMatch of layout.matchAll(/S([^S]+)/g)) {
    if (groupsMatch && socketMatch.index === numaEnd) {
      numaIndex++;
      numaEnd += groups[numaIndex].length;
    }
    const socket = sockets.length;
    const tiles = Array.from(socketMatch[1].matchAll(/[CE]T*/g), (match, core) => {
      const index = socketMatch.index + 1 + match.index;
      const allocated = cores.has(`${socket},${core}`) || flags.some(mask => /[ce]/.test(mask[index]));
      return Array.from({ length: Math.max(1, match[0].length - 1) }, (_, thread) =>
        allocated || flags.some(mask => mask[index + thread + 1] === "t" && match[0].length > 1)
      );
    });
    sockets.push({ socket, numa: groupsMatch ? numaIndex : null, tiles });
  }
  for (const pair of cores) {
    const [socket, core] = pair.split(",").map(Number);
    if (!sockets[socket]?.tiles[core]) return;
  }
  return sockets.some(({ tiles }) => tiles.some(threads => threads.includes(true))) ? sockets : undefined;
}

function setStatus(key, fallback = "") {
  status.textContent = key ? [t(key), fallback].filter(Boolean).join(" · ") : "";
  status.hidden = !key;
}

function renderTopology(topology, binding) {
  map.replaceChildren();
  selectedButton = undefined;
  const sockets = topology && parseTopology(topology, binding);
  if (!sockets) {
    setStatus("jobBindingTopologyUnavailable", [...binding.cores].join(" · "));
    return;
  }
  setStatus(undefined);
  const number = new Intl.NumberFormat(document.documentElement.lang);
  const legend = document.createElement("p");
  legend.className = "job-binding-legend";
  legend.textContent = t("jobBindingLegend");
  const groups = document.createElement("div");
  groups.className = "job-binding-sockets";
  const selection = document.createElement("p");
  selection.className = "job-binding-selection";
  selection.setAttribute("aria-live", "polite");
  for (const { socket, numa, tiles } of sockets) {
    const group = document.createElement("section");
    const heading = document.createElement("h4");
    const socketName = t("jobBindingSocket", { socket: number.format(socket) });
    heading.textContent = numa == null ? socketName : `NUMA ${number.format(numa)} · ${socketName}`;
    const counts = document.createElement("p");
    counts.textContent = t("jobBindingCoreCount", {
      used: number.format(tiles.filter(threads => threads.includes(true)).length), total: number.format(tiles.length),
    });
    const grid = document.createElement("div");
    grid.className = "job-binding-cores";
    for (const [core, threads] of tiles.entries()) {
      const button = document.createElement("button");
      button.type = "button";
      button.className = "job-binding-core";
      button.textContent = number.format(core);
      button.dataset.assigned = String(threads.includes(true));
      button.setAttribute("aria-pressed", "false");
      const description = t("jobBindingCoreDetail", {
        socket: number.format(socket), core: number.format(core),
        used: number.format(threads.filter(Boolean).length), total: number.format(threads.length),
      });
      button.setAttribute("aria-label", description);
      const dots = document.createElement("span");
      dots.className = "job-binding-threads";
      dots.setAttribute("aria-hidden", "true");
      for (const assigned of threads) {
        const dot = document.createElement("span");
        dot.dataset.assigned = String(assigned);
        dots.append(dot);
      }
      button.append(dots);
      button.addEventListener("click", () => {
        selectedButton?.setAttribute("aria-pressed", "false");
        selectedButton = button;
        selectedButton.setAttribute("aria-pressed", "true");
        selection.textContent = description;
      });
      grid.append(button);
    }
    group.append(heading, counts, grid);
    groups.append(group);
  }
  map.append(legend, groups, selection);
  groups.querySelector('[data-assigned="true"]').click();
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
  selectedButton = undefined;
  setStatus(undefined);
}

export function renderJobBinding(fields, node) {
  assignments = parseAssignments(fields);
  section.hidden = !assignments.size;
  hostLabel.hidden = assignments.size < 2;
  const hosts = [...assignments.keys()];
  hostSelect.replaceChildren(...hosts.map(host => new Option(host, host)));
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
