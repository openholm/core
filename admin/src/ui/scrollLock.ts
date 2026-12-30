// The page does not scroll behind a dialog or a sheet. One count for both: they unmount together in any order, so
// each restoring what it found would leave the page locked.
let locks = 0;
let before = "";

export function lockScroll(): () => void {
  if (locks === 0) before = document.body.style.overflow;
  locks++;
  document.body.style.overflow = "hidden";
  return () => {
    locks--;
    if (locks === 0) document.body.style.overflow = before;
  };
}
