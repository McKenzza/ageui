import { t } from "./i18n.js";
import { dateFormat } from "./time-zone.js";

const list = document.querySelector("#session-list");
const status = document.querySelector("#sessions-status");
const reload = document.querySelector("#reload-sessions");
const endpoint = "/api/profile/sessions";
let revision = 0;

function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text) node.textContent = text;
  if (className) node.className = className;
  return node;
}

function action(label, callback) {
  const button = element("button", t(label), "settings-action");
  button.type = "button";
  button.addEventListener("click", callback);
  return button;
}

function showAction(container, current, target) {
  const all = target === "others";
  const button = action(all ? "endOthers" : "endSession", () => {
    const cancel = action("cancel", () => {
      container.replaceChildren(button);
      button.focus();
    });
    const confirm = action("endSession", () => loadSessions(new URLSearchParams({ current, target })));
    confirm.classList.add("end-session");
    container.replaceChildren(element("span", t(all ? "confirmEndOthers" : "confirmEndSession")), cancel, confirm);
    cancel.focus();
  });
  button.classList.add("end-session");
  container.append(button);
}

function render(items) {
  const current = items.find(item => item.current)?.id;
  if (!current) throw new Error("Missing current session");
  const format = dateFormat(document.documentElement.lang, { dateStyle: "medium", timeStyle: "short" });
  for (const item of items) {
    const card = element("li", "", "session-card");
    const header = element("div", "", "session-header");
    header.append(element("strong", item.device || t("unknownDevice")));
    if (item.current) header.append(element("span", t("currentSession"), "session-current"));
    card.append(header);
    const info = [item.method?.toUpperCase(), item.ip].filter(Boolean).join(" · ");
    if (info) card.append(element("div", info, "session-info"));
    const dates = element("dl");
    for (const [label, value] of [["sessionStarted", item.started], ["sessionLast", item.last], ["sessionExpires", item.expires]]) {
      if (value) dates.append(element("dt", t(label)), element("dd", format.format(new Date(value))));
    }
    card.append(dates);
    if (!item.current) {
      const row = element("div", "", "session-actions");
      showAction(row, current, item.id);
      card.append(row);
    }
    list.append(card);
  }
  if (items.length > 1) {
    const row = element("li", "", "session-actions");
    showAction(row, current, "others");
    list.append(row);
  }
}

async function loadSessions(body) {
  const request = ++revision;
  reload.disabled = true;
  status.textContent = t("sessionsLoading");
  list.replaceChildren();
  try {
    if (body) {
      const response = await fetch(endpoint, { method: "POST", body, signal: AbortSignal.timeout(10000) });
      if (!response.ok) throw new Error("Cannot revoke session");
      document.dispatchEvent(new Event("inboxchange"));
    }
    const response = await fetch(endpoint, { signal: AbortSignal.timeout(10000) });
    if (!response.ok) throw new Error("Cannot read sessions");
    const items = await response.json();
    if (request !== revision) return;
    render(items);
    status.textContent = body ? t("sessionsEnded") : "";
  } catch {
    if (request !== revision) return;
    list.replaceChildren();
    status.textContent = t("sessionsFailed");
  } finally {
    if (request === revision) reload.disabled = false;
  }
}

export function prepareSessions() {
  void loadSessions();
}

export function clearSessions() {
  revision++;
  list.replaceChildren();
  status.textContent = "";
}

reload.addEventListener("click", prepareSessions);
