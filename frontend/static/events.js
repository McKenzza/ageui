import { t } from "./i18n.js";

const panel = document.querySelector("#events-view");
const presets = document.querySelectorAll("[data-events-preset]");
const monthSelect = document.querySelector("#events-month");
const yearSelect = document.querySelector("#events-year");
const calendarGrid = document.querySelector("#events-calendar-grid");
const calendarStatus = document.querySelector("#events-calendar-status");
const resetDate = document.querySelector("#reset-events-date");
const eventType = document.querySelector("#events-type");
const eventObject = document.querySelector("#events-object");
const status = document.querySelector("#events-status");
const feed = document.querySelector("#events-feed");

const eventTypes = {
  node_added: ["node", "eventNodeAdded"],
  node_missing: ["node", "eventNodeMissing"],
  node_returned: ["node", "eventNodeReturned"],
  slots_changed: ["node", "eventSlotsChanged"],
  queue_changed: ["queue", "eventQueueChanged"],
  poll_failed: ["poll", "eventPollFailed"],
  poll_recovered: ["poll", "eventPollRecovered"],
};

const today = new Date();
let month = today.getMonth();
let year = today.getFullYear();
let rangeStart = null;
let rangeEnd = null;
let selectedPreset = "";
let events = [];
let statusKey = "";
let loading = false;
let refreshTimer;

function dateKey(date) {
  return date.getFullYear() * 10000 + (date.getMonth() + 1) * 100 + date.getDate();
}

function presetRange(preset, now) {
  const year = now.getFullYear();
  const month = now.getMonth();
  const day = now.getDate();
  const date = (offset = 0) => new Date(year, month, day + offset);

  switch (preset) {
    case "today": return [date(), date()];
    case "yesterday": return [date(-1), date(-1)];
    case "week": return [date(-6), date()];
    case "days30": return [date(-29), date()];
    case "month": return [new Date(year, month, 1), new Date(year, month + 1, 0)];
    case "previousMonth": return [new Date(year, month - 1, 1), new Date(year, month, 0)];
  }
}

function renderCalendar(focusDay) {
  const language = document.documentElement.lang;
  const monthFormat = new Intl.DateTimeFormat(language, { month: "long" });
  monthSelect.replaceChildren(...Array.from({ length: 12 }, (_, index) =>
    new Option(monthFormat.format(new Date(year, index, 1)), index)));
  monthSelect.value = month;
  yearSelect.value = year;

  const weekdayFormat = new Intl.DateTimeFormat(language, { weekday: "short" });
  const dateFormat = new Intl.DateTimeFormat(language, { dateStyle: "long" });
  const firstDay = new Date(year, month, 1);
  const offset = (firstDay.getDay() + 6) % 7;
  const days = new Date(year, month + 1, 0).getDate();
  const grid = document.createDocumentFragment();

  for (let index = 0; index < 7; index++) {
    const weekday = document.createElement("span");
    weekday.className = "events-calendar-weekday";
    weekday.textContent = weekdayFormat.format(new Date(2026, 0, 5 + index));
    grid.append(weekday);
  }
  for (let index = 0; index < offset; index++) {
    const blank = document.createElement("span");
    blank.setAttribute("aria-hidden", "true");
    grid.append(blank);
  }

  let focusButton;
  for (let day = 1; day <= days; day++) {
    const date = new Date(year, month, day);
    const key = dateKey(date);
    const selected = rangeStart && key >= dateKey(rangeStart) && key <= dateKey(rangeEnd ?? rangeStart);
    const endpoint = key === (rangeStart && dateKey(rangeStart)) || key === (rangeEnd && dateKey(rangeEnd));
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = day;
    button.setAttribute("aria-label", dateFormat.format(date));
    button.setAttribute("aria-pressed", String(Boolean(selected)));
    if (key === dateKey(today)) button.setAttribute("aria-current", "date");
    if (endpoint) button.classList.add("events-calendar-endpoint");
    button.addEventListener("click", () => {
      selectedPreset = "";
      if (!rangeStart || rangeEnd) {
        rangeStart = date;
        rangeEnd = null;
      } else if (date < rangeStart) {
        [rangeStart, rangeEnd] = [date, rangeStart];
      } else {
        rangeEnd = date;
      }
      renderCalendar(day);
      renderEvents();
    });
    if (day === focusDay) focusButton = button;
    grid.append(button);
  }

  calendarGrid.replaceChildren(grid);
  for (const button of presets) {
    button.setAttribute("aria-pressed", String(selectedPreset === button.dataset.eventsPreset));
  }
  resetDate.disabled = !rangeStart;
  calendarStatus.textContent = rangeEnd
    ? t("eventsRange", { from: dateFormat.format(rangeStart), to: dateFormat.format(rangeEnd) })
    : rangeStart
      ? t("eventsPickEnd", { date: dateFormat.format(rangeStart) })
      : t("eventsPickStart");
  focusButton?.focus();
}

function renderEvents() {
  const language = document.documentElement.lang;
  const dayFormat = new Intl.DateTimeFormat(language, { dateStyle: "long" });
  const timeFormat = new Intl.DateTimeFormat(language, { timeStyle: "medium" });
  const from = rangeStart ? dateKey(rangeStart) : -Infinity;
  const to = rangeStart ? dateKey(rangeEnd ?? rangeStart) : Infinity;
  const query = eventObject.value.trim().toLowerCase();
  const expanded = new Set([...feed.querySelectorAll("details[open]")].map(row => row.dataset.eventKey));
  const content = document.createDocumentFragment();
  let day;
  let list;

  for (const event of events) {
    const type = eventTypes[event.kind];
    if (!type || (eventType.value && eventType.value !== type[0]) ||
        !event.object.toLowerCase().includes(query)) continue;
    const at = new Date(event.at);
    const key = dateKey(at);
    if (key < from || key > to) continue;
    const date = dayFormat.format(at);
    if (date !== day) {
      day = date;
      const heading = document.createElement("h2");
      heading.className = "events-date";
      heading.textContent = date;
      list = document.createElement("ul");
      list.className = "events-feed";
      content.append(heading, list);
    }

    const row = document.createElement("li");
    const time = document.createElement("time");
    time.dateTime = event.at;
    time.textContent = timeFormat.format(at);
    const object = document.createElement("code");
    object.textContent = event.object;
    const details = document.createElement("details");
    details.dataset.eventKey = JSON.stringify([event.at, event.object, event.kind]);
    details.open = expanded.has(details.dataset.eventKey);
    const title = document.createElement("summary");
    title.textContent = t(type[1]);
    const description = document.createElement("p");
    const values = event.kind === "poll_recovered"
      ? new Intl.NumberFormat(language, { style: "unit", unit: "second" }).format(Number(event.after))
      : event.kind === "slots_changed" || event.kind === "queue_changed"
        ? `${event.before || "—"} → ${event.after || "—"}` : "";
    description.textContent = [values, event.source].filter(Boolean).join(" · ");
    details.append(title, description);
    row.append(time, object, details);
    list.append(row);
  }

  status.textContent = statusKey ? t(statusKey) : list ? "" : t("eventsEmpty");
  feed.replaceChildren(content);
}

async function loadEvents() {
  if (loading || panel.hidden || document.hidden) return;
  loading = true;
  try {
    const response = await fetch("/api/events", { signal: AbortSignal.timeout(10000) });
    if (!response.ok) throw new Error("Events request failed");
    events = await response.json();
    statusKey = "";
  } catch {
    statusKey = "eventsLoadFailed";
  } finally {
    loading = false;
    renderEvents();
  }
}

function updateRefresh() {
  clearInterval(refreshTimer);
  if (!panel.hidden && !document.hidden) {
    void loadEvents();
    refreshTimer = setInterval(loadEvents, 30000);
  }
}

new MutationObserver(updateRefresh).observe(panel, { attributes: true, attributeFilter: ["hidden"] });
document.addEventListener("visibilitychange", updateRefresh);
document.addEventListener("languagechange", () => {
  renderCalendar();
  renderEvents();
});
for (let optionYear = 1970; optionYear <= today.getFullYear() + 1; optionYear++) {
  yearSelect.add(new Option(optionYear, optionYear));
}
monthSelect.addEventListener("change", () => {
  month = Number(monthSelect.value);
  renderCalendar();
});
yearSelect.addEventListener("change", () => {
  year = Number(yearSelect.value);
  renderCalendar();
});
for (const button of presets) {
  button.addEventListener("click", () => {
    selectedPreset = button.dataset.eventsPreset;
    [rangeStart, rangeEnd] = presetRange(selectedPreset, new Date());
    month = rangeEnd.getMonth();
    year = rangeEnd.getFullYear();
    renderCalendar();
    renderEvents();
  });
}
resetDate.addEventListener("click", () => {
  selectedPreset = "";
  rangeStart = null;
  rangeEnd = null;
  renderCalendar();
  monthSelect.focus();
  renderEvents();
});
eventType.addEventListener("change", renderEvents);
eventObject.addEventListener("input", renderEvents);
renderCalendar();
updateRefresh();
