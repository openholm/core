import { createContext, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { tokens } from "../forms/pointer";
import { t } from "../i18n/t";
import { useToast } from "../ui";
import { uploadQueue, useUploadStates } from "./useUpload";
import { defaultAlt } from "./drag";
import type { MediaItem } from "./api";

// Where a photo from the phone goes once it is uploaded.
interface PhotoTarget {
  // The block's id; null for a field of the document.
  block: string | null;
  // The place inside the block's data, or inside the document's fields.
  path: string[];
  // What was there at the start: another value by the end means somebody chose otherwise.
  was: unknown;
  // The length of every list the path goes through: a list that changed may hold another item at that place.
  lengths: number[];
  name: string;
  // Joins the list at path (a gallery), up to max.
  append?: { max?: number };
  // Only the file, without an alt text (the dark version).
  plain?: boolean;
  // The place is gone (its list item was deleted).
  lost?: boolean;
  // Its failure was told already.
  told?: boolean;
}

export interface StartOptions {
  append?: { max?: number };
  plain?: boolean;
}

export interface PhotoLanding {
  // Uploads the file for the field at pointer ("/blocks/2/data/photo", "/fields/cover"); returns the upload's id.
  start: (pointer: string, file: File, opts?: StartOptions) => number;
  // A field still on screen says where its upload belongs now.
  move: (id: number, pointer: string) => void;
  // The list around a gallery moved it from the pointer `from` to `to` (the same when only a list changed): its uploads follow.
  follow: (id: number, from: string, to: string) => void;
  // The field of this upload went away: with its list item, or only with its screen.
  release: (id: number) => void;
  // The upload's place was removed.
  lose: (id: number) => void;
  // The upload for exactly this field, and all those for a place under it.
  uploadAt: (pointer: string) => number | null;
  uploadsUnder: (pointer: string) => number[];
  // An upload for a field of this block.
  uploadIn: (block: string) => number | null;
  // Something still uploads.
  busy: boolean;
}

export const PhotoLandingContext = createContext<PhotoLanding | null>(null);

export interface LandingOptions {
  site: number;
  // The language whose default alt text a photo brings.
  locale: string;
  // The id of the block at an index, now.
  blockAt: (index: number) => string | undefined;
  // A block's data, or the document's fields; undefined when the block is gone.
  read: (block: string | null) => unknown;
  write: (block: string | null, next: unknown) => boolean;
}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

function valueAt(root: unknown, path: string[]): unknown {
  let v = root;
  for (const key of path) v = Array.isArray(v) ? v[Number(key)] : isObject(v) && Object.hasOwn(v, key) ? v[key] : undefined;
  return v;
}

function lengthsOf(root: unknown, path: string[]): number[] {
  const out: number[] = [];
  let v = root;
  for (const key of path) {
    if (Array.isArray(v)) out.push(v.length);
    v = valueAt(v, [key]);
  }
  return out;
}

// root with the value at path replaced; undefined when the path leads nowhere.
function withValue(root: unknown, path: string[], next: unknown): unknown {
  const [key, ...rest] = path;
  if (key === undefined) return next;
  if (Array.isArray(root)) {
    const i = Number(key);
    if (!(i in root)) return undefined;
    const inner = withValue(root[i], rest, next);
    return inner === undefined ? undefined : root.map((x, n) => (n === i ? inner : x));
  }
  if (!isObject(root)) return undefined;
  const inner = withValue(root[key], rest, next);
  return inner === undefined ? undefined : { ...root, [key]: inner };
}

// Photos uploaded from a phone, tracked by the editor rather than by the field: a photo lands in its place also after
// the block's screen was left. When the place is gone or was changed, the file stays in Media and a toast says so.
export function usePhotoLanding(opts: LandingOptions): PhotoLanding {
  const toast = useToast();
  const latest = useRef({ ...opts, toast });
  latest.current = { ...opts, toast };
  const targets = useRef(new Map<number, PhotoTarget>());
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  const place = useCallback((pointer: string): { block: string | null; path: string[] } | null => {
    const all = tokens(pointer) ?? [];
    if (all[0] === "fields") return { block: null, path: all.slice(1) };
    const block = all[0] === "blocks" && all[2] === "data" ? latest.current.blockAt(Number(all[1])) : undefined;
    return block === undefined ? null : { block, path: all.slice(3) };
  }, []);
  // A target whose lists are as they were (a changed one may name another item).
  const stands = (target: PhotoTarget) => !target.lost && same(lengthsOf(latest.current.read(target.block), target.path), target.lengths);

  const land = useCallback((id: number, item: MediaItem) => {
    const target = targets.current.get(id);
    targets.current.delete(id);
    if (!target) return;
    const { read, write, locale, toast: tell } = latest.current;
    const stay = (key: string) => void tell.push({ message: t(key, { name: item.name }), tone: "info" });
    if (!alive.current) return stay("media.landing.left");
    const root = read(target.block);
    const now = valueAt(root, target.path);
    const value = target.plain ? { id: item.pid } : { id: item.pid, alt: defaultAlt(item, locale), ...(isObject(target.was) && "dark" in target.was ? { dark: target.was["dark"] } : {}) };
    let next: unknown;
    if (root !== undefined && stands(target)) {
      if (target.append) {
        const list = now === undefined ? [] : now;
        if (Array.isArray(list) && (target.append.max === undefined || list.length < target.append.max)) next = withValue(root, target.path, [...(list as unknown[]), value]);
      } else if (same(now, target.was)) next = withValue(root, target.path, value);
    }
    if (next === undefined || !write(target.block, next)) stay("media.landing.kept");
  }, []);

  // The editor is drawn again when an upload starts, so its states are followed from then on.
  const [, setStarted] = useState(0);
  const ids = [...targets.current.keys()];
  const states = useUploadStates(ids);
  // The same photo again: the file already in Media is the one meant. A dismissed upload has nothing to land.
  useEffect(() => {
    for (const id of [...targets.current.keys()]) {
      const u = uploadQueue().snapshot().find((x) => x.id === id);
      if (!u) targets.current.delete(id);
      else if (u.state === "duplicate") uploadQueue().keepExisting(id);
      else {
        // A block's card tells about its failed upload; a field of the document has no card to do it.
        const target = targets.current.get(id)!;
        const failed = u.state === "failed";
        if (failed && target.block === null && !target.told) latest.current.toast.push({ message: t("media.landing.failedField", { name: u.name }), tone: "error" });
        if (Boolean(target.told) !== failed) targets.current.set(id, { ...target, told: failed });
      }
    }
  }, [states]);

  const start = useCallback(
    (pointer: string, file: File, { append, plain }: StartOptions = {}) => {
      const at = place(pointer);
      let id = 0;
      [id = 0] = uploadQueue().add(latest.current.site, [file], { onDone: (item) => land(id, item) });
      if (at) {
        const root = latest.current.read(at.block);
        targets.current.set(id, { ...at, was: valueAt(root, at.path), lengths: lengthsOf(root, at.path), name: file.name, append, plain });
        setStarted((n) => n + 1);
      }
      return id;
    },
    [place, land],
  );
  const move = useCallback(
    (id: number, pointer: string) => {
      const target = targets.current.get(id);
      const at = target && !target.lost ? place(pointer) : null;
      if (target && at) targets.current.set(id, { ...target, ...at, lengths: lengthsOf(latest.current.read(at.block), at.path) });
    },
    [place],
  );
  const follow = useCallback(
    (id: number, from: string, to: string) => {
      const target = targets.current.get(id);
      const a = place(from);
      const b = place(to);
      if (!target || target.lost || !a || !b) return;
      const path = [...b.path, ...target.path.slice(a.path.length)];
      targets.current.set(id, { ...target, block: b.block, path, lengths: lengthsOf(latest.current.read(b.block), path) });
    },
    [place],
  );
  const lose = useCallback((id: number) => {
    const target = targets.current.get(id);
    if (target) targets.current.set(id, { ...target, lost: true });
  }, []);
  const release = useCallback(
    (id: number) => {
      const target = targets.current.get(id);
      if (target && !stands(target)) lose(id);
    },
    [lose],
  );
  const under = useCallback(
    (pointer: string, exact: boolean) => {
      const at = place(pointer);
      if (!at) return [];
      return [...targets.current].filter(([, x]) => x.block === at.block && (exact ? !x.append && same(x.path, at.path) : same(x.path.slice(0, at.path.length), at.path)) && stands(x)).map(([id]) => id);
    },
    [place],
  );

  const busy = /:(queued|uploading)/.test(states);
  return useMemo(
    () => ({
      start,
      move,
      follow,
      release,
      lose,
      uploadAt: (pointer) => under(pointer, true).at(-1) ?? null,
      uploadsUnder: (pointer) => under(pointer, false),
      uploadIn: (block) => [...targets.current].find(([, x]) => x.block === block && !x.lost)?.[0] ?? null,
      busy,
    }),
    // states: the readers above change with it.
    [start, move, follow, release, lose, under, busy, states],
  );
}
