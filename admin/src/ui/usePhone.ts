import { useSyncExternalStore } from "react";

// Phone mode: up to this width the frame and the shared parts take their phone form. CSS modules repeat the width in
// their own @media, since a media query cannot read a variable.
export const PHONE = "(max-width: 720px)";

function subscribe(changed: () => void) {
  if (typeof window.matchMedia !== "function") return () => {};
  const query = window.matchMedia(PHONE);
  query.addEventListener("change", changed);
  return () => query.removeEventListener("change", changed);
}

export const isPhone = () => typeof window.matchMedia === "function" && window.matchMedia(PHONE).matches;

export function usePhone(): boolean {
  return useSyncExternalStore(subscribe, isPhone, () => false);
}
