// Leaves the screens over a document and puts the caret into its text. iOS opens the keyboard only for a focus inside
// the tap itself, and keeps an open one when the focus moves on: a field nobody sees takes the focus first, the text
// once it shows again.
export function focusAfterInsert(close: (then: () => void) => void, focus: () => void): void {
  const hold = document.createElement("input");
  hold.setAttribute("aria-hidden", "true");
  hold.tabIndex = -1;
  // 16 px: iOS zooms into a field with smaller text.
  hold.style.cssText = "position:fixed;top:50%;left:0;width:1px;height:1px;padding:0;border:0;opacity:0;font-size:16px";
  document.body.append(hold);
  hold.focus({ preventScroll: true });
  close(() => {
    focus();
    hold.remove();
  });
}
