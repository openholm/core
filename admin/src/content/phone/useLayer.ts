import { useCallback, useEffect, useRef } from "react";
import { useLocation, useNavigate } from "react-router";
import { usePhone } from "../../ui/usePhone";
import type { Place } from "../canvas/insert";

// What lies over the text of a document on a phone: a block's fields, the page details, the preview, the list of blocks
// or the choice of a block to add.
export type Layer = { kind: "block"; id: string; field?: string } | { kind: "details" } | { kind: "preview" } | { kind: "blocks" } | { kind: "add"; place: Place };

interface LayerState {
  phoneLayer?: Layer;
  // How many layers lie over each other, 1 when missing.
  phoneDepth?: number;
}

export interface Layers {
  layer: Layer | null;
  // then runs once the layer shows. It takes the place of the open one, or lies over it (over): Back returns there.
  open: (layer: Layer, then?: () => void, over?: boolean) => void;
  // Leaves the layer on top; then runs once what lies under it shows again.
  close: (then?: () => void) => void;
  // Leaves all layers; then runs once the text shows again.
  closeAll: (then?: () => void) => void;
}

const depthOf = (state: unknown) => (state as LayerState | null)?.phoneDepth ?? 1;

// The layer is kept in the state of the history entry, at the same address, so the phone's Back closes it and leaves
// the document only after that. Null above 720 px, where the panel and the modes serve instead.
export function useLayer(): Layers {
  const phone = usePhone();
  const location = useLocation();
  const navigate = useNavigate();
  const layer = phone ? ((location.state as LayerState | null)?.phoneLayer ?? null) : null;

  const now = useRef({ location, layer, navigate });
  now.current = { location, layer, navigate };
  const after = useRef<(() => void) | null>(null);
  // The history entry being left: a second close before the first took effect does nothing.
  const leaving = useRef("");

  useEffect(() => {
    leaving.current = "";
    const run = after.current;
    after.current = null;
    run?.();
  }, [location.key]);

  const open = useCallback((next: Layer, then?: () => void, over = false) => {
    const { location: at, layer: shown, navigate: go } = now.current;
    after.current = then ?? null;
    const depth = shown === null ? 0 : depthOf(at.state);
    const above = shown === null || over;
    void go(at.pathname + at.search, { state: { ...(at.state as object | null), phoneLayer: next, phoneDepth: above ? depth + 1 : depth }, replace: !above });
  }, []);

  const leave = useCallback((all: boolean, then?: () => void) => {
    const { location: at, layer: shown, navigate: go } = now.current;
    if (shown === null) {
      then?.();
      return;
    }
    if (leaving.current === at.key) return;
    leaving.current = at.key;
    after.current = then ?? null;
    void go(all ? -depthOf(at.state) : -1);
  }, []);
  const close = useCallback((then?: () => void) => leave(false, then), [leave]);
  const closeAll = useCallback((then?: () => void) => leave(true, then), [leave]);

  return { layer, open, close, closeAll };
}
