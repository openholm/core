import type { RefObject } from "react";
import { useEffect, useRef, useSyncExternalStore } from "react";
import { ApiError } from "../api/errors";
import type { MediaItem } from "./api";
import { Cancelled, ConnectionLost, sendFile } from "./api";
import { storageDown } from "./failure";
import { setPoster } from "./poster";

// At most this many uploads run at once.
export const MAX_PARALLEL = 3;

export type UploadState = "queued" | "uploading" | "done" | "failed" | "duplicate";

// A message of the admin dictionary with its values.
export interface Note {
  key: string;
  vars?: Record<string, string | number>;
}

export interface Upload {
  id: number;
  site: number;
  name: string;
  size: number;
  type: string;
  state: UploadState;
  // Bytes sent so far of total (the request, a little more than the file).
  loaded: number;
  total: number;
  // The stored file once done (the file already there after "Use existing").
  item?: MediaItem;
  // The file with the same bytes, for a duplicate.
  existing?: MediaItem;
  // Why it failed; retryable when trying again may help (the connection, the server), not for a refusal.
  error?: Note;
  retryable: boolean;
  // "Upload copy" asked.
  copy: boolean;
  // A local preview of an image (blob: URL), until the row goes away.
  preview?: string;
  // A new video got its poster frame (the library's tile shows it).
  posterSet?: boolean;
}

export interface AddOptions {
  // Runs when the file is in the library: uploaded, or the existing one chosen. A caller that went away (its
  // screen closed) checks that itself; the upload goes on regardless.
  onDone?: (item: MediaItem) => void;
}

const isImage = (type: string) => type.startsWith("image/") && type !== "image/svg+xml";

// What a failed upload says ("Connection lost at 40%"; the core's refusals by their code).
function noteOf(err: unknown): { note: Note; retryable: boolean } {
  if (err instanceof ConnectionLost) return { note: { key: "media.upload.lost", vars: { pct: err.at } }, retryable: true };
  if (err instanceof ApiError) {
    if (err.status === 413 || err.code === "too_large") return { note: { key: "media.refused.sizeLimit" }, retryable: false };
    if (err.code === "unsupported") return { note: { key: "media.refused.typeList" }, retryable: false };
    if (err.code === "too_many_pixels") return { note: { key: "media.refused.pixels" }, retryable: false };
    if (err.code === "turn_too_large") return { note: { key: "media.refused.turnPixels" }, retryable: false };
    if (storageDown(err)) return { note: { key: "media.storageDown" }, retryable: true };
    if (err.status === 403) return { note: { key: "media.upload.forbidden" }, retryable: false };
    return { note: { key: "media.upload.failed" }, retryable: err.status >= 500 };
  }
  return { note: { key: "media.upload.failed" }, retryable: true };
}

// The upload queue of the whole admin: it lives outside any screen, so uploads go on while the editor moves
// between pages. Screens read it through useUpload.
export class UploadQueue {
  private list: Upload[] = [];
  private files = new Map<number, File>();
  private callbacks = new Map<number, (item: MediaItem) => void>();
  private aborts = new Map<number, AbortController>();
  private listeners = new Set<() => void>();
  private next = 1;

  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };

  snapshot = () => this.list;

  private set(id: number, change: Partial<Upload>) {
    this.list = this.list.map((u) => (u.id === id ? { ...u, ...change } : u));
    this.listeners.forEach((l) => l());
  }

  private remove(id: number) {
    const u = this.list.find((x) => x.id === id);
    if (u?.preview) URL.revokeObjectURL(u.preview);
    this.files.delete(id);
    this.callbacks.delete(id);
    this.aborts.delete(id);
    this.list = this.list.filter((x) => x.id !== id);
    this.listeners.forEach((l) => l());
  }

  // Queues files for the site's library; returns their ids in order.
  add = (site: number, files: File[], opts: AddOptions = {}): number[] => {
    const ids: number[] = [];
    const added: Upload[] = files.map((file) => {
      const id = this.next++;
      ids.push(id);
      this.files.set(id, file);
      if (opts.onDone) this.callbacks.set(id, opts.onDone);
      return {
        id,
        site,
        name: file.name,
        size: file.size,
        type: file.type,
        state: "queued",
        loaded: 0,
        total: file.size,
        retryable: false,
        copy: false,
        preview: isImage(file.type) ? URL.createObjectURL(file) : undefined,
      };
    });
    this.list = [...this.list, ...added];
    this.listeners.forEach((l) => l());
    this.pump();
    return ids;
  };

  cancel = (id: number) => {
    const abort = this.aborts.get(id);
    if (abort) abort.abort();
    else this.remove(id);
  };

  retry = (id: number) => {
    this.set(id, { state: "queued", error: undefined, retryable: false, loaded: 0 });
    this.pump();
  };

  // "Use existing": the file already in the library takes this upload's place.
  keepExisting = (id: number) => {
    const u = this.list.find((x) => x.id === id);
    if (!u?.existing) return;
    this.set(id, { state: "done", item: u.existing });
    this.finish(id, u.existing);
  };

  // "Upload copy": send it again, kept beside the file with the same bytes.
  uploadCopy = (id: number) => {
    this.set(id, { state: "queued", copy: true, existing: undefined, loaded: 0 });
    this.pump();
  };

  dismiss = (id: number) => this.remove(id);

  // Drops every row that has nothing left to do.
  clearFinished = () => {
    for (const u of this.list) if (u.state === "done" || u.state === "failed") this.remove(u.id);
  };

  private finish(id: number, item: MediaItem) {
    const done = this.callbacks.get(id);
    this.callbacks.delete(id);
    done?.(item);
  }

  private pump() {
    let running = this.list.filter((u) => u.state === "uploading").length;
    for (const u of this.list) {
      if (running >= MAX_PARALLEL) break;
      if (u.state !== "queued") continue;
      running++;
      void this.start(u);
    }
  }

  private async start(u: Upload) {
    const file = this.files.get(u.id);
    if (!file) return;
    const abort = new AbortController();
    this.aborts.set(u.id, abort);
    this.set(u.id, { state: "uploading", loaded: 0 });
    try {
      const item = await sendFile(u.site, file, {
        copy: u.copy,
        signal: abort.signal,
        onProgress: (loaded, total) => this.set(u.id, { loaded, total }),
      });
      this.aborts.delete(u.id);
      this.set(u.id, { state: "done", item, loaded: file.size, total: file.size });
      this.finish(u.id, item);
      if (item.kind === "video" && !item.poster) void this.poster(u.id, u.site, item, file);
    } catch (err) {
      this.aborts.delete(u.id);
      if (err instanceof Cancelled) this.remove(u.id);
      else if (err instanceof ApiError && err.status === 409 && err.code === "duplicate" && err.problem?.existing) {
        this.set(u.id, { state: "duplicate", existing: err.problem.existing });
      } else {
        const { note, retryable } = noteOf(err);
        this.set(u.id, { state: "failed", error: note, retryable });
      }
    } finally {
      this.pump();
    }
  }

  // A new video gets a poster frame captured from the local file; without one the site shows none.
  private async poster(id: number, site: number, item: MediaItem, file: File) {
    const src = URL.createObjectURL(file);
    try {
      await setPoster(site, item.pid, src);
      this.set(id, { posterSet: true });
    } catch {
      // Not fatal: the poster can be chosen in the library.
    } finally {
      URL.revokeObjectURL(src);
    }
  }
}

let queue = new UploadQueue();

// A fresh queue (tests).
export function resetUploads() {
  queue = new UploadQueue();
}

export function uploadQueue(): UploadQueue {
  return queue;
}

// The admin's upload queue and its rows.
export function useUpload() {
  const q = queue;
  const list = useSyncExternalStore(q.subscribe, q.snapshot);
  return { list, add: q.add, cancel: q.cancel, retry: q.retry, keepExisting: q.keepExisting, uploadCopy: q.uploadCopy, dismiss: q.dismiss, clearFinished: q.clearFinished };
}

// True while the component is mounted: an upload that ends later only touches a screen still there.
export function useAlive(): RefObject<boolean> {
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  return alive;
}

// The states of the uploads ids, as one string ("4:done 5:failed"; a gone upload has none): it changes only when
// one of them changes state, so a caller is not rendered again on every progress event of any upload.
export function useUploadStates(ids: readonly number[]): string {
  const q = queue;
  const key = ids.join(",");
  return useSyncExternalStore(q.subscribe, () => {
    const list = q.snapshot();
    return key === "" ? "" : key.split(",").map((id) => `${id}:${list.find((u) => u.id === Number(id))?.state ?? "gone"}`).join(" ");
  });
}
