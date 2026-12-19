// A modal's backdrop targets the dialog itself, as does its inner padding.
// Require the gesture to start and end outside so text selection stays safe.
export function dismissOnBackdrop(dialog, dismiss = () => dialog.close()) {
  function outside(event) {
    if (event.target !== dialog) return false;
    const rect = dialog.getBoundingClientRect();
    return event.clientX < rect.left || event.clientX >= rect.right ||
      event.clientY < rect.top || event.clientY >= rect.bottom;
  }

  let startedOutside = false;
  dialog.addEventListener("pointerdown", event => {
    startedOutside = event.button === 0 && outside(event);
  });
  dialog.addEventListener("click", event => {
    if (startedOutside && outside(event)) dismiss(event);
    startedOutside = false;
  });
}
