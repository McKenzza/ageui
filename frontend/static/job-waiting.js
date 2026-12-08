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

const memoryResources = new Set(["m_mem_free", "mem_free"]);

function hostResourceShortages(output) {
  const pattern = /^\s*(?:job \d+\s+)?\(-l\s+([^)]*)\)\s+cannot run at host ["“]([^"”]+)["”]\s+because\s+it offers only\s+(?:[a-z]+:)?([\w.-]+)=([^\s,;\\]+)/gim;
  const shortages = new Map();
  for (const [, requirements, host, resource, available] of output.matchAll(pattern)) {
    const requestedResources = new Map(requirements.split(",").map(entry => {
      const [name, ...value] = entry.split("=");
      return [name.trim(), value.join("=").trim()];
    }));
    const requested = requestedResources.get(resource);
    if (!requested) continue;

    const target = requestedResources.get("hostname") ?? requestedResources.get("h");
    const isTarget = target?.toLowerCase() === host.toLowerCase();
    const key = memoryResources.has(resource) ? "jobWaitingHostMemory" : "jobWaitingHostResource";
    const identity = JSON.stringify([host, resource, requested, available]);
    const existing = shortages.get(identity);
    shortages.set(identity, {
      key,
      values: { host, resource, requested, available },
      isTarget: isTarget || existing?.isTarget,
    });
  }
  return [...shortages.values()].sort((a, b) => Number(Boolean(b.isTarget)) - Number(Boolean(a.isTarget)));
}

export function summarizeWaiting(schedulingInfo) {
  const shortages = hostResourceShortages(schedulingInfo);
  const targetShortage = shortages.some(reason => reason.isTarget);
  const overall = new Set();
  const rejected = new Map();
  for (const rawLine of schedulingInfo.split("\n")) {
    const line = rawLine.trim();
    const jobReason = jobReasons.find(([, pattern]) => pattern.test(line));
    if (jobReason) overall.add(jobReason[0]);
    if (!targetShortage && /^all queues dropped because of overload or full\b/i.test(line)) {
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
    if (!reason || (targetShortage && reason[0] === "jobWaitingSlots")) continue;
    if (!rejected.has(reason[0])) rejected.set(reason[0], new Set());
    rejected.get(reason[0]).add(queue[1]);
  }

  return [
    ...[...overall].filter(key => key !== "jobWaitingAllBusy").map(key => ({ key })),
    ...shortages,
    ...(overall.has("jobWaitingAllBusy") ? [{ key: "jobWaitingAllBusy" }] : []),
    ...[...rejected].sort((a, b) => b[1].size - a[1].size).map(([key, entries]) => ({
      key,
      ...(key === "jobWaitingParallel" ? { environment: [...entries].slice(0, 3).join(", ") } : {
        count: [...entries].filter(name => name.includes("@")).length,
      }),
    })),
  ].slice(0, 3);
}
