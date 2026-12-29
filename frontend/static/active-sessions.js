import { attachTooltip } from "./tooltip.js";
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

function showAction(container, target, revoke, name, own) {
  const bulk = target === "others";
  const label = bulk ? (own ? "endOthers" : "endAllSessions") : "endSession";
  const prompt = bulk ? (own ? "confirmEndOthers" : "confirmEndAllSessions") : "confirmEndSession";
  const button = action(label, () => {
    const cancel = action("cancel", () => {
      container.replaceChildren(button);
      button.focus();
    });
    const confirm = action(label, () => revoke(target));
    confirm.classList.add("end-session");
    const question = name ? name + " · " + t(prompt) : t(prompt);
    container.replaceChildren(element("span", question), cancel, confirm);
    cancel.focus();
  });
  button.classList.add("end-session");
  container.append(button);
}

function render(list, items, revoke, name) {
  const own = items.some(item => item.current);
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
      showAction(row, item.id, revoke, name, own);
      card.append(row);
    }
    list.append(card);
  }
  if (items.length > (own ? 1 : 0)) {
    const row = element("li", "", "session-actions");
    showAction(row, "others", revoke, name, own);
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
    const current = items.find(item => item.current)?.id;
    if (!current) throw new Error("Missing current session");
    render(list, items, target => loadSessions(new URLSearchParams({ current, target })));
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

export function adminSessionPanel(name) {
  const section = element("section", "", "user-sessions");
  const message = element("p");
  message.setAttribute("role", "status");
  const cards = element("ul");
  const header = element("div", "", "user-sessions-header");
  const refresh = element("button", "", "icon-button");
  refresh.type = "button";
  refresh.setAttribute("aria-label", t("refreshNow"));
  const icon = element("span", "", "semantic-icon icon-sync");
  icon.setAttribute("aria-hidden", "true");
  refresh.append(icon);
  attachTooltip(refresh);
  refresh.onclick = () => load();
  header.append(element("h3", t("activeSessions")), refresh);
  const url = "/api/admin/sessions";
  let request = 0;

  async function load(body) {
    const id = ++request;
    const active = () => id === request && section.isConnected;
    refresh.disabled = true;
    message.textContent = t("sessionsLoading");
    cards.replaceChildren();
    try {
      if (body) {
        const response = await fetch(url, { method: "POST", body, signal: AbortSignal.timeout(10000) });
        if (!response.ok) throw new Error();
        if (!active()) return;
      }
      const response = await fetch(url + "?" + new URLSearchParams({ name }),
        { cache: "no-store", signal: AbortSignal.timeout(10000) });
      if (!response.ok) throw new Error();
      const { current, sessions } = await response.json();
      if (!active()) return;
      if (!current || !Array.isArray(sessions)) throw new Error();
      render(cards, sessions, target => load(new URLSearchParams({ name, current, target })), name);
      message.textContent = !sessions.length ? t("noActiveSessions") : body ? t("sessionsEnded") : "";
    } catch {
      if (active()) {
        cards.replaceChildren();
        message.textContent = t("sessionsFailed");
      }
    } finally {
      if (active()) refresh.disabled = false;
    }
  }

  section.append(header, message, cards);
  load();
  return section;
}
