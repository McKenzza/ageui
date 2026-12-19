import { profile } from "./time-zone.js";
import { recentQueriesKey } from "./filter-state.js";

const owner = JSON.stringify([profile?.cluster, profile?.user]);
const pinnedKey = "ageui.pinnedQueries." + owner;

function read(key, storage) {
  try {
    const data = JSON.parse(window[storage].getItem(key));
    if (profile && data?.owner === owner && Array.isArray(data.items)) {
      return data.items.filter(item => typeof item?.text === "string" && item.text.length <= 256 &&
        typeof item.scope === "string" && typeof item.allTime === "boolean");
    }
  } catch {
    // Storage may be disabled.
  }
  return [];
}

function write(key, items, storage) {
  if (!profile) return;
  try {
    if (items.length) window[storage].setItem(key, JSON.stringify({ owner, items }));
    else window[storage].removeItem(key);
  } catch {
    // Keep the list available in memory.
  }
}

export let recentQueries = read(recentQueriesKey, "sessionStorage");
export let pinnedQueries = read(pinnedKey, "localStorage");

function same(a, b) {
  return a.text === b.text && a.scope === b.scope && a.allTime === b.allTime;
}

export function isPinnedQuery(item) {
  return pinnedQueries.some(entry => same(entry, item));
}

export function toggleQuery(item) {
  pinnedQueries = isPinnedQuery(item) ? pinnedQueries.filter(entry => !same(entry, item)) : [item, ...pinnedQueries];
  write(pinnedKey, pinnedQueries, "localStorage");
}

export function rememberQuery(item) {
  recentQueries = item ? [item, ...recentQueries.filter(entry => !same(entry, item))].slice(0, 10) : [];
  write(recentQueriesKey, recentQueries, "sessionStorage");
}

const limitsKey = "ageui.diagnosticLimits." + owner;

export function loadLimits() {
  try {
    if (profile) return JSON.parse(localStorage.getItem(limitsKey));
  } catch {
    // Use defaults when no valid settings are available.
  }
}

export function saveLimits(limits) {
  try {
    if (profile) localStorage.setItem(limitsKey, JSON.stringify(limits));
  } catch {
    // In-memory thresholds still apply.
  }
}
