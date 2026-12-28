import { t } from "./i18n.js";
import { dateFormat, timeZone, wallSeconds } from "./time-zone.js";

const panel = document.querySelector("#user-admin");
const form = panel.querySelector("form");
const search = form.querySelector("input");
const list = panel.querySelector(".user-list");
const status = panel.querySelector('[role="status"]');
let version = 0;
let query = "";

function node(tag, text) {
  const item = document.createElement(tag);
  item.textContent = text;
  return item;
}

function termForm(user) {
  const editor = document.createElement("form");
  editor.className = "user-term";
  const label = node("label", t("userTerm"));
  const select = document.createElement("select");
  const language = document.documentElement.lang;
  for (const [value, count, unit] of [["1h", 1, "hour"], ["1d", 1, "day"], ["7d", 7, "day"], ["30d", 30, "day"]]) {
    const text = new Intl.NumberFormat(language, { style: "unit", unit, unitDisplay: "long" }).format(count);
    select.add(new Option(text, value));
  }
  select.add(new Option(t("userUntil"), "custom"));
  if (!user.active) select.add(new Option(t("userPermanent"), "permanent"));
  label.append(select);
  const custom = node("label", timeZone);
  const input = document.createElement("input");
  input.type = "datetime-local";
  custom.append(input);
  custom.hidden = true;
  select.onchange = () => {
    custom.hidden = select.value !== "custom";
    input.required = !custom.hidden;
    input.setCustomValidity("");
    if (!custom.hidden) input.focus();
  };
  input.oninput = () => input.setCustomValidity("");
  const submit = node("button", t(user.active ? "userExtend" : "userGrant"));
  submit.className = "settings-action";
  editor.append(label, custom, submit);
  editor.onsubmit = event => {
    event.preventDefault();
    const change = { name: user.name, action: user.active ? "extend" : "grant", revision: user.revision };
    let description = select.selectedOptions[0].text;
    if (select.value === "custom") {
      const end = wallSeconds(input.value) * 1000;
      const minimum = user.active ? Date.parse(user.expires) : Date.now();
      if (!Number.isFinite(end) || end <= Math.max(minimum, Date.now()) || input.value.length !== 16) {
        input.setCustomValidity(t("userInvalidEnd"));
        input.reportValidity();
        return;
      }
      change.term = new Date(end).toISOString();
      description = input.value.replace("T", " ") + " · " + timeZone;
    } else if (select.value !== "permanent") {
      change.term = select.value;
      if (user.active) description = "+ " + description;
    }
    if (confirm(submit.textContent + " · " + user.name + " · " + description + "?")) load(change);
  };
  return editor;
}

function card(user) {
  const details = document.createElement("details");
  const summary = document.createElement("summary");
  const role = t(user.configured || user.active ? "profileAdministrator" : "profileRole_user");
  summary.append(node("strong", user.name), node("span", "AgeUI · " + role),
    node("span", "Grid Engine · " + t("profileRole_" + user.grid)));
  details.append(summary);
  if (user.configured) details.append(node("p", "AGEUI_ADMIN_USERS / --admin-users"));
  if (user.grantedAt) {
    const format = dateFormat(document.documentElement.lang, { dateStyle: "medium", timeStyle: "short" });
    details.append(node("p", "PostgreSQL · " + t("userGrantedBy", { name: user.grantedBy }) +
      " · " + format.format(new Date(user.grantedAt))));
    details.append(node("p", user.expires
      ? t(user.active ? "sessionExpires" : "userExpired") + " · " + format.format(new Date(user.expires)) + " · " + timeZone
      : t("userPermanent")));
  }
  if (!user.configured && (user.registered || user.active)) {
    if (!user.active || user.expires) details.append(termForm(user));
    if (user.active) {
      const button = node("button", t("userRevoke"));
      button.type = "button";
      button.className = "settings-action";
      button.onclick = () => {
        if (confirm(button.textContent + " · " + user.name + "?")) {
          load({ name: user.name, action: "revoke", revision: user.revision });
        }
      };
      details.append(button);
    }
  } else if (!user.configured && !user.grantedAt) {
    details.append(node("p", t("usersHint")));
  }
  return details;
}

async function load(change) {
  const id = ++version;
  list.replaceChildren();
  status.textContent = t("catalogLoading");
  form.querySelector("button").disabled = !!change;
  try {
    if (change) {
      const result = await fetch("/api/admin/users", {
        method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(change)
      });
      if (id !== version) return;
      if (result.status === 409) {
        status.textContent = t("userStale");
        return;
      }
      if (!result.ok) throw new Error();
    }
    const response = await fetch("/api/admin/users?" + new URLSearchParams({ q: query }), { cache: "no-store" });
    if (!response.ok) throw new Error();
    const page = await response.json();
    if (id !== version) return;
    list.replaceChildren(...page.users.map(card));
    status.textContent = page.more ? t("usersMore") : !page.users.length ? t("searchEmpty") : change ? t("userUpdated") : "";
  } catch {
    if (id === version) status.textContent = t("usersError");
  } finally {
    if (id === version) form.querySelector("button").disabled = false;
  }
}

export function showUsers(open) {
  version++;
  panel.hidden = !open;
  list.replaceChildren();
  form.reset();
  query = "";
  if (open) load();
}

form.onsubmit = event => {
  event.preventDefault();
  query = search.value.trim();
  load();
};
document.addEventListener("languagechange", () => {
  if (!panel.hidden && !form.querySelector("button").disabled) load();
});
