import ru from "./locales/ru.js";
import en from "./locales/en.js";

const dictionaries = { ru, en };
const storageKey = "ageui.language";
const picker = document.querySelector("#language");
let language = "ru";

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
  picker.value = language;
  for (const element of document.querySelectorAll("[data-i18n]")) {
    element.textContent = t(element.dataset.i18n);
  }
  for (const element of document.querySelectorAll("[data-i18n-aria]")) {
    element.setAttribute("aria-label", t(element.dataset.i18nAria));
  }
}

picker.addEventListener("change", () => {
  language = picker.value;
  try {
    localStorage.setItem(storageKey, language);
  } catch {
    // The selection can still apply to this page.
  }
  translatePage();
  document.dispatchEvent(new Event("languagechange"));
});

translatePage();
picker.closest(".language-picker").hidden = false;
