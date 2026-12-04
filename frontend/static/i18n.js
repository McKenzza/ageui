import ru from "./locales/ru.js";
import en from "./locales/en.js";
import sr from "./locales/sr.js";
import hi from "./locales/hi.js";

const dictionaries = { ru, en, sr, hi };
const storageKey = "ageui.language";
const picker = document.querySelector(".language-picker");
const standalonePicker = picker.matches("details");
const trigger = standalonePicker ? picker.querySelector("summary") : document.querySelector('[data-open-panel="language"]');
const options = picker.querySelectorAll("[data-language]");
let language = "en";

try {
  const savedLanguage = localStorage.getItem(storageKey);
  if (Object.hasOwn(dictionaries, savedLanguage)) language = savedLanguage;
} catch {
  // The selector still works when browser storage is unavailable.
}

export function t(key, values = {}) {
  const dictionary = dictionaries[language];
  const translation = Object.hasOwn(dictionary, key) ? dictionary[key] : key;
  return translation.replace(/\{(\w+)\}/g, (placeholder, name) => values[name] ?? placeholder);
}

function translatePage() {
  document.documentElement.lang = language;
  for (const option of options) {
    const current = option.dataset.language === language;
    option.setAttribute("aria-current", String(current));
    if (current) {
      trigger.querySelector(".locale-flag").textContent = option.querySelector(".locale-flag").textContent;
      trigger.setAttribute("aria-label", `${t("language")}: ${option.querySelector(".locale-name").textContent}`);
    }
  }
  for (const element of document.querySelectorAll("[data-i18n]")) {
    element.textContent = t(element.dataset.i18n);
  }
  for (const element of document.querySelectorAll("[data-i18n-aria]")) {
    element.setAttribute("aria-label", t(element.dataset.i18nAria));
  }
}

function closePicker() {
  picker.open = false;
  trigger.focus();
}

for (const option of options) {
  option.addEventListener("click", () => {
    language = option.dataset.language;
    try {
      localStorage.setItem(storageKey, language);
    } catch {
      // The selection can still apply to this page.
    }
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
  picker.hidden = false;
}

translatePage();
