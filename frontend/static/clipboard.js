// The fallback must run inside the active modal. The rest of the page is inert.
function copySelection(dialog, value) {
  const previous = document.activeElement;
  const field = document.createElement("textarea");
  field.className = "clipboard-selection";
  field.readOnly = true;
  field.tabIndex = -1;
  field.value = value;
  dialog.append(field);
  try {
    field.focus({ preventScroll: true });
    field.select();
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    field.remove();
    previous?.focus({ preventScroll: true });
  }
}

const timers = new WeakMap();

export async function copyText(button, value, current = () => true) {
  const dialog = button.closest("dialog");
  const valid = () => dialog?.open && button.isConnected && current();
  clearTimeout(timers.get(button));
  button.removeAttribute("data-copied");
  let copied = false;
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(value);
      copied = true;
    }
  } catch {
    // Clipboard access may be restricted even on HTTPS.
  }
  if (!valid()) return;
  if (!copied) copied = copySelection(dialog, value);
  if (copied) {
    button.setAttribute("data-copied", "");
    timers.set(button, setTimeout(() => button.removeAttribute("data-copied"), 2000));
  }
  return Boolean(copied);
}
