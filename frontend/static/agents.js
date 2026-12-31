import { t } from "./i18n.js";
import { dateFormat } from "./time-zone.js";
import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";

const panel = document.querySelector("#agent-status");
const list = panel.querySelector("#agent-list");
const message = panel.querySelector("p");
const button = panel.querySelector("button");
let controller, timer, report;

function add(parent, tag, text, style) {
  const node = document.createElement(tag);
  node.textContent = text;
  if (style) node.className = style;
  parent.append(node);
  return node;
}

function render() {
  const expanded = new Set([...list.querySelectorAll("details[open]")].map(node => node.dataset.origin));
  const focus = document.activeElement?.closest("#agent-list details")?.dataset.origin;
  list.replaceChildren();
  if (!report) return;
  const lang = document.documentElement.lang;
  const format = dateFormat(lang, { dateStyle: "short", timeStyle: "medium" });
  const date = seconds => seconds ? format.format(new Date(seconds * 1000)) : "—";
  const unit = (value, unit) => value.toLocaleString(lang, { style: "unit", unit, maximumFractionDigits: 1 });
  const duration = seconds => seconds >= 86400 ? unit(seconds / 86400, "day") :
    seconds >= 3600 ? unit(seconds / 3600, "hour") : seconds >= 60 ? unit(seconds / 60, "minute") : unit(seconds, "second");
  const available = value => value == null ? t("authStatus_unknown") : t(value ? "authStatus_available" : "authStatus_unavailable");
  const sourceNames = { jobs: "jobsTab", nodes: "nodesTab", usage: "agentUsage", queues: "queuesTab",
    groups: "agentGroups", roles: "agentRoles", resources: "agentResources" };
  const lines = ["Backend · " + report.instance];
  if (report.switch_at) lines.push(t("agentSwitch") + " · " + date(report.switch_at) + " · " + t("agentReason_" + report.switch_reason));
  if (report.agents.findIndex(agent => agent.selected) > 0) lines.push(t("agentWaiting"));
  message.textContent = lines.join("   /   ");
  if (!report.agents.length) {
    add(list, "p", t("agentLocal"), "panel");
    return;
  }
  for (const [index, agent] of report.agents.entries()) {
    const d = agent.details;
    const card = add(list, "details", "", "panel");
    card.dataset.origin = agent.origin;
    card.open = expanded.has(agent.origin);
    const summary = add(card, "summary", "");
    const identity = add(summary, "span", "");
    add(identity, "strong", "#" + (index + 1) + " · " + (d?.id || agent.origin));
    if (d?.id) add(identity, "small", agent.origin);
    if (agent.selected) add(identity, "span", t("agentSelected"), "agent-selected");
    const field = (label, text, state) => {
      const field = add(summary, "span", "");
      add(field, "small", label);
      add(field, "b", text, state);
    };
    const mode = d?.mode ? t("agentMode_" + d.mode) : "—";
    field(t("agentMode"), mode);
    field(t("status"), agent.issue ? t("agentIssue_" + agent.issue) : t("batchReady"), agent.issue ? "agent-bad" : "agent-ok");
    field("qmaster", available(d?.qmaster), d ? d.qmaster ? "agent-ok" : "agent-bad" : "");
    const sources = Object.values(d?.sources || {});
    const stale = sources.filter(item => item.stale).length;
    field(t("agentSnapshots"), sources.length ? (sources.length - stale) + " / " + sources.length : "—", stale ? "agent-warn" : "");
    const buffer = d?.buffer;
    const ratio = buffer?.limit > 0 ? buffer.bytes / buffer.limit : null;
    field(t("agentBuffer"), ratio === null ? "—" : ratio.toLocaleString(lang, { style: "percent", maximumFractionDigits: 2 }),
      ratio >= 0.9 ? "agent-warn" : "");
    const body = add(card, "div", "", "agent-body");
    const group = title => {
      const block = add(body, "section", "");
      add(block, "h3", title);
      return add(block, "dl", "");
    };
    const row = (section, label, value, state) => {
      add(section, "dt", label);
      add(section, "dd", value, state);
    };
    const info = group(t("systemServices"));
    row(info, t("agentChecked"), date(agent.checked_at));
    row(info, t("agentSuccess"), date(agent.last_success));
    if (agent.last_issue) row(info, t("agentLastIssue"), t("agentIssue_" + agent.last_issue) + " · " + date(agent.last_issue_at),
      agent.issue ? "agent-bad" : "");
    if (focus === agent.origin) summary.focus({ preventScroll: true });
    if (!d) continue;
    row(info, t("permissionCluster") + " / SGE_CELL", d.cluster + " / " + d.cell);
    row(info, "AgeUI / API", (d.version || "—") + " / v" + d.protocol);
    if (d.client_version) row(info, "Grid Engine", d.client_version);
    row(info, t("agentUptime"), d.uptime_seconds ? duration(d.uptime_seconds) : "—");
    row(info, "accounting", d.accounting ? t("agentAccounting_" + d.accounting) : t("authStatus_unknown"));
    if (ratio === null) {
      row(info, t("agentBuffer"), t("agentNoBuffer"));
    } else {
      const mib = bytes => (bytes / 1048576).toLocaleString(lang, { maximumFractionDigits: 3 });
      row(info, t("agentBuffer"), mib(buffer.bytes) + " / " + mib(buffer.limit) + " MiB");
      row(info, t("agentLostRecords"), buffer.lost.toLocaleString(lang), buffer.lost ? "agent-bad" : "");
    }
    const certs = group(t("inboxCertificates"));
    for (const [name, expiry] of [["ageui-agent", d.server_expires], ["Backend", d.client_expires]]) {
      const left = expiry * 1000 - Date.now();
      row(certs, name, date(expiry), left < 0 ? "agent-bad" : left < 30 * 86400000 ? "agent-warn" : "");
      if (left < 30 * 86400000) row(certs, "TLS", t(left < 0 ? "inboxExpired" : "inboxExpiring"), "agent-warn");
    }
    const grants = group(t("permissionsTitle"));
    row(grants, t("agentReads"), d.reads?.join(", ") || "—");
    const writes = d.write_actions?.length ? d.write_actions : d.writes;
    row(grants, t("agentWrites"), writes?.join(", ") || t("complexNone"));
    if (d.write_queues?.length) row(grants, t("agentWriteQueues"), d.write_queues.join(", "));
    const errors = group(t("agentRecent"));
    for (const error of d.errors || []) row(errors, error.operation, date(error.at), "agent-bad");
    if (!d.errors?.length) add(errors.parentElement, "span", "—");
    if (!Object.keys(d.intervals || {}).length) continue;
    const collectors = group(t("agentCollectors"));
    collectors.parentElement.className = "agent-sources";
    for (const [key, interval] of Object.entries(d.intervals)) {
      const src = d.sources?.[key];
      const label = t(sourceNames[key]) + " · " + duration(interval);
      const values = src?.sequence ? ["#" + src.sequence, date(src.collected_at), unit(src.duration_ms, "millisecond")] : [];
      if (src?.stale || !values.length) values.push(t(src?.sequence ? "authStatus_stale" : "authStatus_unknown"));
      row(collectors, label, values.join(" · "), src?.stale ? "agent-warn" : "");
    }
  }
}

async function refresh() {
  clearTimeout(timer);
  controller?.abort();
  const current = controller = new AbortController();
  try {
    const response = await fetch("/api/admin/agents", { signal: AbortSignal.any([current.signal, AbortSignal.timeout(10000)]) });
    if (current.signal.aborted) return;
    if (response.status === 401 || response.status === 403) {
      report = undefined;
      list.replaceChildren();
      message.textContent = t("accessDenied");
      return;
    }
    if (!response.ok) throw new Error();
    const result = await response.json();
    if (current.signal.aborted) return;
    report = result;
    render();
  } catch {
    if (current.signal.aborted) return;
    report = undefined;
    list.replaceChildren();
    message.textContent = t("systemError");
  }
  timer = setTimeout(refresh, 15000);
}

export function showAgents(active) {
  controller?.abort();
  clearTimeout(timer);
  report = undefined;
  list.replaceChildren();
  panel.hidden = !active;
  if (active) {
    message.textContent = t("catalogLoading");
    void refresh();
  } else dismissTooltipWithin(panel);
}

attachTooltip(button, { label: () => t("refreshNow") });
button.onclick = refresh;
document.addEventListener("languagechange", () => { if (!panel.hidden) render(); });
