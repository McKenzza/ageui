import { can, canOpenAdministration, refreshPermissions, serviceCategories } from "./permissions.js";
import { canAdministerQueues } from "./queue-admin.js";
import { prepareSessions, clearSessions } from "./active-sessions.js";
import { prepareLayout, setupLayout, tabKey } from "./profile-layout.js";
import { dismissOnBackdrop } from "./dialog-backdrop.js";
import { browserZone, profile, startTabKey, saveZone, timeZone } from "./time-zone.js";
import { defaultThresholds, warningPercent, criticalPercent, setThresholds } from "./usage-meter.js";
import { t } from "./i18n.js";
import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";

const settings = document.querySelector("#settings");
const trigger = document.querySelector("#open-settings");
const menu = settings.querySelector(".settings-menu");
const closeButton = settings.querySelector("[data-close-settings]");
const panelButtons = settings.querySelectorAll("button[data-open-panel]");
const intervalButtons = [...settings.querySelectorAll("[data-interval]")];
const intervalLabel = settings.querySelector("#current-interval");
const intervalKey = "ageui.refreshInterval";
let interval = "60";
let activeButton;
let activePanel;

try {
  const saved = localStorage.getItem(intervalKey);
  if (intervalButtons.some(button => button.dataset.interval === saved)) interval = saved;
} catch {
  // The interval can still be changed for the current page.
}

export function refreshInterval() {
  return Number(interval);
}

function showInterval() {
  for (const button of intervalButtons) {
    const current = button.dataset.interval === interval;
    button.setAttribute("aria-current", String(current));
    if (current) intervalLabel.textContent = t(button.dataset.i18n);
  }
}

function closePanel(restoreFocus = true) {
  if (!activePanel) return;
  if (activePanel.id === "sessions-panel") clearSessions();
  if (activePanel.id === "email-panel") {
    stopSMTPStatus?.();
    dismissTooltipWithin(activePanel);
  }
  activePanel.hidden = true;
  activeButton.setAttribute("aria-expanded", "false");
  menu.hidden = false;
  settings.setAttribute("aria-labelledby", "settings-heading");
  if (restoreFocus) activeButton.focus();
  activePanel = undefined;
  activeButton = undefined;
}

function openPanel(button) {
  const wasOpen = activeButton === button;
  closePanel(false);
  if (wasOpen) return;

  activeButton = button;
  activePanel = document.getElementById(button.getAttribute("aria-controls"));
  activePanel.hidden = false;
  menu.hidden = true;
  settings.setAttribute("aria-labelledby", activePanel.getAttribute("aria-labelledby"));
  button.setAttribute("aria-expanded", "true");
  if (activeButton.dataset.openPanel === "thresholds") fillThresholds(warningPercent, criticalPercent);
  if (activeButton.dataset.openPanel === "permissions") {
    document.querySelector("#permissions-list").scrollTop = 0;
    void refreshPermissions();
  }
  if (activeButton.dataset.openPanel === "sessions") prepareSessions();
  if (activeButton.dataset.openPanel === "email") startSMTPStatus();
  if (activeButton.dataset.openPanel === "layout") prepareLayout();
  if (activeButton.dataset.openPanel === "timezone") prepareZones();
  const search = activePanel.querySelector(".language-search input");
  if (search) {
    search.value = "";
    search.dispatchEvent(new Event("input"));
  }
  (search ?? activePanel.querySelector('[aria-current="true"]') ?? activePanel.querySelector("input[type=number]:enabled") ?? activePanel.querySelector("[data-back-settings]")).focus();
}

setupLayout(() => { if (activePanel?.id === "layout-panel") closePanel(); });
for (const button of panelButtons) button.addEventListener("click", () => openPanel(button));
for (const button of settings.querySelectorAll("[data-back-settings]")) {
  button.addEventListener("click", () => closePanel());
}

for (const button of intervalButtons) {
  button.addEventListener("click", () => {
    interval = button.dataset.interval;
    try {
      localStorage.setItem(intervalKey, interval);
    } catch {
      // The new interval still applies.
    }
    showInterval();
    closePanel();
    document.dispatchEvent(new Event("refreshintervalchange"));
  });
}

const startPanel = settings.querySelector("#start-tab-panel");
const startError = startPanel.querySelector('[role="alert"]');
const startLabel = settings.querySelector("#current-start-tab");
settings.querySelector('[data-open-panel="start-tab"]').disabled = !profile;
for (const tab of document.querySelectorAll(".cluster-nav button[aria-pressed]")) {
  if (tab.hidden) continue;
  const button = startPanel.querySelector("[data-start-tab]").cloneNode(false);
  button.dataset.i18n = tab.querySelector("[data-i18n]").dataset.i18n;
  button.dataset.startTab = tabKey(tab);
  button.textContent = t(button.dataset.i18n);
  startPanel.append(button);
}
const startOptions = [...startPanel.querySelectorAll("[data-start-tab]")];

function showStartTab() {
  const current = startOptions.find(item => item.dataset.startTab === profile?.startTab) ?? startOptions[0];
  for (const item of startOptions) item.setAttribute("aria-current", String(item === current));
  startLabel.textContent = t(current.dataset.i18n);
}

showStartTab();
startPanel.addEventListener("click", async event => {
  const button = event.target.closest("[data-start-tab]");
  if (!button || !profile || startPanel.hasAttribute("aria-busy")) return;
  const startTab = button.dataset.startTab;
  startError.hidden = true;
  startPanel.setAttribute("aria-busy", "true");
  try {
    if (profile.persistent) {
      const response = await fetch("/api/profile", {
        method: "POST", body: new URLSearchParams({ user: profile.user, startTab }),
        signal: AbortSignal.timeout(5000),
      });
      if (!response.ok) throw new Error("Profile update failed");
    } else {
      localStorage.setItem(startTabKey(profile), startTab);
    }
    profile.startTab = startTab;
    showStartTab();
    if (activePanel === startPanel) closePanel();
  } catch {
    startError.hidden = false;
  } finally {
    startPanel.removeAttribute("aria-busy");
  }
});

document.addEventListener("languagechange", () => {
  showInterval();
  showStartTab();
  if (activeButton?.dataset.openPanel === "language") closePanel();
});

dismissOnBackdrop(settings);
trigger.addEventListener("click", () => {
  closePanel(false);
  trigger.focus();
  settings.showModal();
});
function showAdministration(detail) {
  settings.close();
  document.dispatchEvent(new CustomEvent("openadministration", { detail }));
}

const admin = settings.querySelector('[data-open-panel="administration"]');
admin.addEventListener("click", event => {
  if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey || event.button) return;
  event.preventDefault();
  if (!admin.hidden) showAdministration({});
});
const manageQueue = document.querySelector("#manage-queue");
attachTooltip(manageQueue);
manageQueue.onclick = () => {
  const details = document.querySelector("#queue-details");
  const name = details.dataset.object;
  if (!details.open || !name || admin.hidden || !canAdministerQueues()) return;
  details.close("administration");
  showAdministration({ queue: name });
};
document.querySelector("#manage-node").addEventListener("click", () => {
  const details = document.querySelector("#node-details");
  if (!details.open || !details.dataset.object || admin.hidden || !can("nodes.manage")) return;
  details.close();
  showAdministration({ node: details.dataset.object });
});
closeButton.addEventListener("click", () => settings.close());
settings.addEventListener("close", () => {
  if (!settings.open) closePanel(false);
});
settings.addEventListener("cancel", event => {
  if (!activePanel) return;
  event.preventDefault();
  closePanel();
});

showInterval();

const zonePicker = document.querySelector("#profile-timezone");
const zoneError = document.querySelector("#profile-timezone-error");
const zoneSearch = document.querySelector("#timezone-panel input");
const zoneEmpty = document.querySelector("#timezone-panel .language-empty");
document.querySelector("#current-timezone").textContent = timeZone.replaceAll("_", " ");

function prepareZones() {
  if (!zonePicker.childElementCount) {
    const zones = new Set([browserZone, timeZone, ...(Intl.supportedValuesOf?.("timeZone") ?? [])]);
    zones.delete("UTC");
    const selected = profile?.timezone || "";
    zones.delete(selected);
    for (const zone of new Set(["", selected, "UTC", ...[...zones].sort()])) {
      const row = document.createElement("li");
      const button = document.createElement("button");
      button.type = "button";
      button.value = zone;
      button.textContent = zone.replaceAll("_", " ");
      button.setAttribute("aria-current", String(zone === selected));
      row.append(button);
      zonePicker.append(row);
    }
  }
  zonePicker.querySelector("button").textContent = t("browserZone", { zone: browserZone });
  zoneError.hidden = !!profile;
  zonePicker.inert = !profile || zonePicker.hasAttribute("aria-busy");
}

zoneSearch.addEventListener("input", () => {
  const query = zoneSearch.value.trim().toLowerCase().replaceAll("_", " ");
  let matches = 0;
  for (const row of zonePicker.children) {
    row.hidden = !row.textContent.toLowerCase().replaceAll("_", " ").includes(query);
    if (!row.hidden) matches++;
  }
  zoneEmpty.hidden = matches > 0;
  zonePicker.scrollTop = 0;
});

zonePicker.addEventListener("click", async event => {
  const button = event.target.closest("button");
  if (!button || zonePicker.inert) return;
  if (button.value === profile.timezone) {
    closePanel();
    return;
  }
  zonePicker.inert = true;
  zonePicker.setAttribute("aria-busy", "true");
  try {
    await saveZone(button.value);
    location.reload();
  } catch {
    zonePicker.removeAttribute("aria-busy");
    zonePicker.inert = false;
    zoneError.hidden = false;
    button.focus();
  }
});

const thresholds = document.querySelector("#usage-thresholds");
const { warning, critical } = thresholds.elements;
const preview = thresholds.querySelector(".threshold-preview");
const invalid = thresholds.querySelector('[role="alert"]');
const temporary = thresholds.querySelector('[role="status"]');
const thresholdKey = profile && "ageui.thresholds." + profile.user;
try {
  const saved = thresholdKey && JSON.parse(localStorage.getItem(thresholdKey));
  if (saved) setThresholds(saved.warning, saved.critical);
} catch {
  // Keep the defaults if browser storage is unavailable or malformed.
}

function showThresholds() {
  document.querySelector("#current-thresholds").textContent = warningPercent + "% / " + criticalPercent + "%";
}

function previewThresholds() {
  const ordered = warning.valueAsNumber < critical.valueAsNumber;
  const valid = warning.validity.valid && critical.validity.valid;
  invalid.hidden = ordered || !valid;
  preview.hidden = !ordered || !valid;
  preview.style.setProperty("--warning-at", warning.value + "%");
  preview.style.setProperty("--critical-at", critical.value + "%");
}

function fillThresholds(low, high) {
  warning.value = low;
  critical.value = high;
  temporary.hidden = true;
  previewThresholds();
}

showThresholds();
thresholds.addEventListener("input", previewThresholds);
thresholds.querySelector('button[type="button"]').addEventListener("click", () => {
  fillThresholds(defaultThresholds.warning, defaultThresholds.critical);
});
thresholds.addEventListener("submit", event => {
  event.preventDefault();
  const values = { warning: warning.valueAsNumber, critical: critical.valueAsNumber };
  if (!setThresholds(values.warning, values.critical)) {
    previewThresholds();
    warning.focus();
    return;
  }
  showThresholds();
  document.dispatchEvent(new Event("thresholdchange"));
  try {
    if (thresholdKey) localStorage.setItem(thresholdKey, JSON.stringify(values));
    temporary.hidden = Boolean(thresholdKey);
  } catch {
    temporary.hidden = false;
  }
  if (temporary.hidden) closePanel();
});

const compactMode = document.querySelector("#compact-mode");
const densityError = settings.querySelector(".density-error");
const densityKey = profile && "ageui.compact." + JSON.stringify([profile.cluster, profile.user]);

function setCompact(enabled) {
  compactMode.checked = enabled;
  document.documentElement.classList.toggle("compact", enabled);
}

compactMode.disabled = !profile;
if (profile) {
  try {
    setCompact(profile.persistent ? profile.compact === true : localStorage.getItem(densityKey) === "1");
  } catch {
    setCompact(false);
  }
}

compactMode.addEventListener("change", async () => {
  const enabled = compactMode.checked;
  const compact = enabled ? "1" : "0";
  densityError.hidden = true;
  compactMode.disabled = true;
  setCompact(enabled);
  try {
    if (profile.persistent) {
      const response = await fetch("/api/profile", {
        method: "POST", body: new URLSearchParams({ user: profile.user, compact }),
        signal: AbortSignal.timeout(5000),
      });
      if (!response.ok) throw new Error("Profile update failed");
    } else {
      localStorage.setItem(densityKey, compact);
    }
  } catch {
    setCompact(!enabled);
    densityError.hidden = false;
  } finally {
    compactMode.disabled = false;
  }
});

let stopSMTPStatus;
const smtpDot = settings.querySelector("#smtp-dot");
const refreshSMTPTooltip = attachTooltip(smtpDot, {
  label: "SMTP", content: () => smtpDot.getAttribute("aria-description"), onClick: true,
});

function startSMTPStatus() {
  const controller = new AbortController();
  const { signal } = controller;
  let state = { status: "checking" }, timer;
  function renderStatus() {
    const status = state?.status || "unknown";
    smtpDot.dataset.status = status;
    const label = t("authStatus_" + status);
    settings.querySelector("#smtp-state").textContent = label;
    const measured = state?.checked_at && ["available", "slow"].includes(status);
    settings.querySelector("#smtp-latency").textContent = measured ? t("smtpLatency", { ms: state.latency_ms }) : "";
    let text = label;
    if (state?.checked_at) {
      const time = new Intl.DateTimeFormat(document.documentElement.lang, {
        timeZone, dateStyle: "short", timeStyle: "medium",
      }).format(new Date(state.checked_at));
      text += "\n" + t("authChecked", { time, ms: state.latency_ms });
    }
    smtpDot.setAttribute("aria-description", text);
    refreshSMTPTooltip();
  }
  async function poll() {
    try {
      const response = await fetch("/api/profile/email/status", {
        cache: "no-store", signal: AbortSignal.any([signal, AbortSignal.timeout(6000)]),
      });
      state = response.ok ? await response.json() : null;
    } catch {
      state = null;
    }
    if (signal.aborted) return;
    renderStatus();
    timer = setTimeout(poll, state?.status === "checking" ? 6000 : 60000);
  }
  stopSMTPStatus = () => {
    controller.abort();
    clearTimeout(timer);
  };
  document.addEventListener("languagechange", renderStatus, { signal });
  renderStatus();
  void poll();
}

function showRoles() {
  manageQueue.hidden = !canAdministerQueues();
  if (profile?.role) {
    const badge = settings.querySelector("#profile-role");
    const key = ["manager", "operator", "user"].includes(profile.role) ? profile.role : "unknown";
    badge.dataset.i18n = "profileRole_" + key;
    badge.textContent = t(badge.dataset.i18n);
    settings.querySelector("#profile-grid-role").hidden = false;
  }
  settings.querySelector("#profile-admin-role").hidden = !profile?.ageuiAdmin;
  const sources = settings.querySelector("#profile-role-sources");
  sources.replaceChildren();
  function addSource(source, roles) {
    const badge = document.createElement("span");
    badge.className = "profile-role";
    badge.textContent = source + " · " + roles.map(title).join(", ");
    sources.append(badge);
  }
  const title = role => role === "administrator" ? t("profileAdministrator") : role === "user" ? t("profileRole_user") : role;
  if (profile?.directRoles?.length) addSource(t("mappingDirect"), profile.directRoles);
  for (const rule of profile?.mappedRoles || []) addSource(rule.source + " · " + rule.name, rule.roles);
  admin.hidden = !canOpenAdministration();
}
showRoles();
document.addEventListener("permissionschange", showRoles);
document.addEventListener("languagechange", showRoles);

if (profile?.profileEmail) {
  const email = settings.querySelector("#profile-email");
  email.querySelector("bdi").textContent = profile.profileEmail;
  email.hidden = false;
}

if (profile?.email) {
  const { address, source } = profile.email;
  const send = settings.querySelector("#test-email");
  const status = settings.querySelector("#email-status");
  settings.querySelector('[data-open-panel="email"]').hidden = false;
  let message = address ? "" : "emailMissing";
  function renderEmail() {
    const label = source === "template" ? t("emailTemplate") : source?.toUpperCase();
    settings.querySelector("#email-address").textContent = address ? `${address} (${label})` : "";
    send.disabled = !address || message === "emailSending";
    status.textContent = message ? t(message) : "";
  }
  renderEmail();
  document.addEventListener("languagechange", renderEmail);
  send.addEventListener("click", async () => {
    message = "emailSending";
    renderEmail();
    try {
      const response = await fetch("/api/profile/email/test", {
        headers: { "Accept-Language": document.documentElement.lang },
        method: "POST", body: new URLSearchParams({ user: profile.user }),
        signal: AbortSignal.timeout(19000),
      });
      message = ({ 204: "emailAccepted", 409: "emailMissing", 429: "emailLimited" })[response.status] || "emailFailed";
    } catch {
      message = "emailFailed";
    }
    renderEmail();
  });
}

if (profile?.persistent && (!profile.permissions || can("notifications.own"))) {
  settings.querySelector('[data-open-panel="inbox-settings"]').hidden = false;
  setupDeliveryChannels();
} else if (profile?.email) {
  settings.querySelector("#email-db-required").hidden = false;
}

function setupDeliveryChannels() {
  const table = settings.querySelector("#delivery-channels");
  const hint = settings.querySelector("#channel-hint");
  const status = settings.querySelector("#channel-status");
  const channels = [
    { key: "inboxNotifications", heading: "channel-inbox" },
    { key: "notifications", heading: "channel-email" },
  ];
  const events = [
    ["started", "notifyStarted"], ["succeeded", "notifySucceeded"], ["failed", "notifyFailed"],
    ["errorState", "notifyErrorState"], ["held", "held"], ["suspended", "suspended"],
    ["resumed", "notifyResumed"], ["actions", "notifyActions"],
    ["waitMinutes", "notifyWait", 30], ["runMinutes", "notifyRun", 1440],
    [null, "notifyFavNodes"],
    ["favoriteNodeAvailability", "notifyAvailability"], ["favoriteNodeLoad", "notifyLoad"],
    ["favoriteNodeSlots", "notifySlots"],
    [null, "notifyFavQueues"],
    ["favoriteQueueState", "notifyState"], ["favoriteQueueSlots", "notifySlots"],
    ["favoriteQueueMembers", "notifyMembers"],
  ];
  if (profile.announcements) events.push([null, "announcements"], ["announcements", "notifyTitle"]);
  const services = serviceCategories.filter(([, , , permission]) => can(permission));
  if (profile.permissions?.["notifications.data"] !== undefined && services.length) {
    events.push([null, "permission.notifications.system"]);
    for (const [, name, label] of services) events.push([name, label]);
  }
  const notices = new Map();
  const controls = [];
  let group = "";
  for (const [name, title, initial] of events) {
    const row = table.tBodies[0].insertRow();
    const label = document.createElement("th");
    label.scope = "row";
    label.id = "notify-" + name;
    label.dataset.i18n = title;
    label.textContent = t(title);
    row.append(label);
    if (!name) {
      group = title + " ";
      label.id = title;
      label.scope = "col";
      label.className = "delivery-group";
      for (const { heading } of channels) {
        const cell = document.createElement("th");
        cell.scope = "col";
        cell.className = "delivery-group";
        const source = document.getElementById(heading);
        if (source.dataset.i18n) cell.dataset.i18n = source.dataset.i18n;
        cell.textContent = source.textContent;
        row.append(cell);
      }
      continue;
    }
    for (const { key, heading } of channels) {
      const cell = row.insertCell();
      if (name === "announcements" && key === "inboxNotifications") { cell.textContent = "✓"; continue; }
      const toggle = document.createElement("input");
      toggle.type = "checkbox";
      toggle.name = name;
      toggle.dataset.channel = key;
      toggle.setAttribute("aria-labelledby", group + label.id + " " + heading);
      const target = document.createElement("label");
      target.append(toggle);
      cell.append(target);
      let minutes;
      if (initial) {
        minutes = document.createElement("input");
        Object.assign(minutes, { type: "number", min: "1", max: "525600", required: true });
        minutes.setAttribute("aria-labelledby", group + label.id + " " + heading);
        cell.append(minutes);
      }
      controls.push({ key, toggle, minutes, initial });
      cell.addEventListener("change", async event => {
        if (!event.target.reportValidity()) return;
        const value = minutes ? (toggle.checked ? minutes.valueAsNumber : 0) : toggle.checked;
        const next = { ...profile[key], [name]: value };
        if (key === "notifications") next.language = document.documentElement.lang;
        // Each request replaces one complete subscription. Serialize edits within that column.
        for (const control of controls.filter(c => c.key === key)) {
          control.toggle.disabled = true;
          if (control.minutes) control.minutes.disabled = true;
        }
        notices.delete(key);
        showStatus();
        try {
          const response = await fetch("/api/profile", {
            method: "POST", body: new URLSearchParams({ user: profile.user, [key]: JSON.stringify(next) }),
            signal: AbortSignal.timeout(6000),
          });
          if (response.status !== 204) throw new Error();
          profile[key] = next;
          notices.set(key, "notifySaved");
        } catch {
          notices.set(key, "notifyError");
        } finally {
          renderColumn(key);
          showStatus();
        }
      });
    }
  }

  function renderColumn(key) {
    const available = !!profile[key] && (key !== "notifications" || !!profile.email?.address);
    for (const { toggle, minutes, initial } of controls.filter(c => c.key === key)) {
      const value = profile[key]?.[toggle.name];
      toggle.checked = value == null ? key === "inboxNotifications" && services.some(([, name]) => name === toggle.name) : Boolean(value);
      toggle.disabled = !available;
      if (minutes) {
        minutes.disabled = !available || !toggle.checked;
        minutes.value = value || initial;
      }
    }
  }

  function showStatus() {
    const reason = !profile.inboxNotifications ? "notifyError" : !profile.email ? "notifySMTPRequired"
      : !profile.email.address ? "emailMissing" : !profile.notifications ? "notifyError" : "";
    hint.hidden = !reason;
    hint.textContent = reason ? t(reason) : "";
    status.replaceChildren();
    for (const { key, heading } of channels) {
      if (!notices.has(key)) continue;
      const line = document.createElement("div");
      line.textContent = document.getElementById(heading).textContent + " · " + t(notices.get(key));
      status.append(line);
    }
  }
  for (const { key } of channels) renderColumn(key);
  showStatus();
  document.addEventListener("languagechange", showStatus);
}
