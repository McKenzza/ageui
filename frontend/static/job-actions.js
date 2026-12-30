import { t } from "./i18n.js";
import { profile } from "./time-zone.js";
import { can } from "./permissions.js";
import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";

export const controls = {
  "cancel-job": ["jobCancel", "icon-stop-circle", "jobOperatorCancelHint"],
  "set-job-priority": ["jobSetPriority", "icon-adjust", "jobPriorityHint"],
  "suspend-job": ["jobOperatorSuspend", "icon-pause", "jobOperatorSuspendHint"],
  "reschedule-job": ["jobOperatorReschedule", "icon-sync", "jobOperatorRescheduleHint"],
  "resume-job": ["jobOperatorResume", "icon-play", "jobOperatorResumeHint"],
  "hold-job": ["jobOperatorHold", "icon-pause"],
  "release-job": ["jobOperatorRelease", "icon-play"],
  hold: ["jobHold", "icon-pause"],
  resume: ["jobResume", "icon-play"],
  cancel: ["jobCancel", "icon-stop-circle"],
};

function targetID(job) {
  return job.tasks ? job.id + "." + (job.tasks === "all" ? t("jobTaskAll") : job.tasks) : String(job.id);
}

export function createJobActions(refresh, openPriority) {
  const rows = document.querySelector("#jobs");
  const status = document.querySelector("#job-action-status");
  const dialog = document.querySelector("#job-cancel-confirmation");
  const form = dialog.querySelector("form");
  const description = dialog.querySelector("#job-cancel-description");
  const dialogError = dialog.querySelector("#job-cancel-error");
  const close = form.querySelector('button[type="button"]');
  const confirm = form.querySelector('button[type="submit"]');
  const pending = new Set();
  let selectedJob;
  let feedback;
  let errorKey;

  function showFeedback() {
    status.textContent = feedback ? t(feedback.key, { id: feedback.id }) : "";
    status.toggleAttribute("data-error", Boolean(feedback?.error));
    dialogError.textContent = errorKey ? t(errorKey) : "";
    if (selectedJob) {
      description.textContent = t("jobCancelDescription", { id: selectedJob.id, name: selectedJob.name || selectedJob.id });
    }
  }

  function buttonsFor(id) {
    return [...rows.querySelectorAll(`button[data-job-id="${CSS.escape(String(id))}"]`)];
  }

  async function run(job, action) {
    if (pending.has(job.id)) return;
    pending.add(job.id);
    for (const button of buttonsFor(job.id)) button.disabled = true;
    feedback = errorKey = undefined;
    showFeedback();
    try {
      const response = await fetch(`/api/jobs/${encodeURIComponent(job.id)}/actions`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action, tasks: job.tasks || undefined, name: job.name, submission_time: job.submission_time, start_time: job.start_time }),
        signal: AbortSignal.timeout(15000),
      });
      if (response.ok || response.status === 502) document.dispatchEvent(new Event("inboxchange"));
      if (response.status === 401) {
        location.replace("/login");
        return;
      }
      if (response.ok) {
        feedback = { key: "jobActionAccepted", id: targetID(job) };
        if (action === "cancel") dialog.close();
        showFeedback();
        await refresh();
      } else {
        const changed = response.status === 404 || response.status === 409;
        const uncertain = response.status === 502 && (await response.json()).code === "job_action_uncertain";
        const key = changed ? "jobActionChanged" : uncertain ? "jobActionUncertain" : "jobActionFailed";
        if (action === "cancel" && dialog.open) errorKey = key;
        else feedback = { key, id: job.id, error: true };
        if (changed || uncertain) await refresh();
      }
    } catch {
      if (action === "cancel" && dialog.open) errorKey = "jobActionUncertain";
      else feedback = { key: "jobActionUncertain", id: job.id, error: true };
      await refresh().catch(() => {});
    } finally {
      pending.delete(job.id);
      for (const button of buttonsFor(job.id)) button.disabled = false;
      showFeedback();
      if (!dialog.open && document.activeElement === document.body) {
        (buttonsFor(job.id)[0] ?? rows.closest(".table-wrap")).focus();
      }
    }
  }

  close.addEventListener("click", () => dialog.close());
  dialog.addEventListener("close", () => {
    if (!dialog.open) selectedJob = undefined;
  });
  dialog.addEventListener("cancel", event => {
    if (confirm.disabled) event.preventDefault();
  });
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (!selectedJob || !dialog.open || confirm.disabled) return;
    confirm.disabled = close.disabled = true;
    try {
      await run(selectedJob, "cancel");
    } finally {
      confirm.disabled = close.disabled = false;
    }
  });
  document.addEventListener("languagechange", showFeedback);

  const picker = document.querySelector("#job-task-selection");
  const taskForm = picker.querySelector("form");
  const { tasks, entire } = taskForm.elements;
  const next = picker.querySelector('[type="submit"]');
  const back = picker.querySelector('[type="button"]');
  back.onclick = () => picker.close();
  function checkSelection() {
    tasks.disabled = entire.checked;
    next.disabled = !entire.checked && !tasks.validity.valid;
  }
  tasks.oninput = entire.onchange = checkSelection;

  function selectTasks(job, action, own) {
    const title = picker.querySelector("h2");
    const target = picker.querySelector("p");
    const label = controls[action][0];
    title.dataset.i18n = label;
    title.textContent = t(label);
    target.textContent = ["#" + targetID(job), job.owner, job.name].filter(Boolean).join(" · ");
    const options = tasks.closest("div");
    options.hidden = false;
    entire.checked = false;
    tasks.value = /^[1-9][0-9]*$/.test(job.tasks) ? job.tasks : "";
    next.dataset.i18n = "adminPreview";
    next.textContent = t("adminPreview");
    checkSelection();
    picker.showModal();
    tasks.focus();
    let selection;
    taskForm.onsubmit = event => {
      event.preventDefault();
      if (!picker.open || next.disabled) return;
      if (selection) {
        picker.close();
        void run(selection, action);
        return;
      }
      selection = {...job, sourceTasks:job.tasks, tasks:entire.checked ? "all" : tasks.value};
      if (!own) {
        picker.close();
        void operatorRequest(selection, action);
        return;
      }
      options.hidden = true;
      target.textContent = "#" + targetID(selection) + " · " + job.name;
      next.dataset.i18n = label;
      next.textContent = t(label);
      back.focus();
    };
  }
  document.addEventListener("permissionschange", () => picker.close());

  const operator = document.querySelector("#job-operator-confirmation");
  const apply = operator.querySelector('[type="submit"]');
  const dismiss = operator.querySelector('[type="button"]');
  const message = operator.querySelector('[role="status"]');
  const reason = operator.querySelector("#job-cancel-reason input");
  reason.oninput = () => { apply.disabled = !reason.value.trim(); };
  let preview, timer;
  function showMessage(key) {
    message.dataset.i18n = key;
    message.textContent = t(key);
  }
  function clearPreview() {
    clearTimeout(timer);
    preview?.controller.abort();
    preview = undefined;
    apply.disabled = true;
  }
  dismiss.onclick = () => operator.close();
  operator.onclose = () => { if (!operator.open) { clearPreview(); reason.value = ""; } };
  operator.oncancel = event => { if (dismiss.disabled) event.preventDefault(); };
  document.addEventListener("permissionschange", () => {
    if ((!can("jobs.manage.all") || (preview?.action === "cancel-job" && !profile?.adminJobCancel)) && !dismiss.disabled) operator.close();
  });

  async function operatorRequest(job, action, confirming = false) {
    if (!can("jobs.manage.all")) return;
    const deleting = action === "cancel-job";
    if (deleting && !profile?.adminJobCancel) return;
    const execution = (deleting && ["running", "suspended"].includes(job.status)) || action === "suspend-job" || action === "resume-job" || action === "reschedule-job";
    if (!confirming) {
      clearPreview();
      preview = { job, action, controller: new AbortController() };
      for (const el of [operator.querySelector("h2"), apply]) {
        el.dataset.i18n = controls[action][0];
        el.textContent = t(el.dataset.i18n);
      }
      const hint = operator.querySelector(".job-operator-hint");
      hint.dataset.i18n = controls[action][2] || "jobOperatorHint";
      hint.textContent = t(hint.dataset.i18n);
      const target = ["#" + targetID(job), job.owner, job.name];
      if (action === "set-job-priority") target.push(job.before + " → " + job.after);
      if (execution) target.push(job.queue + "@" + job.node, job.start_time);
      if (deleting && job.reason) target.push(job.reason);
      operator.querySelector(".job-operator-target").textContent = target.join(" · ");
      const entering = deleting && !job.reason;
      reason.closest("label").hidden = reason.disabled = !entering;
      reason.value = "";
      if (!operator.open) operator.showModal();
      if (entering) {
        apply.dataset.i18n = "adminPreview";
        apply.textContent = t("adminPreview");
        delete message.dataset.i18n;
        message.textContent = "";
        reason.focus();
        return;
      }
      if (deleting) dismiss.focus();
    }
    const current = preview;
    clearTimeout(timer);
    apply.disabled = true;
    dismiss.disabled = confirming;
    showMessage("catalogLoading");
    const body = new URLSearchParams({action, id:job.id, owner:job.owner, name:job.name});
    if (execution) body.set("start_time", job.start_time);
    else body.set("submission_time", job.submission_time);
    if (action === "set-job-priority") {
      body.set("before", job.before);
      body.set("after", job.after);
    }
    if (job.tasks) {
      body.set("tasks", job.tasks);
      body.set("source_tasks", job.sourceTasks);
    }
    if (deleting) body.set("reason", job.reason);
    if (confirming) body.set("confirmation", current.ticket);
    try {
      const signal = AbortSignal.any([current.controller.signal, AbortSignal.timeout(23000)]);
      const response = await fetch("/api/admin/actions/" + (confirming ? "confirm" : "preview"), {method:"POST", body, signal});
      if (preview !== current || !operator.open) return;
      if (response.status === 401) return location.replace("/login");
      if (!response.ok) {
        showMessage(response.status === 403 ? "accessDenied" : response.status === 409 ? "jobOperatorRetry" :
          confirming ? "jobActionUncertain" : "jobActionFailed");
        if (response.status === 409 || (confirming && response.status === 502)) await refresh();
        return;
      }
      if (confirming) {
        if (deleting && response.status === 200 && (await response.json()).notified === false) {
          showMessage("jobCancelNoticeFailed");
          await refresh();
          return;
        }
        if (response.status !== 204) throw new Error();
        operator.close();
        if (action === "set-job-priority") document.querySelector("#job-details").close();
        feedback = {key:"jobActionAccepted", id:targetID(job)};
        showFeedback();
        await refresh();
        return;
      }
      const plan = await response.json();
      if (preview !== current || !operator.open) return;
      if (!plan.confirmation || plan.action !== action || plan.id !== job.id || plan.name !== job.name ||
          plan.owner !== job.owner || plan.status !== job.status) throw new Error();
      if (execution ? plan.start_time !== job.start_time || plan.queue !== job.queue || plan.node !== job.node :
          plan.submission_time !== job.submission_time) throw new Error();
      if (action === "set-job-priority" && (plan.before !== job.before || plan.after !== job.after)) throw new Error();
      if (deleting && plan.reason !== job.reason) throw new Error();
      if (job.tasks) {
        if (plan.source_tasks !== job.sourceTasks || plan.tasks !== job.tasks || !Number.isInteger(plan.task_count) || plan.task_count < 1) throw new Error();
        operator.querySelector(".job-operator-target").append(" · " + t("jobTaskCount", {count:plan.task_count}));
      }
      current.ticket = plan.confirmation;
      delete message.dataset.i18n;
      message.textContent = "";
      apply.disabled = false;
      timer = setTimeout(() => { apply.disabled = true; showMessage("adminChanged"); }, 60000);
    } catch {
      if (preview === current) showMessage(confirming ? "jobActionUncertain" : "jobActionFailed");
    } finally {
      if (preview === current || !operator.open) dismiss.disabled = false;
    }
  }

  operator.querySelector("form").onsubmit = event => {
    event.preventDefault();
    if (!operator.open || apply.disabled || !preview) return;
    if (!reason.disabled && reason.value.trim()) {
      void operatorRequest({...preview.job, reason:reason.value.trim()}, preview.action);
    } else if (preview.ticket) void operatorRequest(preview.job, preview.action, true);
  };

  function closeMenu() {
    rows.querySelector(".job-actions-menu:popover-open")?.hidePopover();
  }
  window.addEventListener("resize", closeMenu);
  document.addEventListener("scroll", closeMenu, true);

  function actionMenu(group, job) {
    const trigger = document.createElement("button");
    trigger.className = "icon-button job-actions-trigger";
    trigger.type = "button";
    trigger.textContent = "⋮";
    trigger.dataset.jobId = job.id;
    trigger.disabled = pending.has(job.id);
    trigger.setAttribute("aria-label", t("jobActions") + " · #" + targetID(job));
    attachTooltip(trigger, { label:t("jobActions") });
    const menu = document.createElement("div");
    menu.popover = "auto";
    menu.className = "job-actions-menu";
    trigger.popoverTargetElement = menu;
    group.append(trigger, menu);
    trigger.onclick = event => event.stopPropagation();
    menu.ontoggle = () => {
      if (!menu.matches(":popover-open")) return;
      dismissTooltipWithin(rows);
      const rect = trigger.getBoundingClientRect();
      menu.style.left = Math.max(8, Math.min(innerWidth - menu.offsetWidth - 8, rect.right - menu.offsetWidth)) + "px";
      menu.style.top = Math.max(8, rect.bottom + menu.offsetHeight + 8 < innerHeight ? rect.bottom + 4 : rect.top - menu.offsetHeight - 4) + "px";
      menu.firstElementChild.focus({preventScroll:true});
    };
    return { menu, toggle: trigger };
  }

  return (job, own) => {
    if (job.deleting) return "";
    const actions = [];
    if (own) {
      if (["pending", "held"].includes(job.status) && typeof job.user_hold === "boolean") {
        actions.push(job.user_hold ? "resume" : "hold");
      }
      actions.push("cancel");
    } else {
      if (!job.name || !job.owner) return "";
      if (job.submission_time && ["pending", "held"].includes(job.status)) {
        if (job.status === "pending" || typeof job.operator_hold === "boolean") actions.push(job.operator_hold ? "release-job" : "hold-job");
        if (!job.tasks) actions.push("set-job-priority");
      } else if (job.start_time && job.queue && job.node &&
          ((job.status === "running" && job.execution_action === "suspend-job") ||
           (job.status === "suspended" && job.execution_action === "resume-job"))) {
        actions.push(job.execution_action);
        if (job.status === "running" && job.can_reschedule === true) actions.push("reschedule-job");
      } else if (!(profile?.adminJobCancel && job.status === "error" && job.submission_time && !job.start_time)) {
        return "";
      }
      if (profile?.adminJobCancel) actions.push("cancel-job");
    }
    if (!actions.length || (job.tasks && !job.start_time && !job.submission_time)) return "";
    const group = document.createElement("div");
    group.className = "job-actions";
    const { menu, toggle } = actions.length > 1 ? actionMenu(group, job) : {};
    for (const action of actions) {
      const [label, iconClass] = controls[action];
      const button = document.createElement("button");
      button.type = "button";
      button.className = "job-action-button";
      button.dataset.jobId = job.id;
      button.dataset.action = action;
      button.disabled = pending.has(job.id);
      button.setAttribute("aria-label", t(label));
      const icon = document.createElement("span");
      icon.classList.add("semantic-icon", iconClass);
      icon.setAttribute("aria-hidden", "true");
      button.append(icon);
      if (menu) button.append(t(label));
      else {
        button.classList.add("icon-button", "job-direct-action");
        button.setAttribute("aria-label", t(label) + " · #" + targetID(job));
        attachTooltip(button, { label: t(label) });
      }
      button.addEventListener("click", event => {
        event.stopPropagation();
        const trigger = toggle ?? button;
        menu?.hidePopover();
        trigger.focus({preventScroll:true});
        if (job.tasks) {
          selectTasks(job, action, own);
          return;
        }
        if (action === "set-job-priority") {
          void openPriority(job, trigger, (before, after) => operatorRequest({...job, before, after}, action));
          return;
        }
        if (!own) {
          void operatorRequest(job, action);
          return;
        }
        if (action !== "cancel") {
          void run(job, action);
          return;
        }
        selectedJob = job;
        errorKey = undefined;
        showFeedback();
        dismissTooltipWithin(rows);
        dialog.showModal();
      });
      (menu ?? group).append(button);
    }
    return group;
  };
}
