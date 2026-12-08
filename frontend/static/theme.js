(() => {
  const storageKey = "ageui.theme";
  const root = document.documentElement;
  let dark = false;

  try {
    dark = localStorage.getItem(storageKey) === "dark";
  } catch {
    // The theme can still be changed for the current page.
  }

  root.dataset.theme = dark ? "dark" : "light";

  document.addEventListener("DOMContentLoaded", () => {
    const toggle = document.querySelector(".theme-toggle");
    if (!toggle) return;
    toggle.setAttribute("aria-checked", String(dark));
    toggle.hidden = false;

    toggle.addEventListener("click", () => {
      dark = !dark;
      root.dataset.theme = dark ? "dark" : "light";
      toggle.setAttribute("aria-checked", String(dark));
      document.dispatchEvent(new Event("themechange"));
      try {
        localStorage.setItem(storageKey, root.dataset.theme);
      } catch {
        // The current selection still applies.
      }
    });
  });
})();
