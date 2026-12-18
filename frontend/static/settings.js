import { browserZone, profile, saveZone, timeZone } from "./time-zone.js";
import { t } from "./i18n.js";

const settings = document.querySelector("#settings");
const trigger = settings.querySelector("summary");
const menu = settings.querySelector(".settings-menu");
const closeButton = settings.querySelector("[data-close-settings]");
const panelButtons = settings.querySelectorAll("[data-open-panel]");
const intervalButtons = [...settings.querySelectorAll("[data-interval]")];
const intervalLabel = settings.querySelector("#current-interval");
const mobile = matchMedia("(max-width: 40rem)");
const background = document.querySelectorAll(".topbar .brand, .cluster-nav, main, footer");
const confirmation = document.querySelector("#logout-confirmation");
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

function updateModalState() {
  const modal = settings.open && mobile.matches;
  for (const element of background) element.inert = modal;
  trigger.inert = modal;

  for (const panel of settings.querySelectorAll(".settings-panel")) {
    if (modal && panel === (activePanel ?? menu)) {
      panel.setAttribute("role", "dialog");
      panel.setAttribute("aria-modal", "true");
    } else {
      panel.removeAttribute("role");
      panel.removeAttribute("aria-modal");
    }
  }
}

function closePanel(restoreFocus = true) {
  if (!activePanel) return;
  activePanel.hidden = true;
  activeButton.setAttribute("aria-expanded", "false");
  delete settings.dataset.submenu;
  if (restoreFocus) activeButton.focus();
  activePanel = undefined;
  activeButton = undefined;
  updateModalState();
}

function openPanel(button) {
  const wasOpen = activeButton === button;
  closePanel(false);
  if (wasOpen) return;

  activeButton = button;
  activePanel = document.getElementById(button.getAttribute("aria-controls"));
  activePanel.hidden = false;
  settings.dataset.submenu = button.dataset.openPanel;
  button.setAttribute("aria-expanded", "true");
  updateModalState();
  const search = activePanel.querySelector(".language-search input");
  if (search) {
    search.value = "";
    search.dispatchEvent(new Event("input"));
  }
  (search ?? activePanel.querySelector('[aria-current="true"]') ?? activePanel.querySelector("[data-back-settings]")).focus();
}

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

document.addEventListener("languagechange", () => {
  showInterval();
  if (activeButton?.dataset.openPanel === "language") closePanel();
});

function closeSettings() {
  settings.open = false;
  closePanel(false);
  updateModalState();
  trigger.focus();
}

settings.addEventListener("toggle", () => {
  if (!settings.open) closePanel(false);
  updateModalState();
  if (settings.open && mobile.matches && !activePanel) closeButton.focus();
});
mobile.addEventListener("change", () => {
  updateModalState();
  if (settings.open && mobile.matches && !activePanel) closeButton.focus();
});
closeButton.addEventListener("click", closeSettings);

settings.addEventListener("keydown", event => {
  if (event.key === "Escape" && settings.open && !event.defaultPrevented) {
    event.preventDefault();
    if (activePanel) closePanel();
    else closeSettings();
  }
});

document.addEventListener("click", event => {
  if (settings.open && !settings.contains(event.target) && !confirmation.contains(event.target)) settings.open = false;
});

showInterval();

const zonePicker = document.querySelector("#profile-timezone");
const zoneError = document.querySelector("#profile-timezone-error");
const zones = new Set([browserZone, timeZone, ...(Intl.supportedValuesOf?.("timeZone") ?? [])]);
zones.delete("UTC");
zonePicker.add(new Option("UTC", "UTC"));
for (const zone of [...zones].sort()) zonePicker.add(new Option(zone.replaceAll("_", " "), zone));
zonePicker.value = profile?.timezone || "";
zonePicker.disabled = !profile;
zoneError.hidden = !!profile;
function showBrowserZone() {
  zonePicker.options[0].textContent = t("browserZone", { zone: browserZone });
}
showBrowserZone();
document.addEventListener("languagechange", showBrowserZone);
zonePicker.addEventListener("change", async () => {
  zonePicker.disabled = true;
  try {
    await saveZone(zonePicker.value);
    location.reload();
  } catch {
    zonePicker.value = profile.timezone;
    zonePicker.disabled = false;
    zoneError.hidden = false;
  }
});
