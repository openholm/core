import type { KeyboardEvent, ReactNode } from "react";
import { Fragment, useEffect, useLayoutEffect, useRef } from "react";
import { createPortal } from "react-dom";
import styles from "./Menu.module.css";
import { Sheet } from "./Sheet";
import { usePhone } from "./usePhone";

// Space kept between the popover and the viewport edge, and between popover and its anchor.
const EDGE = 8;
const GAP = 4;

export interface MenuItem {
  id: string;
  label: string;
  icon?: ReactNode;
  // Quiet text on the right of the item (a tab's language in the overflow menu).
  hint?: string;
  danger?: boolean;
  disabled?: boolean;
  // A line above the item, setting it apart (as before "Remove from field").
  separator?: boolean;
  onSelect: () => void;
}

export interface MenuPopoverProps {
  id?: string;
  label: string;
  items: MenuItem[];
  // The rect the popover hangs from: a trigger button, or a zero-size rect at a pointer.
  anchor: () => DOMRect | null;
  align?: "start" | "end";
  // Which item gets focus when the popover opens (-1 = last).
  startAt?: number;
  // Element whose clicks do not count as "outside" (the trigger toggles on its own).
  inside?: () => Element | null;
  // Element the popover joins when it is inside a dialog (a modal hides its siblings from assistive tech).
  host?: HTMLElement | null;
  // Drawn above the items, on a phone only.
  header?: ReactNode;
  // returnFocus: Escape, Tab or a picked item (the caller refocuses); false for an outside click.
  onClose: (returnFocus: boolean) => void;
}

// The open popover of a menu: placed under (or, when cramped, above) its anchor, kept inside the viewport, arrows +
// Home/End move, Escape and Tab close. It lives in a portal on body, or in the enclosing dialog, so a card with
// overflow: hidden never clips it. On a phone the same menu is a sheet from the bottom.
export function MenuPopover({ id, label, items, anchor, align = "end", startAt = 0, inside, host, header, onClose }: MenuPopoverProps) {
  const phone = usePhone();
  const menuRef = useRef<HTMLDivElement>(null);
  const itemRefs = useRef<(HTMLButtonElement | null)[]>([]);
  const anchorRef = useRef(anchor);
  anchorRef.current = anchor;
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  const insideRef = useRef(inside);
  insideRef.current = inside;

  const enabled = items.map((it, n) => (it.disabled ? -1 : n)).filter((n) => n >= 0);

  // Follow the anchor on scroll and resize.
  useLayoutEffect(() => {
    if (phone) return;
    function place() {
      const menu = menuRef.current;
      const a = anchorRef.current();
      if (!menu || !a) return;
      const m = menu.getBoundingClientRect();
      const vw = window.innerWidth;
      const vh = window.innerHeight;
      const wanted = align === "end" ? a.right - m.width : a.left;
      const left = Math.max(EDGE, Math.min(wanted, vw - EDGE - m.width));
      const below = vh - a.bottom - GAP;
      const above = a.top - GAP;
      const flip = below < m.height && above > below;
      const top = flip ? Math.max(EDGE, a.top - GAP - m.height) : a.bottom + GAP;
      menu.style.left = `${left}px`;
      menu.style.top = `${top}px`;
    }
    place();
    window.addEventListener("resize", place);
    // Capture phase: scroll does not bubble, and any scroll container may move the anchor.
    window.addEventListener("scroll", place, true);
    return () => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
    };
  }, [align, items.length, anchor, phone]);

  useEffect(() => {
    const target = startAt < 0 ? enabled[enabled.length - 1] : enabled[0];
    if (target !== undefined) itemRefs.current[target]?.focus();
    // Focus moves in once, when the popover opens.
  }, []);

  useEffect(() => {
    // A sheet closes from its own scrim.
    if (phone) return;
    function onPointerDown(e: MouseEvent) {
      const node = e.target as Node;
      if (menuRef.current?.contains(node) || insideRef.current?.()?.contains(node)) return;
      closeRef.current(false);
    }
    document.addEventListener("mousedown", onPointerDown);
    return () => document.removeEventListener("mousedown", onPointerDown);
  }, [phone]);

  function onKeyDown(e: KeyboardEvent) {
    const current = itemRefs.current.findIndex((el) => el === document.activeElement);
    const at = enabled.indexOf(current);
    let next: number | undefined;
    switch (e.key) {
      case "ArrowDown":
        next = enabled[(at + 1) % enabled.length];
        break;
      case "ArrowUp":
        next = enabled[(at - 1 + enabled.length) % enabled.length];
        break;
      case "Home":
        next = enabled[0];
        break;
      case "End":
        next = enabled[enabled.length - 1];
        break;
      case "Escape":
        e.preventDefault();
        e.stopPropagation();
        onClose(true);
        return;
      case "Tab":
        // The popover sits at the end of body: hand focus back so Tab moves on from where the menu came from.
        onClose(true);
        return;
      default:
        return;
    }
    e.preventDefault();
    if (next !== undefined) itemRefs.current[next]?.focus();
  }

  function select(item: MenuItem) {
    // Close (and refocus) first so a dialog opened by onSelect restores focus to the right place later.
    onClose(true);
    item.onSelect();
  }

  const menu = (
    <div
      ref={menuRef}
      id={id}
      role="menu"
      aria-label={label}
      className={phone ? styles.sheetMenu : `${styles.menu} ${host ? styles.aboveModal : ""}`}
      // Inline so the popover never lands in flow, even before the stylesheet applies.
      style={phone ? undefined : { position: "fixed", top: 0, left: 0 }}
      onKeyDown={onKeyDown}
    >
      {items.map((item, i) => (
        <Fragment key={item.id}>
          {item.separator && <div role="separator" className={styles.separator} />}
          <button
            ref={(el) => {
              itemRefs.current[i] = el;
            }}
            type="button"
            role="menuitem"
            tabIndex={-1}
            disabled={item.disabled}
            className={`${styles.item} ${item.danger ? styles.danger : ""}`}
            onClick={() => select(item)}
          >
            {item.icon}
            <span className={styles.label}>{item.label}</span>
            {item.hint !== undefined && <span className={styles.hint}>{item.hint}</span>}
          </button>
        </Fragment>
      ))}
    </div>
  );

  if (phone) {
    return (
      <Sheet label={label} role="menu" host={host} onClose={() => onClose(true)}>
        {header}
        {menu}
      </Sheet>
    );
  }
  return createPortal(menu, host ?? document.body);
}
