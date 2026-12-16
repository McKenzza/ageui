import ru from "./locales/ru.js";
import en from "./locales/en.js";
import sr from "./locales/sr.js";
import hi from "./locales/hi.js";
import es from "./locales/es.js";
import zh from "./locales/zh.js";

const locales = {
  en: { name: "English", country: "gb", messages: en },
  ru: { name: "Русский", country: "ru", messages: ru },
  sr: { name: "Српски", country: "rs", messages: sr },
  hi: { name: "हिन्दी", country: "in", messages: hi },
  es: { name: "Español", country: "es", messages: es },
  zh: { name: "简体中文", country: "cn", messages: zh },
};
const storageKey = "ageui.language";
const picker = document.querySelector(".language-picker");
const standalonePicker = picker.matches("details");
const trigger = standalonePicker ? picker.querySelector("summary") : document.querySelector('[data-open-panel="language"]');
const search = picker.querySelector(".language-search input");
const list = picker.querySelector(".language-options");
const empty = picker.querySelector(".language-empty");
const options = [];

for (const [code, locale] of Object.entries(locales)) {
  const row = document.createElement("li");
  const button = document.createElement("button");
  button.type = "button";
  button.lang = code;
  const icon = document.createElement("img");
  icon.className = "locale-flag";
  icon.alt = "";
  icon.src = `/flags/${locale.country}.png`;
  button.append(icon, locale.name);
  row.append(button);
  list.append(row);
  options.push({ code, row, button });
}
let language = "en";

try {
  const savedLanguage = localStorage.getItem(storageKey);
  if (Object.hasOwn(locales, savedLanguage)) language = savedLanguage;
} catch {
  // The selector still works when browser storage is unavailable.
}

export function t(key, values = {}) {
  const dictionary = locales[language].messages;
  const translation = Object.hasOwn(dictionary, key) ? dictionary[key] : en[key] ?? key;
  return translation.replace(/\{(\w+)\}/g, (placeholder, name) => values[name] ?? placeholder);
}

function translatePage() {
  document.documentElement.lang = language;
  const locale = locales[language];
  trigger.querySelector(".locale-flag").src = `/flags/${locale.country}.png`;
  trigger.setAttribute("aria-label", `${t("language")}: ${locale.name}`);
  for (const { code, button } of options) {
    button.setAttribute("aria-current", String(code === language));
  }
  for (const element of document.querySelectorAll("[data-i18n]")) {
    element.textContent = t(element.dataset.i18n);
  }
  for (const element of document.querySelectorAll("[data-i18n-label]")) {
    element.setAttribute("label", t(element.dataset.i18nLabel));
  }
  for (const element of document.querySelectorAll("[data-i18n-placeholder]")) {
    element.placeholder = t(element.dataset.i18nPlaceholder);
  }
  for (const element of document.querySelectorAll("[data-i18n-aria]")) {
    element.setAttribute("aria-label", t(element.dataset.i18nAria));
  }
}

const englishNames = new Intl.DisplayNames("en", { type: "language" });

function normalizeSearch(value) {
  return value.toLowerCase().normalize("NFD").replace(/(\p{Script=Latin})\p{M}+/gu, "$1");
}

function filterOptions() {
  const query = normalizeSearch(search.value.trim());
  const translatedNames = new Intl.DisplayNames(language, { type: "language" });
  for (const { code, row } of options) {
    row.hidden = ![code, locales[code].name, englishNames.of(code), translatedNames.of(code)]
      .some(name => normalizeSearch(name).includes(query));
  }
  empty.hidden = options.some(({ row }) => !row.hidden);
}

function closePicker() {
  picker.open = false;
  trigger.focus();
}

search.addEventListener("input", filterOptions);
for (const { code, button } of options) {
  button.addEventListener("click", () => {
    language = code;
    try {
      localStorage.setItem(storageKey, language);
    } catch {
      // The selection can still apply to this page.
    }
    search.value = "";
    filterOptions();
    translatePage();
    if (standalonePicker) closePicker();
    document.dispatchEvent(new Event("languagechange"));
  });
}

if (standalonePicker) {
  picker.addEventListener("keydown", event => {
    if (event.key === "Escape" && picker.open) {
      event.preventDefault();
      closePicker();
    }
  });

  document.addEventListener("click", event => {
    if (picker.open && !picker.contains(event.target)) picker.open = false;
  });
  picker.addEventListener("toggle", () => {
    if (picker.open) search.focus();
    else {
      search.value = "";
      filterOptions();
    }
  });
  picker.hidden = false;
}

translatePage();
