import { attachTooltip } from "./tooltip.js";
import { profile } from "./time-zone.js";
import { t } from "./i18n.js";

function storageKey(kind) {
  return `ageui.favorites.${kind}.${profile.user}`;
}

function load(kind) {
  if (!profile) return new Set();
  if (profile.persistent) return new Set(profile.favorites?.[kind]);
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey(kind)));
    return new Set(Array.isArray(saved) ? saved : []);
  } catch {
    return new Set();
  }
}

const favorites = { node: load("node"), queue: load("queue") };
const pending = new Set();

export function isFavorite(kind, name) {
  return favorites[kind].has(name);
}

export function favoriteOrder(kind, left, right) {
  return Number(favorites[kind].has(right)) - Number(favorites[kind].has(left));
}

export function favoriteButton(kind, name) {
  const button = document.createElement("button");
  const pinned = favorites[kind].has(name);
  const key = kind + "/" + name;
  button.type = "button";
  button.className = "favorite-button";
  button.dataset.favorite = name;
  button.setAttribute("aria-pressed", String(pinned));
  button.disabled = !profile || (profile.persistent && !profile.favorites) || pending.has(key);
  const label = t(!profile || (profile.persistent && !profile.favorites) ? "favoritesUnavailable"
    : pinned ? "favoriteRemove" : "favoriteAdd");
  button.setAttribute("aria-label", label + " · " + name);
  attachTooltip(button, { label });
  const star = document.createElement("span");
  star.setAttribute("aria-hidden", "true");
  star.textContent = pinned ? "★" : "☆";
  button.append(star);
  button.addEventListener("click", async () => {
    if (pending.has(key)) return;
    pending.add(key);
    button.setAttribute("aria-busy", "true");
    const panel = button.closest(".cluster-view");
    const error = panel.querySelector(".favorite-error");
    error.hidden = true;
    try {
      if (profile.persistent) {
        const response = await fetch("/api/profile", {
          method: "POST", signal: AbortSignal.timeout(5000),
          body: new URLSearchParams({ user: profile.user, kind, name, favorite: pinned ? "0" : "1" }),
        });
        if (!response.ok) throw new Error("Favorite update failed");
      } else {
        const next = new Set(favorites[kind]);
        if (pinned) next.delete(name);
        else next.add(name);
        localStorage.setItem(storageKey(kind), JSON.stringify([...next]));
      }
      if (pinned) favorites[kind].delete(name);
      else favorites[kind].add(name);
    } catch {
      error.hidden = false;
    } finally {
      pending.delete(key);
      const focused = document.activeElement === button;
      const group = button.dataset.groupKey;
      panel.dispatchEvent(new Event("favoriteschange"));
      const scope = group ? `[data-group-key="${CSS.escape(group)}"]` : "";
      if (focused) panel.querySelector(`[data-favorite="${CSS.escape(name)}"]${scope}`)?.focus({ preventScroll: true });
    }
  });
  return button;
}
