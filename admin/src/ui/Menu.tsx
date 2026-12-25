import { Ellipsis } from "lucide-react";
import type { ComponentProps, KeyboardEvent, ReactNode } from "react";
import { useCallback, useId, useRef, useState } from "react";
import { t } from "../i18n/t";
import styles from "./Menu.module.css";
import type { MenuItem } from "./MenuPopover";
import { MenuPopover } from "./MenuPopover";

export type { MenuItem } from "./MenuPopover";

export interface MenuProps {
  // Accessible name of the trigger button.
  label?: string;
  items: MenuItem[];
  // Visible trigger content; defaults to a "more" icon.
  trigger?: ReactNode;
  align?: "start" | "end";
  // Name of the menu itself when it differs from the trigger's.
  menuLabel?: string;
  // Controlled open state (a menu another control opens); uncontrolled when undefined.
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  // Drawn above the items, on a phone only (there the menu is a sheet).
  header?: ReactNode;
  // More props of the trigger button, e.g. a drag handle's.
  triggerProps?: Omit<ComponentProps<"button">, "type" | "onClick" | "onKeyDown" | "aria-label" | "aria-haspopup" | "aria-expanded" | "aria-controls">;
}

// Menu button: Enter/Space/ArrowDown open it, arrows + Home/End move, Escape closes and returns focus to the trigger.
// The popover (MenuPopover) lives in a portal on body, or in the enclosing dialog (fixed position).
export function Menu({ label, items, trigger, align = "end", menuLabel, open: shown, onOpenChange, header, triggerProps }: MenuProps) {
  const [inner, setInner] = useState(false);
  const open = shown ?? inner;
  const setOpen = (next: boolean) => {
    if (shown === undefined) setInner(next);
    onOpenChange?.(next);
  };
  const menuId = useId();
  const wrap = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  // Which item gets focus when the menu opens (-1 = last).
  const startAt = useRef(0);

  // Inside a dialog the popover joins it and stacks above it.
  const dialogHost = open ? (triggerRef.current?.closest<HTMLElement>('[role="dialog"]') ?? null) : null;
  const anchor = useCallback(() => triggerRef.current?.getBoundingClientRect() ?? null, []);
  const inside = useCallback(() => wrap.current, []);

  function close(returnFocus: boolean) {
    setOpen(false);
    if (returnFocus) triggerRef.current?.focus();
  }

  function onTriggerKeyDown(e: KeyboardEvent) {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      startAt.current = e.key === "ArrowUp" ? -1 : 0;
      setOpen(true);
    }
  }

  return (
    <div ref={wrap} className={styles.wrap}>
      <button
        {...triggerProps}
        ref={triggerRef}
        type="button"
        aria-label={label ?? t("ui.menu.more")}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? menuId : undefined}
        className={`${trigger ? styles.textTrigger : styles.trigger} ${triggerProps?.className ?? ""}`}
        onClick={() => {
          startAt.current = 0;
          setOpen(!open);
        }}
        onKeyDown={onTriggerKeyDown}
      >
        {trigger ?? <Ellipsis size={16} aria-hidden="true" />}
      </button>
      {open && (
        <MenuPopover
          id={menuId}
          label={menuLabel ?? label ?? t("ui.menu.more")}
          items={items}
          anchor={anchor}
          align={align}
          startAt={startAt.current}
          inside={inside}
          host={dialogHost}
          header={header}
          onClose={close}
        />
      )}
    </div>
  );
}
