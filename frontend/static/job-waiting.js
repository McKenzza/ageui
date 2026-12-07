const jobReasons = [
  ["jobWaitingHold", /^job is (?:in hold state|on hold)\b/i],
  ["jobWaitingDependency", /^(?:job is waiting for (?:its )?(?:dependenc|predecessor)|job dependenc)/i],
];

const queueReasons = [
  ["jobWaitingSlots", /^(?:it is full|(?:host |queue )?slots are full|(?:not enough|insufficient) (?:free )?slots)\b/i],
  ["jobWaitingDisabled", /^(?:it is )?disabled\b/i],
  ["jobWaitingOverload", /^(?:it is )?overloaded\b/i],
  ["jobWaitingUnavailable", /^(?:it is )?(?:temporarily )?(?:not available|unavailable)\b/i],
  ["jobWaitingResources", /^(?:(?:the )?resource requirements (?:of the job )?cannot be fulfilled|(?:it )?does not (?:match|offer) the requested resources)\b/i],
];

export function summarizeWaiting(schedulingInfo) {
  const overall = new Set();
  const rejected = new Map();
  for (const rawLine of schedulingInfo.split("\n")) {
    const line = rawLine.trim();
    const jobReason = jobReasons.find(([, pattern]) => pattern.test(line));
    if (jobReason) overall.add(jobReason[0]);
    if (/^all queues dropped because of overload or full\b/i.test(line)) {
      overall.add("jobWaitingAllBusy");
    }
    const parallel = /^cannot run in (?:the )?PE ["“]([^"”]+)["”] because (?:the )?resource requirements/i.exec(line);
    if (parallel) {
      if (!rejected.has("jobWaitingParallel")) rejected.set("jobWaitingParallel", new Set());
      rejected.get("jobWaitingParallel").add(parallel[1]);
      continue;
    }
    const queue = /^queue(?: instance)? ["“]([^"”]+)["”] dropped because (.+)$/i.exec(line);
    if (!queue) continue;
    const reason = queueReasons.find(([, pattern]) => pattern.test(queue[2]));
    if (!reason) continue;
    if (!rejected.has(reason[0])) rejected.set(reason[0], new Set());
    rejected.get(reason[0]).add(queue[1]);
  }

  return [
    ...[...overall].map(key => ({ key })),
    ...[...rejected].sort((a, b) => b[1].size - a[1].size).map(([key, entries]) => ({
      key,
      ...(key === "jobWaitingParallel" ? { environment: [...entries].slice(0, 3).join(", ") } : {
        count: [...entries].filter(name => name.includes("@")).length,
      }),
    })),
  ].slice(0, 3);
}
