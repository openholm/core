import type { MediaItem } from "./api";

// A file dragged out of the editor's media drawer: what a drop target needs to place it.
export interface DraggedMedia {
  pid: string;
  kind: MediaItem["kind"];
  name: string;
  // The file's default alt text in the entry's language ("" for none).
  alt: string;
}

// The drag data type of drawer tiles; other targets (a text field) ignore it.
export const MEDIA_DRAG = "application/x-openholm-media";

// One empty entry per kind dragged: a drop target reads the kinds while dragging, when the data is still hidden.
const KIND_DRAG = "application/x-openholm-kind-";

export function setMediaDrag(dt: DataTransfer, files: DraggedMedia[]) {
  dt.setData(MEDIA_DRAG, JSON.stringify(files));
  for (const kind of new Set(files.map((f) => f.kind))) dt.setData(KIND_DRAG + kind, "");
  dt.setData("text/plain", files.map((f) => f.name).join("\n"));
  dt.effectAllowed = "copy";
}

// True while a drag carries drawer files (their data is readable only on drop).
export function carriesMedia(dt: DataTransfer | null): boolean {
  return dt !== null && Array.from(dt.types).includes(MEDIA_DRAG);
}

// The kinds of the drawer files a drag carries.
export function draggedKinds(dt: DataTransfer | null): string[] {
  return dt === null ? [] : Array.from(dt.types).filter((k) => k.startsWith(KIND_DRAG)).map((k) => k.slice(KIND_DRAG.length));
}

// True while a drag carries files from the computer.
export function carriesFiles(dt: DataTransfer | null): boolean {
  return dt !== null && Array.from(dt.types).includes("Files");
}

export function readMediaDrag(dt: DataTransfer | null): DraggedMedia[] {
  if (!dt) return [];
  try {
    const v: unknown = JSON.parse(dt.getData(MEDIA_DRAG) || "[]");
    return Array.isArray(v) ? v.filter((f): f is DraggedMedia => typeof f === "object" && f !== null && typeof (f as DraggedMedia).pid === "string") : [];
  } catch {
    return [];
  }
}

// The default alt text of it in locale.
export function defaultAlt(it: Pick<MediaItem, "text">, locale: string): string {
  return it.text[locale]?.alt ?? "";
}

export function draggedOf(it: MediaItem, locale: string): DraggedMedia {
  return { pid: it.pid, kind: it.kind, name: it.name, alt: defaultAlt(it, locale) };
}
