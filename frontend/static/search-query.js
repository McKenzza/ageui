import { usageLevel } from "./usage-meter.js";
import { memoryBytes } from "./memory-size.js";
import { nodeAvailability, queueName } from "./node-cards.js";

const prefixes = { job: "jobs", history: "history", filter: "filters", event: "events", problem: "problems" };
const problemModes = ["cpu", "ram", "queue", "jobs", "waiting"];
const eventModes = ["error", "warning", "recovery", "info", "slots", "load", "active"];
const states = ["running", "pending", "held", "suspended", "error", "unknown", "deleting"];
const nodeStates = ["free", "up", "limited", "down"];
const aliases = { eqw: "error", qw: "pending", r: "running", hqw: "held" };
const resources = ["cpu", "ram", "swap", "la", "free", "mem_free", "ram_total", "arch"];
const builtins = [...Object.keys(prefixes), "node", "queue", "status", "slots", "result", "days", ...resources];

export function searchFields(complexes) {
  return [...builtins, ...complexes.map(name => builtins.includes(name.toLowerCase()) ? "extra." + name : name)];
}

export function completions(text, complexes, nodes, queues) {
  const part = text.split(/\s/).at(-1).toLowerCase();
  if (!part) return [];
  const [key, value] = part.split(":");
  if (value === undefined) {
    return searchFields(complexes).filter(name => name.toLowerCase().startsWith(key)).map(name => name + ":");
  }
  let choices;
  switch (key) {
    case "problem": choices = problemModes; break;
    case "event": choices = eventModes; break;
    case "status": choices = states; break;
    case "result": choices = ["error", "success"]; break;
    case "node": choices = [...nodeStates, ...nodes.map(node => node.name)]; break;
    case "queue": choices = queues.map(queue => queue.name); break;
    case "arch": choices = [...new Set(nodes.map(node => node.architecture).filter(Boolean))]; break;
    default: return [];
  }
  return choices.filter(name => name.toLowerCase().startsWith(value) && name.toLowerCase() !== value)
    .slice(0, 6).map(name => key + ":" + name);
}

function comparison(raw, type) {
  const [, op = "=", text] = raw.match(/^(>=|<=|!=|>|<|=)?(.*)$/);
  if (!text || /^[<>=!]/.test(text)) return;
  const number = value => {
    if (type === "percent" && value.endsWith("%")) value = value.slice(0, -1);
    if (type === "memory" || type === "complex") return memoryBytes(value);
    if (type === "integer" && !/^\d+$/.test(value)) return;
    if (/^\d+(?:\.\d+)?$/.test(value)) return Number(value);
  };
  const expected = number(text);
  if (expected === undefined && (type !== "complex" || !["=", "!="].includes(op))) return;
  return value => {
    if (value == null || /^(?:none|-na-|-|)$/i.test(String(value))) return false;
    const actual = expected === undefined ? String(value).toLowerCase() : type === "complex" ? number(String(value)) : value;
    if (actual == null || (expected !== undefined && !Number.isFinite(actual))) return false;
    switch (op) {
      case ">": return actual > expected;
      case ">=": return actual >= expected;
      case "<": return actual < expected;
      case "<=": return actual <= expected;
      case "!=": return actual !== (expected ?? text);
      default: return actual === (expected ?? text);
    }
  };
}

function percent(used, total) {
  const bytes = memoryBytes(used);
  const capacity = memoryBytes(total);
  return bytes != null && capacity > 0 ? 100 * bytes / capacity : undefined;
}

// Queue instances on the same host may expose the same cores. Never add them.
export function freeSlots(node, queue, stale) {
  if (stale) return;
  let best;
  for (const q of node.queues) {
    if (queue && queueName(q).toLowerCase() !== queue) continue;
    if (q.state !== "" || q.used_slots == null || q.total_slots == null) continue;
    best = Math.max(best ?? 0, q.total_slots - q.used_slots - (q.reserved_slots ?? 0));
  }
  return best;
}

function metric(node, key, queue, stale) {
  switch (key) {
    case "cpu": return node.cpu_percent;
    case "la": return node.load == null || node.load === "" ? undefined : Number(node.load);
    case "ram": return percent(node.memory_used, node.memory_total);
    case "swap": return percent(node.complexes?.swap_used, node.complexes?.swap_total);
    case "free": return freeSlots(node, queue, stale);
    case "ram_total": return memoryBytes(node.memory_total);
    case "mem_free": return memoryBytes(node.complexes?.mem_free ?? node.m_mem_free?.value);
  }
}

export function parseSearch(text, selected, complexes, stale) {
  if (text.trimStart().startsWith(">")) {
    return { scope: "actions", q: text.trimStart().slice(1).trim(), fields: [], history: {} };
  }
  const fields = [];
  const words = [];
  const checks = [];
  const history = {};
  const events = {};
  const tokens = text.trim().split(/\s+/).filter(Boolean);
  for (const [index, token] of tokens.entries()) {
    const match = /^([\w.-]+):(.*)$/.exec(token);
    if (!match) words.push(token);
    else fields.push({ index, token, key: match[1].toLowerCase(), value: match[2].toLowerCase() });
  }
  const explicit = fields.find(f => Object.hasOwn(prefixes, f.key));
  const has = key => fields.some(f => f.key === key);
  const job = has("status") || has("slots");
  const node = fields.some(f => resources.includes(f.key) || !builtins.includes(f.key));
  const scope = explicit ? prefixes[explicit.key] : selected === "events" ? selected : has("result") || has("days") ? "history"
    : job ? "jobs" : node ? "nodes"
    : has("node") ? "nodes" : has("queue") ? "queues" : selected;
  const queue = fields.find(f => f.key === "queue")?.value;
  let invalid;
  for (const field of fields) {
    const { key, value } = field;
    if (key === "queue" && fields.filter(f => f.key === key).length > 1) invalid = field;
    if (Object.hasOwn(prefixes, key)) {
      if (field !== explicit) invalid = field;
      if (key === "problem") {
        if (value && !problemModes.includes(value)) invalid = field;
      } else if (key === "event" && eventModes.includes(value)) events.mode = value;
      else if (value) words.unshift(value);
    } else if (scope === "history" || scope === "events") {
      const filters = scope === "events" ? events : history;
      if (!value || Object.hasOwn(filters, key) ||
          !(key === "queue" || key === "node" || (scope === "history" && key === "result" && ["error", "success"].includes(value)) ||
            (key === "days" && /^\d+$/.test(value) && +value > 0 && +value <= 36500))) invalid = field;
      else filters[key] = value;
    } else if (scope === "jobs" && key === "status") {
      const status = Object.hasOwn(aliases, value) ? aliases[value] : value;
      if (!states.includes(status)) invalid = field;
      checks.push(item => item.status === status || (status === "held" && item.on_hold) || (status === "deleting" && item.deleting));
    } else if (scope === "jobs" && key === "slots") {
      const test = comparison(value, "integer");
      if (!test) invalid = field;
      else checks.push(item => test(item.slots));
    } else if (scope === "jobs" && ["node", "queue"].includes(key)) {
      if (!value) invalid = field;
      checks.push(item => item[key]?.toLowerCase().includes(value));
    } else if (scope === "queues" && key === "queue") {
      if (value) words.unshift(value);
    } else if (scope === "nodes" && key === "node") {
      if (value === "free") checks.push(item => freeSlots(item, queue, stale) > 0);
      else if (nodeStates.includes(value)) checks.push(item => nodeAvailability(item.queues, stale) === value);
      else if (value) words.unshift(value);
    } else if (scope === "nodes" && key === "queue") {
      if (!value) invalid = field;
      checks.push(item => item.queues.some(q => queueName(q).toLowerCase() === value));
    } else if (scope === "nodes" && key === "arch") {
      if (!value) invalid = field;
      checks.push(item => item.architecture?.toLowerCase() === value);
    } else if (scope === "nodes" && resources.includes(key)) {
      const type = ["ram_total", "mem_free"].includes(key) ? "memory"
        : key === "free" ? "integer" : key === "la" ? "number" : "percent";
      const test = comparison(value, type);
      if (!test) invalid = field;
      else checks.push(item => test(metric(item, key, queue, stale)));
    } else {
      const name = complexes.find(name => name.toLowerCase() === key.replace(/^extra\./, ""));
      const test = comparison(value, "complex");
      if (scope !== "nodes" || !name || !test) invalid = field;
      else checks.push(item => test(item.extra_resources?.[name]?.value));
    }
  }
  const q = fields.length ? words.join(" ") : text.trim();
  return { scope, q, fields, tokens, history, events, queue, problem: explicit?.value, invalid, matches: item => checks.every(check => check(item)) };
}

const latin = "qwertyuiop[]asdfghjkl;'zxcvbnm,.`";
const cyrillic = "йцукенгшщзхъфывапролджэячсмитьбюё";

function switchLayout(text) {
  const [from, to] = /[а-яё]/.test(text) ? [cyrillic, latin] : [latin, cyrillic];
  return Array.from(text, ch => to[from.indexOf(ch)] ?? ch).join("");
}

// Banded optimal string alignment distance, including adjacent transpositions.
function distance(a, b, limit) {
  const miss = limit + 1;
  if (Math.abs(a.length - b.length) > limit) return miss;
  let previous = [], row = [], next = [];
  for (let j = 0; j <= limit + 1; j++) row[j] = j;
  for (let i = 1; i <= a.length; i++) {
    const start = Math.max(1, i - limit);
    const end = Math.min(b.length, i + limit);
    next[start - 1] = start === 1 ? i : miss;
    next[end + 1] = miss;
    let best = miss;
    for (let j = start; j <= end; j++) {
      let cost = Math.min(row[j] + 1, next[j - 1] + 1, row[j - 1] + Number(a[i - 1] !== b[j - 1]));
      if (i > 1 && j > 1 && a[i - 1] === b[j - 2] && a[i - 2] === b[j - 1]) {
        cost = Math.min(cost, previous[j - 2] + 1);
      }
      next[j] = cost;
      best = Math.min(best, cost);
    }
    if (best > limit) return miss;
    [previous, row, next] = [row, next, previous];
  }
  return row[b.length];
}

function digits(name) {
  return (name.match(/\d+/g) ?? []).map(n => n.replace(/^0+(?=\d)/, "")).join("/");
}

export function similarNames(items, term, names, protectNumbers = false) {
  if (term.length < 4 || /^\d+$/.test(term)) return [];
  const limit = term.length >= 8 ? 2 : 1;
  const layout = switchLayout(term);
  const numbers = digits(term);
  const buckets = [[], [], []];
  for (const item of items) {
    let best = limit + 1;
    for (const name of names(item)) {
      if (!name) continue;
      const value = name.toLowerCase();
      if (layout !== term && value.includes(layout)) {
        best = 0;
        break;
      }
      if (protectNumbers && digits(value) !== numbers) continue;
      best = Math.min(best, distance(term, value, limit));
    }
    if (best <= limit) buckets[best].push(item);
  }
  return buckets.flat();
}

// Use the same high-usage boundary as the meters on node cards.
export function problemResults(mode, jobs, nodes, queues, now = Date.now() / 1000) {
  const results = { jobs: [], nodes: [], queues: [] };
  if (!mode || mode === "jobs" || mode === "waiting") {
    for (const item of jobs) {
      if (item.status === "error" && mode !== "waiting") {
        results.jobs.push({ item, error: true });
      } else if (mode !== "jobs" && item.status === "pending" && !item.on_hold && !item.user_hold &&
          !item.deleting && item.submitted_at > 0 && now - item.submitted_at >= 3600) {
        results.jobs.push({ item, minutes: Math.floor((now - item.submitted_at) / 60) });
      }
    }
    results.jobs.sort((a, b) => (b.minutes ?? Number.MAX_SAFE_INTEGER) - (a.minutes ?? Number.MAX_SAFE_INTEGER));
  }
  if (!mode || mode === "cpu" || mode === "ram") {
    const high = value => Number.isFinite(value) && usageLevel(value / 100) === "high";
    for (const item of nodes) {
      const cpu = item.cpu_percent;
      const ram = percent(item.memory_used, item.memory_total);
      const metrics = [];
      if (mode !== "ram" && high(cpu)) metrics.push(["CPU", cpu]);
      if (mode !== "cpu" && high(ram)) metrics.push(["RAM", ram]);
      if (metrics.length) results.nodes.push({ item, metrics });
    }
  }
  if (!mode || mode === "queue") {
    const catalog = new Map(queues.map(queue => [queue.name, queue]));
    const affected = new Map();
    for (const node of nodes) {
      for (const queue of node.queues) {
        if (!queue.state || queue.state === "-") continue;
        const name = queueName(queue);
        if (!affected.has(name)) affected.set(name, { item: catalog.get(name) ?? { name }, instances: [] });
        const problem = affected.get(name);
        const error = /[Eu]/.test(queue.state);
        problem.instances.push({ host: node.name, state: queue.state, error });
        if (error) problem.error = true;
      }
    }
    results.queues = [...affected.values()];
    for (const problem of results.queues) {
      problem.instances.sort((a, b) => Number(b.error) - Number(a.error));
    }
  }
  return results;
}
