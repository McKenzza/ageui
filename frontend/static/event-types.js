export const eventTypes = {
  auth_failed: ["poll", "eventAuthFailed"],
  auth_slow: ["poll", "eventAuthSlow"],
  auth_recovered: ["poll", "eventAuthRecovered"],
  node_unreachable: ["node", "eventNodeUnreachable"],
  node_reachable: ["node", "eventNodeReachable"],
  queue_added: ["queue", "eventQueueAdded"],
  queue_removed: ["queue", "eventQueueRemoved"],
  queue_slots_changed: ["queue", "eventQueueSlotsChanged"],
  history_import_failed: ["poll", "eventHistoryImportFailed"],
  history_import_recovered: ["poll", "eventHistoryImportRecovered"],
  node_added: ["node", "eventNodeAdded"],
  node_missing: ["node", "eventNodeMissing"],
  node_returned: ["node", "eventNodeReturned"],
  slots_changed: ["node", "eventSlotsChanged"],
  queue_changed: ["queue", "eventQueueChanged"],
  poll_failed: ["poll", "eventPollFailed"],
  poll_recovered: ["poll", "eventPollRecovered"],
};

export function eventLevel(event) {
  switch (event.kind) {
    case "queue_changed":
      if (/[Eu]/.test(event.after ?? "")) return "error";
      if (event.after) return "warning";
      return event.before ? "recovery" : "info";
    case "node_unreachable":
    case "auth_failed":
    case "poll_failed":
    case "history_import_failed":
      return "error";
    case "auth_slow":
    case "node_missing":
    case "queue_removed":
      return "warning";
    case "node_returned":
    case "node_reachable":
    case "auth_recovered":
    case "poll_recovered":
    case "history_import_recovered":
      return "recovery";
    default:
      return "info";
  }
}

const starts = new Map([
  ["auth_recovered", "auth_failed"],
  ["auth_slow", "auth_failed"],
  ["node_reachable", "node_unreachable"],
  ["node_returned", "node_missing"],
  ["poll_recovered", "poll_failed"],
  ["history_import_recovered", "history_import_failed"],
  ["queue_changed", "queue_changed"],
]);
const problems = new Set(starts.values());

// Walk the newest-first feed in chronological order. Keep the whole
// continuous state history, keyed by the original queue instance.
export function groupRecoveries(events) {
  const pending = new Map();
  const groups = new Map();
  for (let i = events.length - 1; i >= 0; i--) {
    const event = events[i];
    const start = starts.get(event.kind);
    if (!start && !problems.has(event.kind)) continue;
    const key = JSON.stringify([event.source, event.object, start ?? event.kind]);
    const chain = pending.get(key);
    const previous = chain?.at(-1);
    pending.delete(key);
    const continuous = previous && Date.parse(previous.at) < Date.parse(event.at) &&
      (event.kind !== "queue_changed" || (previous.after ?? "") === (event.before ?? ""));
    if (eventLevel(event) === "recovery") {
      if (continuous) groups.set(event, chain);
    } else if ((event.kind === "queue_changed" || event.source === "auth") && continuous) {
      chain.push(event);
      pending.set(key, chain);
    } else if (problems.has(event.kind) || event.kind === "auth_slow") {
      pending.set(key, [event]);
    }
  }
  return groups;
}

// Consider only the latest state of each problem in the newest-first feed.
export function activeProblems(events) {
  const seen = new Set();
  const active = new Set();
  for (const event of events) {
    const kind = event.kind === "queue_added" ? "queue_removed" : starts.get(event.kind) ?? event.kind;
    const key = JSON.stringify([event.source, event.object, kind]);
    if (seen.has(key)) continue;
    seen.add(key);
    if (["error", "warning"].includes(eventLevel(event))) active.add(event);
    if (event.kind === "queue_removed" || event.kind === "queue_added") {
      seen.add(JSON.stringify([event.source, event.object, "queue_changed"]));
    }
  }
  return active;
}
