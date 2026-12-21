import { useCallback } from "react";
import type { MenuItem } from "./MenuPopover";
import { MenuPopover } from "./MenuPopover";

export interface ContextMenuProps {
  // Where the menu opens (a right click's point, or a focused element's corner); closed when null.
  at: { x: number; y: number } | null;
  items: MenuItem[];
  label: string;
  // Escape, Tab, an outside click or a picked item; the caller puts focus back where it belongs.
  onClose: () => void;
}

// A menu opened at a point rather than from a button (right click, Shift+F10), with the same keys and look as Menu.
export function ContextMenu({ at, items, label, onClose }: ContextMenuProps) {
  const x = at?.x;
  const y = at?.y;
  const anchor = useCallback(() => (x === undefined || y === undefined ? null : new DOMRect(x, y, 0, 0)), [x, y]);
  if (!at) return null;
  return <MenuPopover label={label} items={items} anchor={anchor} align="start" onClose={() => onClose()} />;
}
