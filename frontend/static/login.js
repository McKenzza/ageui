import { watchAuthStatus } from "./auth-status.js";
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
let retryUntil = 0;

function showMessage(key) {
  messageKey = key;
  message.textContent = t(key, { seconds: Math.max(0, Math.ceil((retryUntil - Date.now()) / 1000)) });
}

function waitForRetry(seconds) {
  retryUntil = Date.now() + seconds * 1000;
  showMessage("login_rate_limited");
  const timer = setInterval(() => {
    if (Date.now() < retryUntil) {
      showMessage("login_rate_limited");
      return;
    }
    clearInterval(timer);
    retryUntil = 0;
    showMessage("");
    submit.disabled = false;
  }, 1000);
}

document.addEventListener("languagechange", () => showMessage(messageKey));

form.addEventListener("submit", async event => {
  event.preventDefault();
  if (submit.disabled) return;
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
      finishLogin(shareToken(), location.search);
      return;
    }
    if (response.status === 429) {
      const seconds = Number(response.headers.get("Retry-After"));
      waitForRetry(Number.isInteger(seconds) && seconds > 0 && seconds <= 60 ? seconds : 1);
      return;
    }
    const result = await response.json();
    showMessage(errors.has(result.code) ? result.code : "loginFailed");
  } catch {
    showMessage("networkFailed");
  } finally {
    if (!retryUntil) submit.disabled = false;
  }
});

const sso = document.querySelector("#sso-login");
const ssoError = document.querySelector("#sso-error");
const params = new URLSearchParams(location.search);
const result = params.get("sso");
const returnKey = "ageui.oidc.return";
let provider = "SSO";

function finishLogin(token, search) {
  clearFilterState();
  const target = new URLSearchParams(search);
  const object = ["queue", "node"].find(key => target.get(key));
  const path = object ? "/?" + new URLSearchParams({ [object]: target.get(object) }) : "/";
  location.replace(/^[A-Za-z0-9_-]{22}$/.test(token) ? "/s#" + token : path);
}

function readReturn() {
  try {
    return JSON.parse(sessionStorage.getItem(returnKey));
  } catch {
    return null;
  }
}

function beginLogin() {
  try {
    // Shared job tokens must stay out of request URLs and the identity provider.
    if (!result || !readReturn()) {
      sessionStorage.setItem(returnKey, JSON.stringify({ token: shareToken(), search: location.search }));
    }
  } catch { /* The default landing page still works. */ }
  location.replace("/api/auth/oidc/login");
}

function renderSSO() {
  if (!sso.hidden) sso.lastElementChild.textContent = t("ssoSignIn", { provider });
  if (ssoError.dataset.message) ssoError.textContent = t(ssoError.dataset.message);
}

async function configureLogin() {
  try {
    const response = await fetch("/api/auth/config", { signal: AbortSignal.timeout(6000) });
    // Allow a rolling upgrade from an LDAP-only backend.
    const config = response.status === 404 ? { mode: "ldap" } : await response.json();
    if (!["ldap", "oidc", "both"].includes(config.mode)) throw new Error("Missing auth configuration");
    form.hidden = document.querySelector(".login .intro").hidden = config.mode === "oidc";
    sso.hidden = config.mode === "ldap";
    provider = config.provider || "SSO";
    if (result === "success" && config.signedIn) {
      const saved = readReturn();
      try { sessionStorage.removeItem(returnKey); } catch { /* Storage is optional. */ }
      finishLogin(saved?.token, saved?.search);
      return;
    }
    watchAuthStatus({ mode: config.mode, provider });
    if (result) {
      const messages = new Map([
        ["denied", "ssoDenied"], ["unavailable", "ssoUnavailable"],
        ["invalid_username", "ssoUsername"], ["rate_limited", "ssoRate"],
      ]);
      ssoError.dataset.message = messages.get(result) || "ssoInvalid";
    }
    if (config.mode === "oidc" && config.autoRedirect && !result && !params.has("logout")) beginLogin();
  } catch {
    ssoError.dataset.message = "networkFailed";
  }
  renderSSO();
}

sso.addEventListener("click", beginLogin);
document.addEventListener("languagechange", renderSSO);
void configureLogin();
