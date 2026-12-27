import { t } from "./i18n.js";

function element(tag, value) {
  const item = document.createElement(tag);
  item.textContent = value;
  return item;
}

export function renderQueuePlan(preview, plan) {
  const ready = plan.items.filter(item => item.status === "batchReady");
  const targets = ready.flatMap(item => item.targets || []);
  const jobs = ready.reduce((sum, item) => sum + item.jobs, 0);
  const summary = element("strong", t("batchSummary", { count:ready.length, total:plan.items.length, queues:targets.length, jobs, slots:plan.affected }));
  if (plan.slots) summary.append(" → " + plan.slots * ready.length);
  preview.append(summary);
  if (plan.capacity && plan.affected >= plan.capacity / 4) {
    preview.append(element("p", t("batchWarning", { percent:Math.round(100 * plan.affected / plan.capacity) })));
  }
  const list = document.createElement("ul");
  for (const item of plan.items) {
    const row = element("li", item.node + " · " + t(item.status));
    if (item.status === "batchReady") {
      row.append(" · " + t("jobsTab") + " " + item.jobs);
      if (item.reason) row.append(" · " + item.reason);
      for (const q of item.targets || []) {
        row.append(element("div", q.name + " · " + t("nodeQueueSlots", {
          used:q.used_slots, reserved:q.reserved_slots ?? "—", total:q.total_slots,
        }) + (item.slots ? " → " + item.slots : "") + (q.state ? " · " + q.state : "")));
      }
    }
    list.append(row);
  }
  preview.append(list);
  return ready.length;
}
