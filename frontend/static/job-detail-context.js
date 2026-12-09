import { jobDetailLabel } from "./job-detail-help.js";
import { dismissTooltipWithin } from "./tooltip.js";

const accounting = document.querySelector("#job-accounting");
const parallel = document.querySelector("#job-parallel");
const submission = document.querySelector("#job-submission");
const dependencies = document.querySelector("#job-dependencies");

const predecessorJobs = ["jid_predecessor_list"];
const predecessorArrays = ["jid_ad_predecessor_list"];
const requestedJobs = ["jid_request_list", "hold_jid"];
const requestedArrays = ["jid_ad_request_list", "hold_jid_ad"];
export const dependencyFields = new Set([...predecessorJobs, ...predecessorArrays, ...requestedJobs, ...requestedArrays]);

function present(value) {
  return value && !/^(?:NONE|-NA-|-)$/.test(value);
}

function fieldValues(fields, names) {
  return [...new Set(fields.filter(field => names.includes(field.name))
    .map(field => field.value.trim()).filter(present))];
}

function visibleRows(list, rows) {
  const items = rows.filter(([, value]) => present(value));
  dismissTooltipWithin(list);
  list.replaceChildren(...items.flatMap(([field, value]) => {
    const term = document.createElement("dt");
    term.append(jobDetailLabel(field));
    const definition = document.createElement("dd");
    definition.textContent = value;
    return [term, definition];
  }));
  return items.length > 0;
}

function renderSection(section, rows) {
  section.hidden = !visibleRows(section.querySelector("dl"), rows);
}

function normalizeIDs(values) {
  return [...new Set(values.flatMap(value => value.split(/[\s,]+/))
    .filter(value => /^[1-9]\d*(?:\.[1-9]\d*)?$/.test(value)))].join(", ");
}

export function renderDependencies(fields) {
  const jobs = normalizeIDs(fieldValues(fields, predecessorJobs));
  const arrays = normalizeIDs(fieldValues(fields, predecessorArrays));
  const rows = [
    ["jid_predecessor_list", jobs],
    ["jid_ad_predecessor_list", arrays],
    ["jid_request_list", jobs ? "" : fieldValues(fields, requestedJobs).join(", ")],
    ["jid_ad_request_list", arrays ? "" : fieldValues(fields, requestedArrays).join(", ")],
  ];
  dependencies.hidden = !visibleRows(dependencies, rows);
  return !dependencies.hidden;
}

function extractParallelEnvironment(values, slotsLabel) {
  const names = new Set();
  const slots = new Set();
  for (const value of values) {
    const match = slotsLabel.exec(value);
    names.add(match ? match[1] : value);
    if (match) slots.add(match[2]);
  }
  return { names: [...names].join(", "), slots: [...slots].join(", ") };
}

export function renderJobContext(job, fields, fromHistory) {
  const handled = new Set();
  const take = (...names) => {
    for (const name of names) handled.add(name);
    return fieldValues(fields, names);
  };

  renderSection(accounting, [
    ["project", take("project").join(", ")],
    ["department", take("department").join(", ")],
    ["account", take("account").join(", ")],
  ]);

  const requested = extractParallelEnvironment(take("parallel environment"), /^(.+?)\s+range:\s*(\S.*)$/s);
  const granted = extractParallelEnvironment(take("granted_pe", "granted parallel environment"), /^(.+?)\s+slots:\s*(\d+)$/);
  const explicitSlots = take("granted_slots").filter(value => /^[1-9]\d*$/.test(value)).join(", ");
  const recordedSlots = fieldValues(fields, ["slots"]).find(value => /^[1-9]\d*$/.test(value));
  const onHost = job.queue && ["running", "suspended"].includes(job.status);
  const snapshotSlots = onHost && job.slots > 0 ? String(job.slots) : "";
  const allocatedSlots = fromHistory ? recordedSlots : snapshotSlots;
  const parallelSlots = explicitSlots || granted.slots || ((requested.names || granted.names) ? allocatedSlots : "");
  renderSection(parallel, [
    ["parallel environment", requested.names],
    ["requested_pe_slots", requested.slots],
    ["granted_pe", granted.names],
    ["granted_slots", parallelSlots],
  ]);

  renderSection(submission, [
    ["job_class", take("job_class", "job class").join(", ")],
    ["arid", take("arid", "ar_id", "ar", "advance reservation")
      .filter(value => /^[1-9]\d*$/.test(value)).join(", ")],
    ["checkpoint_name", take("checkpoint_name", "checkpoint_name_type", "checkpoint environment", "checkpoint object").join(", ")],
  ]);

  return { remaining: fields.filter(field => !handled.has(field.name)), showSlots: !parallelSlots };
}
