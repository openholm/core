import { useSyncExternalStore } from "react";

// Less than this is the browser's own bars, not a keyboard.
const KEYBOARD_MIN = 100;
// iOS reports the final size only once the keyboard has slid in or out.
const SETTLE_MS = 350;

let probe: HTMLElement | null = null;
let inset = 0;
// How far the keyboard pushed the page up: what stays on screen begins this far into the fixed box.
let top = 0;
let timer: ReturnType<typeof setTimeout> | undefined;
const listeners = new Set<() => void>();

// How far the keyboard reaches into the box that `position: fixed` elements are placed in. The box is measured: on iOS
// neither innerHeight nor clientHeight is its height while the page scrolls under an open keyboard.
function measure() {
  const vv = window.visualViewport;
  const covered = vv && probe && vv.scale <= 1.01 ? Math.round(probe.offsetHeight - vv.height - vv.offsetTop) : 0;
  const next = covered < KEYBOARD_MIN ? 0 : covered;
  const nextTop = next === 0 ? 0 : Math.round(vv!.offsetTop);
  if (next === inset && nextTop === top) return;
  inset = next;
  top = nextTop;
  for (const l of listeners) l();
}

function changed() {
  measure();
  clearTimeout(timer);
  timer = setTimeout(measure, SETTLE_MS);
}

function subscribe(listener: () => void) {
  if (!window.visualViewport) return () => {};
  const vv = window.visualViewport;
  if (listeners.size === 0) {
    probe = document.createElement("div");
    probe.setAttribute("aria-hidden", "true");
    probe.style.cssText = "position:fixed;inset:0;visibility:hidden;pointer-events:none";
    document.body.append(probe);
    vv.addEventListener("resize", changed);
    vv.addEventListener("scroll", changed);
    window.addEventListener("scroll", changed);
  }
  listeners.add(listener);
  measure();
  return () => {
    listeners.delete(listener);
    if (listeners.size > 0) return;
    vv.removeEventListener("resize", changed);
    vv.removeEventListener("scroll", changed);
    window.removeEventListener("scroll", changed);
    clearTimeout(timer);
    probe?.remove();
    probe = null;
    inset = 0;
    top = 0;
  };
}

// The height in px an on-screen keyboard covers at the bottom of the screen; 0 without one.
export function useKeyboardInset(): number {
  return useSyncExternalStore(
    subscribe,
    () => inset,
    () => 0,
  );
}

// With the keyboard open, how far the visible part of the screen begins below the top of the fixed box.
export function useViewportTop(): number {
  return useSyncExternalStore(
    subscribe,
    () => top,
    () => 0,
  );
}
