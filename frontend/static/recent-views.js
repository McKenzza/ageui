import { profile } from "./time-zone.js";
import { recentViewsKey } from "./filter-state.js";

const owner = JSON.stringify([profile?.cluster, profile?.user]);

function load() {
  try {
    const saved = JSON.parse(sessionStorage.getItem(recentViewsKey));
    if (profile && saved?.owner === owner && Array.isArray(saved.items)) return saved.items.slice(0, 10);
  } catch {
    // Browsers can disable session storage.
  }
  return [];
}

let items = load();

function save(next) {
  items = next;
  try {
    if (items.length) sessionStorage.setItem(recentViewsKey, JSON.stringify({ owner, items }));
    else sessionStorage.removeItem(recentViewsKey);
  } catch {
    // Keep the list in memory for this page.
  }
}

export function clearRecentViews() {
  save([]);
}

export function rememberView(kind, item, cursor = "") {
  if (!profile) return;
  const { name, id, submission_time, submitted_at } = item;
  let ref = { name };
  if (kind === "jobs") ref = { id, submission_time, submitted_at };
  if (kind === "history") {
    // Keep the summary and snapshot identity, never the accounting details.
    const { queue, node, task_number, start_time, end_time, runtime_seconds, exit_status, failed } = item;
    ref = { id, submission_time, name, queue, node, task_number, start_time, end_time, runtime_seconds, exit_status, failed };
  }
  const key = JSON.stringify([kind, id ?? name, submission_time ?? submitted_at]);
  save([{ key, kind, ref, cursor }, ...items.filter(entry => entry?.key !== key)].slice(0, 10));
}

export function recentViews(jobs, catalogs) {
  const resolved = [];
  for (const entry of items) {
    if (!entry?.ref) continue;
    const { kind, ref, cursor } = entry;
    let item;
    if (kind === "history" && typeof ref.name === "string" && typeof ref.node === "string" && typeof ref.queue === "string" &&
        Number.isSafeInteger(ref.id) && Number.isSafeInteger(ref.submission_time) &&
        Number.isSafeInteger(ref.end_time) && Number.isFinite(new Date(ref.end_time * 1000).getTime())) {
      item = ref;
    } else if (kind === "jobs") {
      item = jobs.find(job => job.id === ref.id && job.submission_time === ref.submission_time && job.submitted_at === ref.submitted_at);
    } else if (kind === "nodes" || kind === "queues") {
      item = catalogs.get(kind)?.find(entry => entry.name === ref.name);
    }
    if (item) resolved.push({ kind, item, cursor });
  }
  return resolved;
}
