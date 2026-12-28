import { t } from "./i18n.js";
import { can } from "./permissions.js";
import { profile, dateFormat } from "./time-zone.js";
import { controls } from "./job-actions.js";

const actions = ["hold-job", "release-job", "suspend-job", "resume-job", "reschedule-job", "cancel-job"];
const target = job => job.tasks ? job.id + "." + job.tasks : String(job.id);
const identity = job => JSON.stringify([target(job), job.owner, job.name, job.status, job.start_time, job.submission_time, job.node, job.queue, job.deleting]);
const label = action => t(controls[action][0]);

function element(tag, text) {
  const node = document.createElement(tag);
  node.textContent = text;
  return node;
}

export function createJobBatch(refresh) {
  const bar = document.querySelector("#job-batch-bar");
  const open = document.querySelector("#job-batch-open");
  const clear = document.querySelector("#job-batch-clear");
  const history = document.querySelector("#job-batch-history");
  const dialog = document.querySelector("#job-batch");
  const form = dialog.querySelector("form");
  const { operation, reason } = form.elements;
  const fields = form.querySelector("fieldset");
  const plan = form.querySelector(".batch-plan");
  const reports = form.querySelector(".batch-reports");
  const hint = form.querySelector(".batch-hint");
  const status = form.querySelector('[role="status"]');
  const close = form.querySelector('[type="button"]');
  const submit = form.querySelector('[type="submit"]');
  const selected = new Map();
  let jobs, ticket, controller, timer, activeID, selectable;
  const allowed = () => profile?.adminJobBatch && can("jobs.manage.all");

  function sync() {
    open.textContent = t("batchTitle") + " (" + selected.size + "/64)";
    bar.hidden = open.disabled = selected.size < 2;
    for (const box of document.querySelectorAll("#jobs input[data-batch-id]")) {
      const current = selected.get(Number(box.dataset.batchId));
      box.checked = !!current && target(current) === box.value;
      box.disabled = !box.checked && (!!current || selected.size >= 64);
    }
  }

  function update(filtered) {
    selectable = !!filtered && allowed();
    if (!selectable) selected.clear();
    if (selected.size) {
      const visible = new Set(filtered.filter(j => selected.has(j.id)).map(identity));
      for (const [id, job] of selected) if (!visible.has(identity(job))) selected.delete(id);
    }
    sync();
  }

  function addCheckbox(group, job) {
    if (!selectable || (job.tasks && !/^[1-9]\d*(?:-[1-9]\d*(?::[1-9]\d*)?)?$/.test(job.tasks))) return;
    const box = document.createElement("input");
    box.type = "checkbox";
    box.dataset.batchId = job.id;
    box.value = target(job);
    box.setAttribute("aria-label", t("jobBatchSelect", {id:box.value}));
    box.checked = selected.has(job.id) && target(selected.get(job.id)) === box.value;
    box.disabled = !box.checked && (selected.has(job.id) || selected.size >= 64);
    box.onchange = () => {
      if (!box.checked) selected.delete(job.id);
      else if (selected.size < 64 && !selected.has(job.id)) selected.set(job.id, job);
      sync();
    };
    group.append(box);
  }
  clear.onclick = () => { selected.clear(); sync(); };

  function reset() {
    clearTimeout(timer);
    controller?.abort();
    ticket = activeID = undefined;
    status.textContent = "";
    reports.replaceChildren();
    plan.replaceChildren();
    if (dialog.open && jobs?.length) plan.textContent = jobs.map(job => "#" + target(job)).join(", ");
    fields.disabled = submit.disabled = close.disabled = false;
    submit.textContent = t("adminPreview");
    const action = operation.value;
    reason.closest("label").hidden = reason.disabled = action !== "cancel-job";
    hint.textContent = [t("jobBatchHint"), controls[action][2] && t(controls[action][2])].filter(Boolean).join(" ");
  }

  function showHistory(data) {
    fields.hidden = submit.hidden = true;
    dialog.querySelector("h2").textContent = t(activeID ? "batchTitle" : "batchHistory");
    plan.replaceChildren();
    const format = dateFormat(document.documentElement.lang, {dateStyle:"short", timeStyle:"medium"});
    const expanded = new Set([...reports.querySelectorAll("details[open]")].map(el => el.id));
    reports.replaceChildren();
    for (const report of data) {
      const row = document.createElement("details");
      row.id = "report-" + report.id;
      row.open = expanded.has(row.id) || !report.finished || data[0] === report;
      const results = Object.entries(report.results);
      const done = results.filter(([,state]) => state !== "batchReady").length;
      row.append(element("summary", [format.format(report.started * 1000), label(report.action), done + "/" + results.length].join(" · ")));
      for (const [id, state] of results) {
        row.append(element("div", "#" + id + " · " + t(state === "batchReady" ? "catalogLoading" : state)));
      }
      reports.append(row);
      if (report.id === activeID && report.finished) {
        void refresh();
      }
    }
  }

  async function loadHistory() {
    const current = controller = new AbortController();
    try {
      const res = await fetch("/api/admin/batches?scope=jobs", {signal:AbortSignal.any([current.signal, AbortSignal.timeout(15000)])});
      if (res.status === 401) return location.replace("/login");
      if (!res.ok) throw new Error();
      const all = await res.json();
      const data = activeID ? all.filter(item => item.id === activeID) : all;
      if (activeID && !data.length) throw new Error();
      if (current.signal.aborted || !dialog.open) return;
      status.textContent = "";
      showHistory(data);
      if (data.some(item => !item.finished)) timer = setTimeout(loadHistory, 2000);
    } catch {
      if (!current.signal.aborted) status.textContent = t("jobDetailsFailed");
    }
  }

  function start(readOnly) {
    if (!allowed() || (readOnly ? !can("admin.audit.read") : selected.size < 2)) return;
    jobs = [...selected.values()];
    operation.replaceChildren(...actions.map(action => new Option(label(action), action)));
    reason.value = "";
    reset();
    if (!readOnly) plan.textContent = jobs.map(job => "#" + target(job)).join(", ");
    fields.hidden = submit.hidden = readOnly;
    dialog.querySelector("h2").textContent = t(readOnly ? "batchHistory" : "batchTitle");
    if (!dialog.open) dialog.showModal();
    if (readOnly) {
      status.textContent = t("catalogLoading");
      void loadHistory();
    }
  }

  function preview(data) {
    const list = document.createElement("ul");
    if (data.items.length !== jobs.length) throw new Error();
    let ready = 0;
    for (const [i, item] of data.items.entries()) {
      const job = jobs[i], p = item.plan;
      if (item.target !== target(job) || p.id !== job.id || (p.tasks || "") !== (job.tasks || "") || p.action !== operation.value || (p.reason || "") !== (reason.disabled ? "" : reason.value.trim())) throw new Error();
      if (item.state === "batchReady") {
        if (p.owner !== job.owner || p.name !== job.name || p.status !== job.status ||
            (p.start_time ? p.start_time !== job.start_time || p.node !== job.node || p.queue !== job.queue : p.submission_time !== job.submission_time)) throw new Error();
        ready++;
      }
      const placement = p.queue && p.node ? p.queue + "@" + p.node : "";
      list.append(element("li", ["#" + item.target, job.owner, job.name, placement, p.start_time || p.submission_time, t(item.state)].filter(Boolean).join(" · ")));
    }
    plan.replaceChildren(element("strong", t("jobBatchSummary", {count:ready,total:jobs.length})), list);
    status.textContent = "";
    if (!ready || !data.confirmation) return;
    ticket = data.confirmation;
    submit.textContent = label(operation.value) + " (" + ready + ")";
    submit.disabled = false;
    timer = setTimeout(() => { reset(); status.textContent = t("adminChanged"); }, 60000);
    close.focus();
  }

  form.onsubmit = async event => {
    event.preventDefault();
    if (submit.disabled || !allowed() || jobs.length < 2 || fields.hidden) return;
    const confirming = !!ticket;
    const body = new URLSearchParams({batch:"jobs", action:operation.value});
    for (const job of jobs) body.append("job", target(job));
    if (!reason.disabled) {
      if (!reason.value.trim()) { reason.focus(); return; }
      body.set("reason", reason.value.trim());
    }
    if (confirming) body.set("confirmation", ticket);
    clearTimeout(timer);
    const current = controller = new AbortController();
    submit.disabled = fields.disabled = true;
    close.disabled = confirming;
    status.textContent = t("catalogLoading");
    try {
      const response = await fetch("/api/admin/actions/" + (confirming ? "confirm" : "preview"), {
        method:"POST", body, signal:AbortSignal.any([current.signal, AbortSignal.timeout(23000)]),
      });
      if (response.status === 401) return location.replace("/login");
      const data = await response.json();
      if (current.signal.aborted || !dialog.open) return;
      if (!response.ok) {
        status.textContent = t(response.status === 403 ? "accessDenied" : response.status === 409 ? "adminChanged" : confirming ? "jobBatchUncertain" : "jobActionFailed");
      } else if (confirming) {
        if (response.status !== 202 || data.scope !== "jobs" || !data.id) throw new Error();
        activeID = data.id;
        ticket = undefined;
        selected.clear();
        sync();
        status.textContent = "";
        showHistory([data]);
        if (!data.finished) timer = setTimeout(loadHistory, 1000);
      } else preview(data);
    } catch {
      if (!current.signal.aborted) status.textContent = t(confirming ? "jobBatchUncertain" : "jobActionChanged");
    } finally {
      if (!current.signal.aborted) {
        fields.disabled = close.disabled = false;
        if (confirming) submit.disabled = true;
      }
    }
  };
  operation.onchange = reason.oninput = reset;
  open.onclick = () => start(false);
  history.onclick = () => start(true);
  close.onclick = () => dialog.close();
  dialog.oncancel = event => { if (close.disabled) event.preventDefault(); };
  dialog.onclose = () => { if (!dialog.open) { reset(); reason.value = ""; jobs = []; } };
  document.addEventListener("permissionschange", () => {
    selected.clear();
    sync();
    if (!allowed()) { bar.hidden = true; dialog.close(); }
  });
  document.addEventListener("languagechange", () => {
    sync();
    if (dialog.open && !close.disabled) {
      if (fields.hidden) {
        clearTimeout(timer);
        controller?.abort();
        void loadHistory();
      }
      else {
        for (const option of operation.options) option.textContent = label(option.value);
        reset();
      }
    }
  });
  return {update, addCheckbox};
}
