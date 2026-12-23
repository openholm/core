import { useRef, useState } from "react";
import type { Mode } from "../preview/Stage";

export type PanelSection = "document" | "cover" | "seo" | "translations" | "menu" | "parent" | "usedon" | "history" | "checklist";

// Open by default in Edit, collapsed to the rail in Split.
const DEFAULT_OPEN: Record<Mode, boolean> = { edit: true, split: false, preview: false };
const key = (mode: Mode) => `openholm.panel.${mode}`;

function stored(mode: Mode): boolean {
  try {
    const v = localStorage.getItem(key(mode));
    return v === null ? DEFAULT_OPEN[mode] : v === "open";
  } catch {
    return DEFAULT_OPEN[mode];
  }
}

// The document panel or its icon rail, remembered per mode (storage may be unavailable: then the defaults).
// `reveal` names the section a rail icon or a jump asked for; it bumps on every ask so the panel scrolls to it again.
export function usePanel(mode: Mode) {
  const [open, setOpenState] = useState(() => ({ edit: stored("edit"), split: stored("split"), preview: false }));
  const [expanded, setExpanded] = useState<ReadonlySet<PanelSection>>(() => new Set());
  const [reveal, setReveal] = useState<{ section: PanelSection; n: number } | null>(null);

  function setOpen(next: boolean) {
    setOpenState((o) => ({ ...o, [mode]: next }));
    try {
      localStorage.setItem(key(mode), next ? "open" : "closed");
    } catch {
      // Not remembered; the panel still opens or closes now.
    }
  }

  function toggle(section: PanelSection) {
    setExpanded((s) => {
      const next = new Set(s);
      if (!next.delete(section)) next.add(section);
      return next;
    });
  }

  // Opens the panel on a section ("cover" is a field of the document part, not a section of its own).
  function show(section: PanelSection) {
    if (!open[mode]) setOpen(true);
    if (section !== "document" && section !== "cover") setExpanded((s) => (s.has(section) ? s : new Set([...s, section])));
    setReveal((r) => ({ section, n: (r?.n ?? 0) + 1 }));
  }

  // True once per ask: the panel takes the focus for an ask one time, not again when it is remounted (another mode).
  const claimed = useRef(0);
  function claim(n: number): boolean {
    if (n <= claimed.current) return false;
    claimed.current = n;
    return true;
  }

  return { open: open[mode], setOpen, expanded, toggle, reveal, show, claim };
}

export type PanelState = ReturnType<typeof usePanel>;
