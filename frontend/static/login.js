import { clearFilterState } from "./filter-state.js";
import { t } from "./i18n.js";
import { shareToken } from "./job-share-link.js";

const form = document.querySelector(".login-form");
const message = document.querySelector(".login-error");
const submit = form.querySelector("button");
const errors = new Set([
  "invalid_form", "missing_credentials", "invalid_credentials",
  "ldap_unavailable", "forbidden", "internal_error",
]);
let messageKey = "";

function showMessage(key) {
  messageKey = key;
  message.textContent = t(key);
}

document.addEventListener("languagechange", () => showMessage(messageKey));

form.addEventListener("submit", async event => {
  event.preventDefault();
  showMessage("");
  for (const field of form.querySelectorAll("input[required]")) {
    if (!field.value) {
      showMessage("missing_credentials");
      field.focus();
      return;
    }
  }

  submit.disabled = true;
  try {
    const data = new URLSearchParams(new FormData(form));
    data.set("remember_me", String(form.elements.remember_me.checked));
    const response = await fetch(form.action, {
      method: "POST",
      body: data,
    });
    if (response.ok) {
      clearFilterState();
      const token = shareToken();
      location.replace(token ? `/s#${token}` : "/");
      return;
    }
    const result = await response.json();
    showMessage(errors.has(result.code) ? result.code : "loginFailed");
  } catch {
    showMessage("networkFailed");
  } finally {
    submit.disabled = false;
  }
});
