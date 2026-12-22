// The admin side of the preview bridge; the site side is openholm.com/core/preview/bridge.js.
// Messages are data only: a block id is used to look a block up, never to build a selector or markup.

// What the tag on the selected block asks for.
export type BlockAction = "insert-above" | "move" | "delete";

export type FromPreview =
  | { kind: "openholm-ready"; marks: number }
  | { kind: "openholm-select"; block: string; field?: string }
  | { kind: "openholm-field"; field: string }
  | { kind: "openholm-scroll"; y: number }
  | { kind: "openholm-action"; action: BlockAction; block: string };

// The label names the block on its tag in the page; without `actions` (a read-only user) the tag has no buttons.
export type ToPreview = { kind: "openholm-highlight"; block: string; label: string; actions: boolean } | { kind: "openholm-scroll-to"; y: number };

export interface BridgeHandlers {
  // The page loaded; marks = how many blocks it marked (0: the theme renders blocks without marks).
  onReady?: (marks: number) => void;
  // field: the JSON pointer of the clicked field inside the block's data, when the theme marks it.
  onSelect?: (block: string, field?: string) => void;
  // A field of the entry itself, as a pointer inside its fields ("/title").
  onField?: (field: string) => void;
  onScroll?: (y: number) => void;
  onAction?: (action: BlockAction, block: string) => void;
}

// Block ids are short; anything longer is not one of ours.
const MAX_ID = 128;
const MAX_FIELD = 512;
const ACTIONS: readonly string[] = ["insert-above", "move", "delete"];

const isId = (v: unknown): v is string => typeof v === "string" && v.length > 0 && v.length <= MAX_ID;

const isField = (v: unknown): v is string => typeof v === "string" && v.startsWith("/") && v.length <= MAX_FIELD;

// The shapes the preview may send, exactly (no extra keys); anything else is null.
export function parseMessage(data: unknown): FromPreview | null {
  if (typeof data !== "object" || data === null || Array.isArray(data)) return null;
  const d = data as Record<string, unknown>;
  const keys = Object.keys(d).length;
  switch (d["kind"]) {
    case "openholm-ready": {
      const marks = d["marks"];
      return keys === 2 && typeof marks === "number" && Number.isInteger(marks) && marks >= 0 ? { kind: "openholm-ready", marks } : null;
    }
    case "openholm-select": {
      const { block, field } = d;
      if (!isId(block)) return null;
      if (keys === 2) return { kind: "openholm-select", block };
      return keys === 3 && isField(field) ? { kind: "openholm-select", block, field } : null;
    }
    case "openholm-field": {
      const field = d["field"];
      return keys === 2 && isField(field) ? { kind: "openholm-field", field } : null;
    }
    case "openholm-scroll": {
      const y = d["y"];
      return keys === 2 && typeof y === "number" && Number.isFinite(y) ? { kind: "openholm-scroll", y } : null;
    }
    case "openholm-action": {
      const { action, block } = d;
      return keys === 3 && typeof action === "string" && ACTIONS.includes(action) && isId(block) ? { kind: "openholm-action", action: action as BlockAction, block } : null;
    }
    default:
      return null;
  }
}

// Listens to the page in `frame`: only messages from its window at the site origin, only the known shapes.
// Returns the function that stops listening.
export function listen(frame: HTMLIFrameElement, siteOrigin: string, handlers: BridgeHandlers): () => void {
  function onMessage(e: MessageEvent) {
    if (e.origin !== siteOrigin || e.source === null || e.source !== frame.contentWindow) return;
    const m = parseMessage(e.data);
    if (!m) return;
    if (m.kind === "openholm-ready") handlers.onReady?.(m.marks);
    else if (m.kind === "openholm-select") handlers.onSelect?.(m.block, m.field);
    else if (m.kind === "openholm-field") handlers.onField?.(m.field);
    else if (m.kind === "openholm-action") handlers.onAction?.(m.action, m.block);
    else handlers.onScroll?.(m.y);
  }
  window.addEventListener("message", onMessage);
  return () => window.removeEventListener("message", onMessage);
}

// Posts to the page in `frame`, addressed to the site origin only.
export function send(frame: HTMLIFrameElement, siteOrigin: string, message: ToPreview) {
  frame.contentWindow?.postMessage(message, siteOrigin);
}
