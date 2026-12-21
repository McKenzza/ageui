import { shortNode } from "./host-name.js";
import { complexLabel, knownComplex } from "./complex-help.js";
import { formatDuration } from "./duration.js";
import { t } from "./i18n.js";
import { formatJobTimestamp } from "./job-timestamp.js";
import { jobDetailLabel } from "./job-detail-help.js";
import { copyText } from "./clipboard.js";
import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";

const summary = document.querySelector("#job-details-fields");
const result = document.querySelector("#job-result");
const resultFields = document.querySelector("#job-result-fields");
const timing = document.querySelector("#job-timing");
const placement = document.querySelector("#job-placement");
const files = document.querySelector("#job-files");
const usage = document.querySelector("#job-usage");
const additional = document.querySelector("#job-additional");
const accounting = document.querySelector("#job-accounting");
const parallel = document.querySelector("#job-parallel");
const submission = document.querySelector("#job-submission");
const dependencies = document.querySelector("#job-dependencies");

const predecessorJobs = ["jid_predecessor_list"];
const predecessorArrays = ["jid_ad_predecessor_list"];
const requestedJobs = ["jid_request_list", "hold_jid"];
const requestedArrays = ["jid_ad_request_list", "hold_jid_ad"];
const dependencyFields = new Set([...predecessorJobs, ...predecessorArrays, ...requestedJobs, ...requestedArrays]);

function present(value) {
  return value != null && !/^(?:NONE|-NA-|-)?$/.test(value);
}

function fieldValues(fields, names) {
  return [...new Set(fields.filter(field => names.includes(field.name))
    .map(field => field.value.trim()).filter(present))];
}

function jobResourceValues(value) {
  const fragment = document.createDocumentFragment();
  let end = 0;
  for (const match of value.matchAll(/(?:^|[,\s])([\w.]+)(?==)/g)) {
    const [, name] = match;
    if (!knownComplex(name)) continue;
    const start = match.index + match[0].length - name.length;
    fragment.append(value.slice(end, start), complexLabel(name, name));
    end = start + name.length;
  }
  fragment.append(value.slice(end));
  return fragment;
}

const copyFields = new Set(["job_number", "job_name", "submit_cmd", "script_file"]);
const dialog = summary.closest("dialog");
const manual = document.createElement("textarea");
manual.readOnly = true;
manual.className = "job-copy-manual";

function clearManualCopy() {
  manual.remove();
  manual.value = "";
}
dialog.addEventListener("close", clearManualCopy);

function copyButton(label, text) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "job-copy";
  button.setAttribute("aria-label", t("searchCopy") + " · " + label);
  const icon = document.createElement("span");
  icon.className = "semantic-icon icon-copy";
  icon.setAttribute("aria-hidden", "true");
  button.append(icon);
  attachTooltip(button);
  button.addEventListener("click", async event => {
    event.preventDefault();
    clearManualCopy();
    if (await copyText(button, text) !== false) return;
    manual.setAttribute("aria-label", t("searchManual"));
    manual.value = text;
    button.closest("dl, summary").after(manual);
    manual.focus();
    manual.select();
  });
  return button;
}

function visibleRows(list, rows, showMissing = false) {
  const items = showMissing ? rows : rows.filter(([, value]) => present(value));
  dismissTooltipWithin(list);
  list.replaceChildren(...items.flatMap(([field, value]) => {
    const term = document.createElement("dt");
    term.append(jobDetailLabel(field));
    const definition = document.createElement("dd");
    if (typeof value === "string" && (field === "hard resource_list" || field === "soft resource_list")) {
      definition.append(jobResourceValues(value));
    } else if (typeof value === "string" && /^(?:binding|exec_binding_list)(?: \d+)?$/.test(field)) {
      definition.textContent = value.replace(/(^|,\s*)([\w.:%-]+)(?==)/g,
        (_, separator, host) => separator + shortNode(host));
    } else {
      definition.textContent = present(value) ? value : "—";
    }
    if (present(value) && (copyFields.has(field) || usage.contains(list))) {
      const text = definition.textContent;
      const span = document.createElement("span");
      span.textContent = text;
      definition.classList.add("job-copy-value");
      definition.replaceChildren(span, copyButton(term.textContent, text));
    }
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

export function renderJobContext(job, fields, owner) {
  clearManualCopy();
  fields = fields.map(field => field.timestamp ? { ...field, value: new Date(field.timestamp * 1000).toISOString() } : field);
  const fromHistory = job.status === "historyLastRecord";
  const handled = new Set();
  const take = (...names) => {
    for (const name of names) handled.add(name);
    return fieldValues(fields, names);
  };

  const takeRow = (name, fallback) => [name, take(name).join("\n") || fallback];
  const takeGroup = (...names) => {
    const group = fields.filter(({ name }) => !handled.has(name) && names.includes(name.replace(/ \d+$/, "")));
    for (const { name } of group) handled.add(name);
    return group.map(({ name, value }) => [name, value]);
  };

  renderSection(accounting, [
    ["project", take("project").join(", ")],
    ["department", take("department").join(", ")],
    ["account", take("account").join(", ")],
    takeRow("group"),
    takeRow("gid"),
  ]);

  const requested = extractParallelEnvironment(take("parallel environment"), /^(.+?)\s+range:\s*(\S.*)$/s);
  const granted = extractParallelEnvironment(take("granted_pe", "granted parallel environment"), /^(.+?)\s+slots:\s*(\d+)$/);
  const explicitSlots = take("granted_slots").filter(value => /^[1-9]\d*$/.test(value)).join(", ");
  const slots = take("slots")[0];
  const recordedSlots = /^[1-9]\d*$/.test(slots ?? "") ? slots : "";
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
    takeRow("owner", owner),
    takeRow("uid"),
    ["sge_o_host", take("sge_o_host").map(shortNode).join("\n")],
    ["submit_host", take("submit_host").map(shortNode).join("\n")],
    takeRow("submit_cmd"),
    ["job_class", take("job_class", "job class").join(", ")],
    ["arid", take("arid", "ar_id", "ar", "advance reservation")
      .filter(value => /^[1-9]\d*$/.test(value)).join(", ")],
    ["checkpoint_name", take("checkpoint_name", "checkpoint_name_type", "checkpoint environment", "checkpoint object").join(", ")],
  ]);

  visibleRows(summary, [
    ["job_number", job.id],
    ["job_name", job.name],
    ["status", job.on_hold && job.status !== "held" ? `${t(job.status)} · ${t("held")}` : t(job.status)],
    ["qname", job.queue],
    ["hostname", shortNode(job.node)],
    ["slots", parallelSlots || slots || job.slots],
  ], true);

  const resultRows = [
    takeRow("exit_status", job.exit_status),
    takeRow("failed", job.failed),
    takeRow("task_number", job.task_number),
  ];
  result.hidden = !visibleRows(resultFields, resultRows);

  const runTime = job.runtime_seconds ?? (job.started_at > 0 ? Math.max(0, Date.now() / 1000 - job.started_at) : null);
  const reportedWallTime = take("ru_wallclock")[0];
  const timestampRow = (name, fallback) => {
    const values = take(name);
    return [name, values.length ? values.map(formatJobTimestamp).filter(Boolean).join("\n") : formatJobTimestamp(fallback)];
  };
  renderSection(timing, [
    timestampRow("submission_time", job.submitted_at || job.submission_time),
    timestampRow("start_time", job.started_at || job.start_time),
    ...takeGroup("start_time").map(([name, value]) => [name, formatJobTimestamp(value)]),
    timestampRow("end_time", job.end_time),
    runTime == null ? ["ru_wallclock", reportedWallTime] : ["runtime_seconds", formatDuration(runTime)],
  ]);
  if (job.status === "pending" || job.status === "held") {
    handled.add("scheduling info");
    for (const field of dependencyFields) handled.add(field);
  }
  renderSection(placement, takeGroup(
    "hard resource_list", "soft resource_list", "hard_queue_list", "soft_queue_list",
    "binding", "exec_binding_list", "priority", "scheduling info", "error reason", ...dependencyFields,
  ));
  renderSection(files, takeGroup("cwd", "sge_o_workdir", "script_file", "job_args", "stdout_path_list", "stderr_path_list"));
  renderSection(usage, takeGroup("usage", "cpu", "ru_utime", "ru_stime", "mem", "ru_maxrss", "io"));
  const heading = usage.querySelector("summary");
  dismissTooltipWithin(heading);
  heading.querySelector(".job-copy")?.remove();
  if (!usage.hidden) {
    const text = [...usage.querySelectorAll("dt")]
      .map(term => term.textContent + ": " + term.nextElementSibling.textContent).join("\n");
    heading.append(copyButton(t("jobUsageTitle"), text));
  }
  renderSection(additional, fields.filter(({ name }) => !handled.has(name)).map(({ name, value }) => [name, value]));
}
