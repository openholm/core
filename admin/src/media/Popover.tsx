import type { ReactNode } from "react";
import { useEffect, useId, useRef, useState } from "react";
import styles from "./library.module.css";

export interface PopoverProps {
  // The dialog's name.
  label: string;
  // The trigger's content and class (a filter chip, a bulk bar button).
  trigger: ReactNode;
  triggerClass: string;
  // Extra name of the trigger when its content says more ("Type Video").
  triggerLabel?: string;
  // The panel; close() shuts it and gives focus back to the trigger.
  children: (close: () => void) => ReactNode;
  // Opens on mount (a step another control started).
  startOpen?: boolean;
}

// A small panel under a button (the library's filter and bulk menus, which hold inputs): Escape or a click outside
// closes it.
export function Popover({ label, trigger, triggerClass, triggerLabel, children, startOpen = false }: PopoverProps) {
  const [open, setOpen] = useState(startOpen);
  const id = useId();
  const wrap = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    panel.current?.querySelector<HTMLElement>("input, button")?.focus();
    const onDown = (e: MouseEvent) => {
      if (!wrap.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [open]);

  const close = () => {
    setOpen(false);
    button.current?.focus();
  };

  return (
    <div ref={wrap} className={styles.popWrap}>
      <button
        ref={button}
        type="button"
        className={triggerClass}
        aria-label={triggerLabel}
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => setOpen((o) => !o)}
      >
        {trigger}
      </button>
      {open && (
        <div
          ref={panel}
          id={id}
          role="dialog"
          aria-label={label}
          className={styles.pop}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              e.stopPropagation();
              close();
            }
          }}
        >
          {children(close)}
        </div>
      )}
    </div>
  );
}
