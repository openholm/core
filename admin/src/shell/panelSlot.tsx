import type { ReactNode } from "react";
import { createContext, useCallback, useContext, useEffect, useMemo, useState } from "react";
import { createPortal } from "react-dom";

interface SlotValue {
  el: HTMLElement | null;
  register: () => () => void;
  filled: boolean;
}

const SlotContext = createContext<SlotValue | null>(null);

// The section panel's slot: the element screens draw into, and how many of them do so now.
export function usePanelSlotState() {
  const [el, setEl] = useState<HTMLElement | null>(null);
  const [count, setCount] = useState(0);
  const register = useCallback(() => {
    setCount((n) => n + 1);
    return () => setCount((n) => n - 1);
  }, []);
  const filled = count > 0;
  const value = useMemo(() => ({ el, register, filled }), [el, register, filled]);
  return { setEl, filled, value };
}

export function PanelSlotProvider({ value, children }: { value: SlotValue; children: ReactNode }) {
  return <SlotContext value={value}>{children}</SlotContext>;
}

// Content a screen puts in the section panel (Inbox: its statuses and forms). While it is mounted the panel shows,
// unless the person folded it; the content then waits until the panel is back.
export function PanelContent({ children }: { children: ReactNode }) {
  const ctx = useContext(SlotContext);
  const register = ctx?.register;
  useEffect(() => register?.(), [register]);
  if (!ctx?.el) return null;
  return createPortal(children, ctx.el);
}

// Whether a screen fills the panel now.
export function usePanelFilled(): boolean {
  return useContext(SlotContext)?.filled ?? false;
}
