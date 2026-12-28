import { copyText } from "./clipboard.js";
import { t } from "./i18n.js";
import { formatJobTimestamp } from "./job-timestamp.js";

const endpoint = "/api/job-shares";
const dialog = document.querySelector("#job-share");
const trigger = document.querySelector("#job-share-trigger");
const replaceNote = document.querySelector("#job-share-replace-note");
const expiry = document.querySelector("#job-share-expiry");
const input = document.querySelector("#job-share-link");
const message = document.querySelector("#job-share-message");
const create = document.querySelector("#job-share-create");
const copy = document.querySelector("#job-share-copy");
const revoke = document.querySelector("#job-share-revoke");

let target;
let request;
let expires = 0;
let messageKey = "";
let linkID = "";
const linksKey = "ageui.job-share-links";
let savedLinks = new Map();

try {
  savedLinks = new Map(JSON.parse(sessionStorage.getItem(linksKey) ?? "[]"));
} catch {
  // Copying is still available while the page is open.
}

function saveLinks() {
  const now = Math.floor(Date.now() / 1000);
  savedLinks = new Map([...savedLinks].filter(([, entry]) => entry.expires > now).slice(-32));
  try {
    sessionStorage.setItem(linksKey, JSON.stringify([...savedLinks]));
  } catch {
    // The in-memory copy is still available.
  }
}

export function clearShareLinks() {
  setShareTarget();
  savedLinks.clear();
  saveLinks();
}

function render() {
  expiry.hidden = !expires;
  expiry.textContent = expires ? t("jobShareExpiry", { time: formatJobTimestamp(expires) }) : "";
  if (messageKey !== "jobShareCopied") copy.removeAttribute("data-copied");
  input.hidden = copy.hidden = !input.value;
  copy.disabled = Boolean(request);
  revoke.hidden = !expires;
  replaceNote.hidden = !expires || Boolean(input.value) || Boolean(request);
  create.dataset.i18n = expires ? "jobShareReplace" : "jobShareCreate";
  create.textContent = t(create.dataset.i18n);
  create.disabled = revoke.disabled = !target || Boolean(request);
  const creating = request?.method === "POST";
  create.toggleAttribute("data-loading", creating);
  create.setAttribute("aria-busy", String(creating));
  message.textContent = t(messageKey);
}

export function setShareTarget(job, standalone = false) {
  request?.controller.abort();
  request = undefined;
  target = job;
  expires = 0;
  linkID = "";
  input.value = "";
  messageKey = "";
  if (dialog.open && !standalone) dialog.close();
  trigger.hidden = !job || standalone;
  render();
  if (standalone && job) void update("GET");
}

async function update(method) {
  if (!target || request) return;
  const controller = new AbortController();
  request = { controller, method };
  messageKey = "";
  render();

  const query = method === "GET" ? `?${new URLSearchParams(target)}` : "";
  const data = method === "GET" ? {} : {
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(method === "POST" ? { ...target, include_submit_cmd: true } : target),
  };
  try {
    const response = await fetch(endpoint + query, { method, signal: controller.signal, ...data });
    if (controller.signal.aborted) return;
    if (response.status === 401) {
      location.replace("/login");
    } else if (response.status === 204) {
      savedLinks.delete(linkID);
      saveLinks();
      expires = 0;
      linkID = "";
      input.value = "";
    } else if (response.ok) {
      const result = await response.json();
      if (controller.signal.aborted) return;
      if (linkID !== result.link_id) savedLinks.delete(linkID);
      linkID = result.link_id;
      expires = result.expires_at;
      if (result.token) {
        const url = new URL(`/s#${result.token}`, location.origin).href;
        savedLinks.set(linkID, { url, expires });
      }
      saveLinks();
      input.value = savedLinks.get(linkID)?.url ?? "";
    } else {
      messageKey = response.status === 404 ? "jobDetailsMissing" : "jobShareFailed";
    }
  } catch {
    if (!controller.signal.aborted) messageKey = "jobShareFailed";
  } finally {
    if (request?.controller === controller) {
      request = undefined;
      render();
    }
  }
}

trigger.addEventListener("click", () => {
  trigger.focus();
  dialog.showModal();
  update("GET");
});
create.addEventListener("click", () => update("POST"));
revoke.addEventListener("click", () => update("DELETE"));
copy.addEventListener("click", async () => {
  const link = input.value;
  const copied = await copyText(copy, link, () => input.value === link);
  if (copied === undefined) return;
  if (copied) {
    messageKey = "jobShareCopied";
  } else {
    input.focus();
    input.select();
    messageKey = "jobShareCopyManually";
  }
  render();
});
document.addEventListener("languagechange", render);
