import type { ReactNode } from "react";
import { useEffect, useRef } from "react";
import styles from "./TopBar.module.css";

interface Props {
  open: boolean;
  onClose: () => void;
  // The button that opens it; it stays in place and gets the focus back on Escape.
  trigger: ReactNode;
  children: ReactNode;
  align?: "start" | "end";
  width?: number;
}

// A panel under a top-bar button (site menu, bell). Escape and a click outside close it.
export function Popover({ open, onClose, trigger, children, align = "start", width = 280 }: Props) {
  const wrap = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const outside = (e: MouseEvent) => {
      if (wrap.current && !wrap.current.contains(e.target as Node)) onClose();
    };
    const esc = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      onClose();
      wrap.current?.querySelector<HTMLElement>("button")?.focus();
    };
    document.addEventListener("mousedown", outside);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("mousedown", outside);
      document.removeEventListener("keydown", esc);
    };
  }, [open, onClose]);
  return (
    <div ref={wrap} className={styles.popWrap}>
      {trigger}
      {open && (
        <div className={`${styles.pop} ${align === "end" ? styles.popEnd : ""}`} style={{ width }}>
          {children}
        </div>
      )}
    </div>
  );
}
