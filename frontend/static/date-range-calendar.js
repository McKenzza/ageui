import { calendarDate } from "./time-zone.js";
import { t } from "./i18n.js";

export function dateKey(date) {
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
    default: return [];
  }
}

export function mountDateRangeCalendar(container, calendarStatus, headingKey, onChange, initial = {}, currentDay = calendarDate) {
  const template = document.querySelector("#date-range-calendar-template");
  container.append(template.content.cloneNode(true));
  const heading = container.querySelector("[data-calendar-heading]");
  heading.dataset.i18n = headingKey;
  const presets = container.querySelectorAll("[data-calendar-preset]");
  const monthSelect = container.querySelector("[data-calendar-month]");
  const yearSelect = container.querySelector("[data-calendar-year]");
  const calendarGrid = container.querySelector("[data-calendar-grid]");
  const resetDate = container.querySelector("[data-calendar-reset]");
  const today = currentDay();
  let availableYears;
  let selectedPreset = initial.preset ?? "";
  let [rangeStart, rangeEnd] = selectedPreset ? presetRange(selectedPreset, today) : [initial.from, initial.to];
  let month = (rangeEnd ?? rangeStart ?? today).getMonth();
  let year = (rangeEnd ?? rangeStart ?? today).getFullYear();

  function notifyChange() {
    onChange({ from: rangeStart, to: rangeEnd ?? rangeStart, preset: selectedPreset });
  }

  function renderCalendar(focusDay) {
    for (const element of container.querySelectorAll("[data-i18n]")) {
      element.textContent = t(element.dataset.i18n);
    }
    for (const element of container.querySelectorAll("[data-i18n-aria]")) {
      element.setAttribute("aria-label", t(element.dataset.i18nAria));
    }
    if (availableYears?.length && !availableYears.includes(year)) year = availableYears.at(-1);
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
        notifyChange();
      });
      if (day === focusDay) focusButton = button;
      grid.append(button);
    }

    if (yearSelect.disabled) calendarGrid.replaceChildren();
    else calendarGrid.replaceChildren(grid);
    for (const button of presets) {
      button.setAttribute("aria-pressed", String(selectedPreset === button.dataset.calendarPreset));
    }
    resetDate.disabled = !rangeStart;
    calendarStatus.textContent = rangeEnd
      ? t("eventsRange", { from: dateFormat.format(rangeStart), to: dateFormat.format(rangeEnd) })
      : rangeStart
        ? t("eventsPickEnd", { date: dateFormat.format(rangeStart) })
        : t("eventsPickStart");
    focusButton?.focus();
  }

  function setYears(years) {
    availableYears = years;
    const choices = years ?? [];
    if (!years) {
      for (let y = 1970; y <= today.getFullYear() + 1; y++) choices.push(y);
    }
    yearSelect.replaceChildren(...choices.map(value => new Option(value, value)));
    yearSelect.disabled = monthSelect.disabled = choices.length === 0;
    renderCalendar();
  }
  monthSelect.addEventListener("change", () => {
    month = Number(monthSelect.value);
    renderCalendar();
  });
  yearSelect.addEventListener("change", () => {
    year = Number(yearSelect.value);
    renderCalendar();
  });
  function setRange({ from, to, preset = "" }) {
    selectedPreset = preset;
    [rangeStart, rangeEnd] = preset ? presetRange(preset, currentDay()) : [from, to];
    const visible = rangeEnd ?? rangeStart ?? currentDay();
    month = visible.getMonth();
    year = visible.getFullYear();
    renderCalendar();
    notifyChange();
  }
  for (const button of presets) {
    button.addEventListener("click", () => setRange({ preset: button.dataset.calendarPreset }));
  }
  resetDate.addEventListener("click", () => {
    selectedPreset = "";
    rangeStart = null;
    rangeEnd = null;
    renderCalendar();
    monthSelect.focus();
    notifyChange();
  });
  document.addEventListener("languagechange", renderCalendar);
  setYears();
  return {
    destroy: () => document.removeEventListener("languagechange", renderCalendar),
    setYears,
    get from() { return rangeStart; },
    get to() { return rangeEnd ?? rangeStart; },
    get preset() { return selectedPreset; },
    setRange,
  };
}

export function savedCalendarDate(value) {
  if (!/^\d{8}$/.test(value ?? "")) return undefined;
  const year = Number(value.slice(0, 4));
  const month = Number(value.slice(4, 6));
  const day = Number(value.slice(6, 8));
  const date = new Date(year, month - 1, day);
  return dateKey(date) === Number(value) ? date : undefined;
}

export function calendarField(calendar, beforeChange = () => {}) {
  return {
    read: () => calendar.preset ? [calendar.preset] : calendar.from
      ? [String(dateKey(calendar.from)), String(dateKey(calendar.to))] : [],
    write(values) {
      beforeChange();
      if (values.length === 1 && presetRange(values[0], calendarDate()).length) {
        calendar.setRange({ preset: values[0] });
        return;
      }
      const from = savedCalendarDate(values[0]);
      const to = savedCalendarDate(values[1]);
      calendar.setRange(from && to && from <= to ? { from, to } : {});
    },
  };
}
