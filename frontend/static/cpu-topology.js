import { t } from "./i18n.js";

function normalizeTopology(value) {
  return typeof value === "string" && /^[NSXYCET]+$/i.test(value) ? value.replace(/[NXY]/gi, "") : "";
}

export function parseCPUTopology({ cpu, numa }, { cores = new Set(), masks = [] } = {}) {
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
  return { sockets, hasMask: flags.length > 0 };
}

export function renderCPUTopology(map, sockets, { legendLabel, countLabel, coreLabel, selected, showMarker = true }) {
  map.replaceChildren();
  let selectedButton;
  const number = new Intl.NumberFormat(document.documentElement.lang);
  const legend = document.createElement("p");
  legend.className = "cpu-topology-legend";
  legend.dataset.marker = String(showMarker);
  legend.textContent = t(legendLabel);
  const groups = document.createElement("div");
  groups.className = "cpu-topology-sockets";
  const selection = document.createElement("p");
  selection.className = "cpu-topology-selection";
  selection.setAttribute("aria-live", "polite");
  for (const { socket, numa, tiles } of sockets) {
    const group = document.createElement("section");
    const heading = document.createElement("h4");
    const socketName = t("jobBindingSocket", { socket: number.format(socket) });
    heading.textContent = numa == null ? socketName : `NUMA ${number.format(numa)} · ${socketName}`;
    const counts = document.createElement("p");
    counts.textContent = t(countLabel, {
      used: number.format(tiles.filter(threads => threads.includes(true)).length), total: number.format(tiles.length),
    });
    const grid = document.createElement("div");
    grid.className = "cpu-topology-cores";
    for (const [core, threads] of tiles.entries()) {
      const button = document.createElement("button");
      button.type = "button";
      button.className = "cpu-topology-core";
      button.textContent = number.format(core);
      button.dataset.topologyCore = socket + "," + core;
      button.dataset.assigned = String(threads.includes(true));
      button.setAttribute("aria-pressed", "false");
      const description = t(coreLabel, {
        socket: number.format(socket), core: number.format(core),
        used: number.format(threads.filter(Boolean).length), total: number.format(threads.length),
      });
      button.setAttribute("aria-label", description);
      const dots = document.createElement("span");
      dots.className = "cpu-topology-threads";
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
  const initial = [...groups.querySelectorAll("button")].find(button => button.dataset.topologyCore === selected)
    ?? groups.querySelector('[data-assigned="true"]') ?? groups.querySelector("button");
  initial?.click();
}
