import { t } from "./i18n.js";
import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";

const controls = {
  hold: ["jobHold", "icon-pause"],
  resume: ["jobResume", "icon-play"],
  cancel: ["jobCancel", "icon-stop-circle"],
};

export function createJobActions(refresh) {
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
        body: JSON.stringify({ action, name: job.name, submission_time: job.submission_time, start_time: job.start_time }),
        signal: AbortSignal.timeout(15000),
      });
      if (response.ok || response.status === 502) document.dispatchEvent(new Event("inboxchange"));
      if (response.status === 401) {
        location.replace("/login");
        return;
      }
      if (response.ok) {
        feedback = { key: "jobActionAccepted", id: job.id };
        if (action === "cancel") dialog.close();
        showFeedback();
        await refresh();
      } else {
        const changed = response.status === 404 || response.status === 409;
        const key = changed ? "jobActionChanged" : "jobActionFailed";
        if (action === "cancel") errorKey = key;
        else feedback = { key, id: job.id, error: true };
        if (changed) await refresh();
      }
    } catch {
      if (action === "cancel" && dialog.open) errorKey = "jobActionFailed";
      else feedback = { key: "jobActionFailed", id: job.id, error: true };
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

  return job => {
    const group = document.createElement("div");
    group.className = "job-actions";
    if (job.deleting) return group;
    const actions = ["cancel"];
    if (["pending", "held"].includes(job.status) && typeof job.user_hold === "boolean") {
      actions.unshift(job.user_hold ? "resume" : "hold");
    }
    for (const action of actions) {
      const [label, iconClass] = controls[action];
      const button = document.createElement("button");
      button.type = "button";
      button.className = "icon-button job-action-button";
      button.dataset.jobId = job.id;
      button.dataset.action = action;
      button.disabled = pending.has(job.id);
      button.setAttribute("aria-label", t(label));
      const icon = document.createElement("span");
      icon.classList.add("semantic-icon", iconClass);
      icon.setAttribute("aria-hidden", "true");
      button.append(icon);
      attachTooltip(button, { label: t(label) });
      button.addEventListener("click", event => {
        event.stopPropagation();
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
      group.append(button);
    }
    return group;
  };
}
