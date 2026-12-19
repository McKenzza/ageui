export const recentQueriesKey = "ageui.recentQueries";
export const recentViewsKey = "ageui.recentViews";
const storageKey = "ageui.filters";

function readState() {
  try {
    return new URLSearchParams(sessionStorage.getItem(storageKey));
  } catch {
    return new URLSearchParams();
  }
}

export function readFilter(name) {
  return readState().get(name) ?? "";
}

export function readSelection(name) {
  return new Set(readState().getAll(name));
}

export function saveSelection(name, values) {
  const state = readState();
  state.delete(name);
  for (const value of values) state.append(name, value);
  try {
    if (state.size) sessionStorage.setItem(storageKey, state.toString());
    else sessionStorage.removeItem(storageKey);
  } catch {
    // Filters still work in memory when browser storage is unavailable.
  }
}

export function saveFilter(name, value) {
  saveSelection(name, value ? [value] : []);
}

export function clearFilterState() {
  try {
    sessionStorage.removeItem(recentViewsKey);
    sessionStorage.removeItem(recentQueriesKey);
    sessionStorage.removeItem(storageKey);
  } catch {
    // Browser storage is unavailable.
  }
}
