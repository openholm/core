import { useCallback, useEffect, useRef } from "react";
import { useLocation, useNavigate } from "react-router";
import { usePhone } from "../../ui/usePhone";

// What lies over the text of a document on a phone: a block's fields, the page details or the preview.
export type Layer = { kind: "block"; id: string; field?: string } | { kind: "details" } | { kind: "preview" };

interface LayerState {
  phoneLayer?: Layer;
}

export interface Layers {
  layer: Layer | null;
  // then runs once the layer shows.
  open: (layer: Layer, then?: () => void) => void;
  // then runs once the text shows again.
  close: (then?: () => void) => void;
}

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

  const open = useCallback((next: Layer, then?: () => void) => {
    const { location: at, layer: shown, navigate: go } = now.current;
    after.current = then ?? null;
    void go(at.pathname + at.search, { state: { ...(at.state as object | null), phoneLayer: next }, replace: shown !== null });
  }, []);

  const close = useCallback((then?: () => void) => {
    const { location: at, layer: shown, navigate: go } = now.current;
    if (shown === null) {
      then?.();
      return;
    }
    if (leaving.current === at.key) return;
    leaving.current = at.key;
    after.current = then ?? null;
    void go(-1);
  }, []);

  return { layer, open, close };
}
