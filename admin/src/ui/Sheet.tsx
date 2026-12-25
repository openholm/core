import type { KeyboardEvent, ReactNode } from "react";
import { useEffect, useRef } from "react";
import { createPortal } from "react-dom";
import styles from "./Sheet.module.css";
import { useCloseWatcher } from "./useCloseWatcher";

export interface SheetProps {
  label: string;
  onClose: () => void;
  children: ReactNode;
  // "menu": the content brings its own menu role, name and focus; the sheet is only its surface.
  role?: "dialog" | "menu";
  // Element the sheet joins when it opens from a dialog (a modal hides its siblings from assistive tech).
  host?: HTMLElement | null;
}

const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled])';

// A surface from the bottom of the screen: a scrim tap, Escape and the system Back close it, focus moves in and returns.
export function Sheet({ label, onClose, children, role = "dialog", host }: SheetProps) {
  const panel = useRef<HTMLDivElement>(null);
  useCloseWatcher(true, onClose);

  useEffect(() => {
    if (role === "menu") return;
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    (panel.current?.querySelector<HTMLElement>('[aria-current="page"]') ?? panel.current?.querySelector<HTMLElement>(FOCUSABLE) ?? panel.current)?.focus();
    return () => {
      if (opener?.isConnected) opener.focus();
    };
  }, [role]);

  useEffect(() => {
    const overflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      document.body.style.overflow = overflow;
    };
  }, []);

  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      onClose();
      return;
    }
    if (e.key !== "Tab" || role === "menu") return;
    const nodes = Array.from(panel.current?.querySelectorAll<HTMLElement>(FOCUSABLE) ?? []);
    const first = nodes[0];
    const last = nodes[nodes.length - 1];
    if (!first || !last) {
      e.preventDefault();
    } else if (e.shiftKey && (document.activeElement === first || document.activeElement === panel.current)) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  }

  return createPortal(
    <div
      className={`${styles.scrim} ${host ? styles.aboveModal : ""}`}
      data-scrim
      // On click, not on press: a press that removed the sheet would let the tap land on what lies under it.
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div ref={panel} data-sheet className={styles.sheet} tabIndex={-1} onKeyDown={onKeyDown} {...(role === "dialog" ? { role, "aria-modal": true, "aria-label": label } : {})}>
        <div className={styles.grip} aria-hidden="true" />
        {children}
      </div>
    </div>,
    host ?? document.body,
  );
}
