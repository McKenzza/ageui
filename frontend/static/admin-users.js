import { t } from "./i18n.js";
import { dateFormat } from "./time-zone.js";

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
    if (user.expires) details.append(node("p", t("sessionExpires") + " · " + format.format(new Date(user.expires))));
  }
  if (!user.configured && (user.registered || user.active)) {
    const action = user.active ? "revoke" : "grant";
    const button = node("button", t(user.active ? "userRevoke" : "userGrant"));
    button.type = "button";
    button.className = "settings-action";
    button.onclick = () => {
      if (confirm(button.textContent + " · " + user.name + "?")) {
        load({ name: user.name, action, revision: user.revision });
      }
    };
    details.append(button);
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
