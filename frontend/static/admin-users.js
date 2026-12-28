import { renderPermissionGroups } from "./permissions.js";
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

const preview = document.querySelector("#user-preview");

async function permissionsFor(user) {
  const response = await fetch("/api/admin/users?" + new URLSearchParams({ permissions: user.name }),
    { cache: "no-store", signal: AbortSignal.timeout(6000) });
  if (!response.ok) throw new Error();
  const data = await response.json();
  if (!data.permissions || !data.reasons || !data.changes) throw new Error();
  if (data.name !== user.name || data.revision !== user.revision || data.grid !== user.grid ||
      data.active !== user.active || data.configured !== user.configured) return null;
  return data;
}

function explanation(reason, granted) {
  const role = {
    administrator: "AgeUI · " + t("profileAdministrator"),
    manager: "Grid Engine · " + t("profileRole_manager"),
    operator: "Grid Engine · " + t("profileRole_operator"),
    user: t("profileRole_user"),
    configured: "AGEUI_ADMIN_USERS / --admin-users"
  }[reason];
  if (role) return granted ? role : t("userRequires", { source: role });
  if (reason?.includes(".")) return t("userRequires", { source: t("permission." + reason) });
  const key = {
    unknown: "profileRole_unknown", planned: "permissionPlanned", missing: "userMissing",
    denied: "userDenied", override: "userOverride", combined: "userCombined"
  }[reason];
  if (key) return t(key);
  if (reason === "clusterLists" || reason === "jobChanges") {
    return t("userRequires", { source: reason === "clusterLists" ? "--jobs-visibility=all" : "--admin-job-actions" });
  }
  return t("permissionsUnavailable");
}

function permissionPanel(user) {
  const section = document.createElement("details");
  section.className = "user-permissions";
  const content = document.createElement("div");
  section.append(node("summary", t("permissionsTitle")), content);
  let request = 0;
  section.ontoggle = async () => {
    const id = ++request;
    content.replaceChildren();
    if (!section.open) return;
    content.textContent = t("permissionsLoading");
    try {
      const data = await permissionsFor(user);
      if (request !== id || !section.isConnected) return;
      if (!data) {
        content.textContent = t("userStale");
        return;
      }
      renderPermissionGroups(content, key => data.permissions[key] === true,
        (key, granted) => explanation(data.reasons[key], granted));
    } catch {
      if (request === id) content.textContent = t("permissionsUnavailable");
    }
  };
  return section;
}

async function previewChange(user, change, title, description = "") {
  const id = ++version;
  status.textContent = t("permissionsLoading");
  try {
    const data = await permissionsFor(user);
    if (id !== version) return;
    if (!data) {
      status.textContent = t("userStale");
      return;
    }
    status.textContent = "";
    const heading = node("h2", title);
    heading.id = "user-preview-title";
    preview.replaceChildren(heading, node("strong", [user.name, description].filter(Boolean).join(" · ")));
    const changes = change.action === "extend" ? [] : Object.entries(data.changes);
    if (!changes.length) preview.append(node("p", t("userUnchanged")));
    for (const granted of [true, false]) {
      const items = changes.filter(([, value]) => value === granted);
      if (!items.length) continue;
      const ul = document.createElement("ul");
      for (const [key] of items) ul.append(node("li", t("permission." + key)));
      preview.append(node("h3", t(granted ? "userAdded" : "userRemoved")), ul);
    }
    const cancel = node("button", t("cancel"));
    const apply = node("button", title);
    cancel.className = apply.className = "settings-action";
    cancel.autofocus = true;
    cancel.onclick = () => preview.close();
    apply.onclick = () => {
      preview.close();
      if (id === version) load(change);
    };
    preview.append(cancel, apply);
    preview.showModal();
  } catch {
    if (id === version) status.textContent = t("permissionsUnavailable");
  }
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
    previewChange(user, change, submit.textContent, description);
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
      button.onclick = () => previewChange(user,
        { name: user.name, action: "revoke", revision: user.revision }, button.textContent);
      details.append(button);
    }
  } else if (!user.configured && !user.grantedAt) {
    details.append(node("p", t("usersHint")));
  }
  details.append(permissionPanel(user));
  return details;
}

async function load(change) {
  const id = ++version;
  preview.close();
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
  preview.close();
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
