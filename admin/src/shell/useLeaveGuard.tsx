import { useEffect, useRef } from "react";
import type { ReactNode, RefObject } from "react";
import { useBlocker } from "react-router";
import { t } from "../i18n/t";
import { useConfirm } from "../ui";

// Guards unsaved changes: a navigation to another path asks first, and a reload or a closed tab gets the browser's own prompt.
// Render `dialog` somewhere in the screen. Set `skip.current = true` right before a navigation that follows a successful save.
// `flush`, when it returns a promise, saves instead of asking: true lets the navigation go on, false asks after all;
// it returns null when a save cannot help (offline, failed, conflict).
export function useLeaveGuard(dirty: boolean, flush?: () => Promise<boolean> | null): { dialog: ReactNode; skip: RefObject<boolean> } {
  const leave = useConfirm();
  const dirtyRef = useRef(dirty);
  dirtyRef.current = dirty;
  const flushRef = useRef(flush);
  flushRef.current = flush;
  const skip = useRef(false);

  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) => dirtyRef.current && !skip.current && currentLocation.pathname !== nextLocation.pathname,
  );
  useEffect(() => {
    if (blocker.state !== "blocked") return;
    const ask = () =>
      void leave
        .confirm({ title: t("editor.leaveTitle"), message: t("editor.leaveBody"), confirmLabel: t("editor.leave"), cancelLabel: t("editor.stay"), destructive: true })
        .then((ok) => (ok ? blocker.proceed() : blocker.reset()));
    const saving = flushRef.current?.() ?? null;
    if (saving) void saving.then((saved) => (saved ? blocker.proceed() : ask()), ask);
    else ask();
    // Asks once per blocked navigation.
  }, [blocker.state]);

  useEffect(() => {
    if (!dirty) return;
    const warn = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = ""; // some browsers show the prompt only when this is set
    };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);

  return { dialog: leave.dialog, skip };
}
