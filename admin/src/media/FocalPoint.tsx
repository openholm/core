import type { KeyboardEvent, MouseEvent, PointerEvent } from "react";
import { useEffect, useRef, useState } from "react";
import { t } from "../i18n/t";
import type { MediaItem } from "./api";
import { thumbUrl } from "./api";
import type { MediaCrop } from "./drawerApi";
import { cropPosition, humanize } from "./drawerFormat";
import styles from "./drawer.module.css";

type Focal = { x: number; y: number };

// Arrow keys move the point by this share of the image; with Shift by a tenth of it.
const STEP = 0.05;
// Keys pressed one after another save once, this long after the last.
const SAVE_AFTER_MS = 400;

const round = (v: number) => Math.round(Math.min(1, Math.max(0, v)) * 1000) / 1000;
const pct = (v: number) => Math.round(v * 100);

export interface FocalPointProps {
  site: number;
  item: MediaItem;
  // Up to three fill presets of the theme.
  crops: MediaCrop[];
  // media.manage: the point may be moved.
  canEdit: boolean;
  // Resolves false when the point was not saved.
  onSave: (focal: Focal) => Promise<boolean>;
}

// An image's preview with its focal point and the crops the theme's fill presets make of it.
// A click on the image moves the point, so does dragging it (mouse, touch or pen) and so do the arrow keys on the
// point itself. A drag moves the point and the crops live and saves once, when it is let go.
export function FocalPoint({ site, item, crops, canEdit, onSave }: FocalPointProps) {
  const [focal, setFocal] = useState<Focal>(item.focal);
  const pending = useRef<{ timer: number; focal: Focal } | null>(null);
  // Saves out now: the point shown is the newest asked for, not an answer to an earlier one.
  const inflight = useRef(0);
  // The pointer that holds the point, while one does.
  const drag = useRef<{ id: number; last: Focal } | null>(null);
  const [dragging, setDragging] = useState(false);
  // The click that ends a pointer gesture is part of it: it must not save a second time.
  const gesture = useRef(false);
  const imageRef = useRef<HTMLImageElement>(null);
  const { x, y } = item.focal;
  const saved = useRef({ x, y });
  saved.current = { x, y };
  const onSaveRef = useRef(onSave);
  onSaveRef.current = onSave;
  const src = thumbUrl(site, item.pid, item.version);

  function send(f: Focal) {
    inflight.current++;
    void onSaveRef.current(f).then((ok) => {
      inflight.current--;
      // Not saved: the point goes back to where the file has it.
      if (!ok && inflight.current === 0 && !pending.current && !drag.current) setFocal(saved.current);
    });
  }
  const save = useRef(send);
  save.current = send;

  // The point as saved elsewhere.
  useEffect(() => {
    if (!pending.current && inflight.current === 0 && !drag.current) setFocal({ x, y });
  }, [x, y]);

  // A move waiting for its save goes out when the drawer moves on.
  useEffect(
    () => () => {
      if (!pending.current) return;
      window.clearTimeout(pending.current.timer);
      save.current(pending.current.focal);
      pending.current = null;
    },
    [item.pid],
  );

  function moveTo(next: Focal, later: boolean) {
    setFocal(next);
    if (pending.current) window.clearTimeout(pending.current.timer);
    pending.current = null;
    if (!later) {
      send(next);
      return;
    }
    const timer = window.setTimeout(() => {
      pending.current = null;
      save.current(next);
    }, SAVE_AFTER_MS);
    pending.current = { timer, focal: next };
  }

  // The point under the pointer, as shares of the image (0 to 1: past an edge it stays on the edge).
  function under(e: { clientX: number; clientY: number }): Focal | null {
    const r = imageRef.current?.getBoundingClientRect();
    if (!r || r.width <= 0 || r.height <= 0) return null;
    return { x: round((e.clientX - r.left) / r.width), y: round((e.clientY - r.top) / r.height) };
  }

  function onClick(e: MouseEvent<HTMLImageElement>) {
    if (gesture.current) {
      gesture.current = false;
      return;
    }
    const next = under(e);
    if (next) moveTo(next, false);
  }

  function onPointerDown(e: PointerEvent<HTMLElement>) {
    // The main button of a mouse, a finger or a pen; one pointer at a time.
    if (e.button !== 0 || drag.current) return;
    const next = under(e);
    if (!next) return;
    gesture.current = true;
    // Captured, so the drag goes on over the crops and outside the image.
    e.currentTarget.setPointerCapture?.(e.pointerId);
    drag.current = { id: e.pointerId, last: next };
    setDragging(true);
    // A key press waiting for its save is overtaken by the drag.
    if (pending.current) window.clearTimeout(pending.current.timer);
    pending.current = null;
    setFocal(next);
  }

  function onPointerMove(e: PointerEvent<HTMLElement>) {
    if (drag.current?.id !== e.pointerId) return;
    const next = under(e);
    if (!next) return;
    drag.current.last = next;
    setFocal(next);
  }

  function onPointerUp(e: PointerEvent<HTMLElement>) {
    const d = drag.current;
    if (d?.id !== e.pointerId) return;
    drag.current = null;
    setDragging(false);
    e.currentTarget.releasePointerCapture?.(e.pointerId);
    // The click of this gesture comes right after; one that never comes must not swallow a later one.
    window.setTimeout(() => (gesture.current = false), 0);
    moveTo(under(e) ?? d.last, false);
  }

  // The system took the pointer (a touch turned into a scroll, say): the point goes back, nothing is saved.
  function onPointerCancel(e: PointerEvent<HTMLElement>) {
    if (drag.current?.id !== e.pointerId) return;
    drag.current = null;
    gesture.current = false;
    setDragging(false);
    setFocal(saved.current);
  }

  function onKeyDown(e: KeyboardEvent<HTMLButtonElement>) {
    const step = e.shiftKey ? STEP / 10 : STEP;
    const by: Record<string, Focal> = { ArrowLeft: { x: -step, y: 0 }, ArrowRight: { x: step, y: 0 }, ArrowUp: { x: 0, y: -step }, ArrowDown: { x: 0, y: step } };
    const d = by[e.key];
    if (!d) return;
    e.preventDefault();
    e.stopPropagation();
    moveTo({ x: round(focal.x + d.x), y: round(focal.y + d.y) }, true);
  }

  const at = { left: `${focal.x * 100}%`, top: `${focal.y * 100}%` };
  return (
    <>
      <div className={styles.preview}>
        <span
          className={`${styles.focalFrame} ${canEdit ? styles.focalDrag : ""} ${dragging ? styles.focalDragging : ""}`}
          onPointerDown={canEdit ? onPointerDown : undefined}
          onPointerMove={canEdit ? onPointerMove : undefined}
          onPointerUp={canEdit ? onPointerUp : undefined}
          onPointerCancel={canEdit ? onPointerCancel : undefined}
        >
          <img
            ref={imageRef}
            src={src}
            draggable={false}
            alt={canEdit ? t("media.file.focalImage") : ""}
            className={`${styles.focalImage} ${canEdit ? styles.focalEditable : ""}`}
            onClick={canEdit ? onClick : undefined}
          />
          {canEdit ? (
            <button
              type="button"
              className={styles.point}
              style={at}
              aria-label={t("media.file.focalPoint", { x: pct(focal.x), y: pct(focal.y) })}
              onKeyDown={onKeyDown}
              onBlur={() => {
                // Leaving the point saves at once.
                if (!pending.current) return;
                window.clearTimeout(pending.current.timer);
                const f = pending.current.focal;
                pending.current = null;
                send(f);
              }}
            />
          ) : (
            <span className={styles.point} style={at} aria-hidden="true" />
          )}
        </span>
      </div>
      <div className={styles.block}>
        <div className={styles.secTitle}>{t("media.file.focal")}</div>
        {crops.length > 0 && (
          <ul className={styles.crops} aria-label={t("media.file.crops")} style={{ gridTemplateColumns: crops.map((c) => `${c.width / c.height}fr`).join(" ") }}>
            {crops.map((c) => (
              <li key={c.name}>
                <span className={styles.crop} style={{ aspectRatio: `${c.width} / ${c.height}` }}>
                  <img src={src} alt="" style={{ objectPosition: cropPosition(focal, item.width, item.height, c) }} />
                </span>
                <span className={styles.cropLabel}>{t("media.file.crop", { name: humanize(c.name), w: c.width, h: c.height })}</span>
              </li>
            ))}
          </ul>
        )}
        {canEdit && <p className={styles.help}>{t("media.file.focalHelp")}</p>}
      </div>
    </>
  );
}
