export const eventTypes = {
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
    case "poll_failed":
    case "history_import_failed":
      return "error";
    case "node_missing":
    case "queue_removed":
      return "warning";
    case "node_returned":
    case "node_reachable":
    case "poll_recovered":
    case "history_import_recovered":
      return "recovery";
    default:
      return "info";
  }
}

const starts = new Map([
  ["node_reachable", "node_unreachable"],
  ["node_returned", "node_missing"],
  ["poll_recovered", "poll_failed"],
  ["history_import_recovered", "history_import_failed"],
  ["queue_changed", "queue_changed"],
]);
const problems = new Set(starts.values());

// The feed is newest first. Only pair successive transitions of the same
// kind, source and object within the visible date range.
export function groupRecoveries(events) {
  const pending = new Map();
  const pairs = new Map();
  for (let i = events.length - 1; i >= 0; i--) {
    const event = events[i];
    const start = starts.get(event.kind);
    if (!start && !problems.has(event.kind)) continue;
    const key = JSON.stringify([event.source, event.object, start ?? event.kind]);
    const previous = pending.get(key);
    pending.delete(key);
    if (eventLevel(event) !== "recovery") {
      if (problems.has(event.kind)) pending.set(key, event);
      continue;
    }
    if (!previous || Date.parse(previous.at) >= Date.parse(event.at)) continue;
    if (event.kind === "queue_changed" && previous.after !== event.before) continue;
    pairs.set(event, previous);
  }
  return pairs;
}
