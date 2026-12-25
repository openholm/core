import type { KeyboardEvent, PointerEvent, ReactNode, RefObject } from "react";
import { useEffect, useRef, useState } from "react";
import type { CanvasHandle } from "../content/canvas/Canvas";
import { t } from "../i18n/t";
import { Segmented } from "../ui";
import styles from "./preview.module.css";

export type Mode = "edit" | "split" | "preview";

const MODES: Mode[] = ["edit", "split", "preview"];

export function ModeSwitch({ value, onChange }: { value: Mode; onChange: (m: Mode) => void }) {
  return <Segmented label={t("preview.modes")} className={styles.modes} value={value} onChange={(v) => onChange(v as Mode)} options={MODES.map((m) => ({ value: m, label: t(`preview.mode.${m}`) }))} />;
}

// The preview on a phone is a layer over the text: whether it shows, and how to show and leave it.
export interface PhonePreview {
  shown: boolean;
  open: () => void;
  close: () => void;
}

// Edit / Split / Preview, the block selected in the canvas, and clicks coming from the preview. A phone has no Split: a click
// in the preview there leads back to Edit.
export function usePreviewMode(canvas: RefObject<CanvasHandle | null>, phone?: PhonePreview) {
  const [chosen, setChosen] = useState<Mode>("edit");
  const mode: Mode = phone ? (phone.shown ? "preview" : "edit") : chosen;
  const setMode = (next: Mode) => {
    if (!phone) setChosen(next);
    else if (next === "preview") phone.open();
    else phone.close();
  };
  const setModeRef = useRef(setMode);
  setModeRef.current = setMode;
  const [selected, setSelectedState] = useState<string | null>(null);
  // The block selected by a click in the preview: the canvas rings it until the selection moves on.
  const [fromPreview, setFromPreview] = useState<string | null>(null);
  // Work from the full preview, done once Split shows the canvas.
  const pending = useRef<(() => void) | null>(null);

  useEffect(() => {
    const run = pending.current;
    if (run === null || mode === "preview") return;
    pending.current = null;
    run();
  }, [mode]);

  // Esc leaves the full preview (a dialog on top handles its own Esc).
  useEffect(() => {
    if (mode !== "preview") return;
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key === "Escape" && !e.defaultPrevented) setModeRef.current("edit");
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [mode]);

  function setSelected(block: string | null) {
    setSelectedState(block);
    setFromPreview((b) => (b === block ? b : null));
  }

  function select(block: string, field?: string) {
    if (!canvas.current?.select(block, field)) return;
    setSelectedState(block);
    setFromPreview(block);
  }

  // Runs now, or after leaving the full preview for Split (Edit on a phone).
  function inCanvas(run: () => void) {
    if (mode !== "preview") {
      run();
      return;
    }
    pending.current = run;
    setMode(phone ? "edit" : "split");
  }

  const selectFromPreview = (block: string, field?: string) => inCanvas(() => select(block, field));

  return { mode, setMode, selected, setSelected, fromPreview, selectFromPreview, inCanvas };
}

// Share of the editor column in Split, in percent.
const SPLIT_MIN = 25;
const SPLIT_MAX = 75;
// About 520 : 640, the default Split columns.
const SPLIT_DEFAULT = 45;
const SPLIT_STEP = 5;
const clampSplit = (n: number) => Math.min(SPLIT_MAX, Math.max(SPLIT_MIN, Math.round(n)));

// Remembered per content type; storage may be unavailable (private mode), then the default is used.
// set() applies a width; save() remembers it (after a drag ends, not on every move).
function useSplitWidth(type: string): { width: number; set: (n: number) => void; save: (n: number) => void } {
  const key = `openholm.split.${type}`;
  const [width, setWidth] = useState(() => {
    try {
      const n = Number.parseInt(localStorage.getItem(key) ?? "", 10);
      return Number.isFinite(n) ? clampSplit(n) : SPLIT_DEFAULT;
    } catch {
      return SPLIT_DEFAULT;
    }
  });
  const set = (n: number) => setWidth(clampSplit(n));
  function save(n: number) {
    set(n);
    try {
      localStorage.setItem(key, String(clampSplit(n)));
    } catch {
      // Not remembered; the width still applies now.
    }
  }
  return { width, set, save };
}

interface DividerProps {
  box: RefObject<HTMLDivElement | null>;
  value: number;
  // While dragging.
  onChange: (n: number) => void;
  // A finished drag or a key press.
  onCommit: (n: number) => void;
}

function Divider({ box, value, onChange, onCommit }: DividerProps) {
  function onPointerDown(e: PointerEvent<HTMLDivElement>) {
    e.preventDefault();
    // Captured, so the drag goes on over the preview frame.
    e.currentTarget.setPointerCapture?.(e.pointerId);
  }
  const at = (e: PointerEvent<HTMLDivElement>) => {
    const r = box.current?.getBoundingClientRect();
    return r && r.width > 0 ? ((e.clientX - r.left) / r.width) * 100 : null;
  };
  function onPointerMove(e: PointerEvent<HTMLDivElement>) {
    if (!e.currentTarget.hasPointerCapture?.(e.pointerId)) return;
    const n = at(e);
    if (n !== null) onChange(n);
  }
  function onPointerUp(e: PointerEvent<HTMLDivElement>) {
    if (!e.currentTarget.hasPointerCapture?.(e.pointerId)) return;
    e.currentTarget.releasePointerCapture?.(e.pointerId);
    const n = at(e);
    onCommit(n ?? value);
  }
  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    const next = { ArrowLeft: value - SPLIT_STEP, ArrowRight: value + SPLIT_STEP, Home: SPLIT_MIN, End: SPLIT_MAX }[e.key];
    if (next === undefined) return;
    e.preventDefault();
    onCommit(next);
  }
  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label={t("preview.resize")}
      aria-valuenow={value}
      aria-valuemin={SPLIT_MIN}
      aria-valuemax={SPLIT_MAX}
      tabIndex={0}
      className={styles.divider}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onKeyDown={onKeyDown}
    >
      <span className={styles.grip} />
    </div>
  );
}

export interface StageProps {
  type: string;
  mode: Mode;
  // The canvas column; it stays mounted in every mode so its document and undo history survive.
  editor: ReactNode;
  // The document panel or its rail; not shown in the full preview.
  panel: ReactNode;
  preview: ReactNode;
  // The media drawer, left of the canvas; not shown in the full preview.
  drawer?: ReactNode;
  // On a phone the text alone: the panel and the preview are screens over it.
  phone?: boolean;
}

// Lays the editor, the preview and the document panel out for the mode.
export function Stage({ type, mode, editor, panel, preview, drawer, phone = false }: StageProps) {
  const split = useSplitWidth(type);
  const work = useRef<HTMLDivElement>(null);
  const isSplit = mode === "split";
  // The canvas keeps its place in the tree, so crossing 720 px never remounts it.
  return (
    <div className={styles.stage}>
      {drawer && mode !== "preview" && <div className={styles.side}>{drawer}</div>}
      <div ref={work} className={styles.work}>
        <div className={`${styles.editor} ${isSplit ? styles.editorSplit : ""}`} hidden={mode === "preview" && !phone} style={isSplit ? { flex: `0 0 ${split.width}%` } : undefined}>
          <div className={isSplit ? styles.splitColumn : styles.editColumn}>{editor}</div>
        </div>
        {isSplit && <Divider box={work} value={split.width} onChange={split.set} onCommit={split.save} />}
        {mode !== "edit" && !phone && (
          <section className={styles.site} aria-label={t("preview.frame")}>
            {preview}
          </section>
        )}
      </div>
      {!phone && (
        <div className={styles.side} hidden={mode === "preview"}>
          {panel}
        </div>
      )}
    </div>
  );
}
