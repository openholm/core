import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { api, UNAUTHORIZED_EVENT } from "../api/client";
import { ApiError, toApiError, unwrap } from "../api/errors";
import type { Problem } from "../api/errors";
import type { components } from "../api/schema";

export type MediaItem = components["schemas"]["MediaItem"];
export type MediaKind = MediaItem["kind"];

// Upload limits: bytes per file.
export const MAX_FILE = 32 * 1024 * 1024;
// The file types the core accepts, for the file chooser; the core checks the content itself.
export const ACCEPT = "image/jpeg,image/png,image/webp,image/gif,image/svg+xml,application/pdf,video/mp4";
const ACCEPTED = new Set(ACCEPT.split(","));

// Kinds that are pictures: shown as images, needing alt text where used.
export const PICTURE_KINDS: ReadonlySet<string> = new Set(["image", "gif", "svg"]);
export const isPicture = (kind: string) => PICTURE_KINDS.has(kind);

const base = (site: number, pid: string) => `/api/v1/sites/${site}/media/${pid}`;
// The admin reads files only through the core's routes.
// A file's version is the core's content version (MediaItem.version): only a new file (Replace) moves it, not a change
// of texts, focal point or tags. The core ignores the query and serves the same route `private, no-cache` with an
// ETag; the version is only a new address for the browser, so a Replace is seen without a reload and nothing else
// reloads a picture, a video or a PDF. Every admin picture of a file is built with this.
export const versioned = (url: string, version?: string) => (version ? `${url}?v=${encodeURIComponent(version)}` : url);
export const thumbUrl = (site: number, pid: string, version?: string) => versioned(`${base(site, pid)}/thumb`, version);

export const mediaKeys = {
  all: (site: number) => ["media", site] as const,
  item: (site: number, pid: string) => ["media", site, "item", pid] as const,
  list: (site: number, q: ListParams) => ["media", site, "list", q] as const,
};

// The kind a file's browser type stands for; undefined when the browser does not say or the core takes no such file.
const KIND_OF_TYPE: Record<string, MediaKind> = {
  "image/jpeg": "image",
  "image/png": "image",
  "image/webp": "image",
  "image/gif": "gif",
  "image/svg+xml": "svg",
  "application/pdf": "pdf",
  "video/mp4": "video",
};
export const kindOfType = (type: string): MediaKind | undefined => KIND_OF_TYPE[type];

// A refused file: "<name> is 214 MB" / "The limit is 32 MB per file", or "<name> can't be
// uploaded" / the types that are taken.
export interface Refusal {
  name: string;
  // Too large: its size. Otherwise a wrong type.
  size?: string;
  // The kinds the target takes; undefined: every kind the core takes.
  types?: MediaKind[];
}

// Checks a file before it is sent: its size and, when the browser knows it, its type (the core's list, or the
// kinds of the target). The core decides on the content; this only spares an upload that cannot succeed.
export function checkFile(file: File, types?: MediaKind[]): Refusal | null {
  if (file.size > MAX_FILE) return { name: file.name, size: formatSize(file.size) };
  if (file.type !== "" && !ACCEPTED.has(file.type)) return { name: file.name };
  const kind = kindOfType(file.type);
  if (types && kind && !types.includes(kind)) return { name: file.name, types };
  return null;
}

// Files that may be sent, and why the others may not.
export function splitFiles(files: File[], types?: MediaKind[]): { good: File[]; refused: Refusal[] } {
  const good: File[] = [];
  const refused: Refusal[] = [];
  for (const f of files) {
    const r = checkFile(f, types);
    if (r) refused.push(r);
    else good.push(f);
  }
  return { good, refused };
}

// "412 KB", "2.4 MB", "38 MB", "214 MB" (one decimal under 10 MB), "18 B", a library's "1.4 GB".
export function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  const mb = bytes / (1024 * 1024);
  if (mb >= 1024) return `${(mb / 1024).toFixed(1)} GB`;
  return mb < 10 ? `${mb.toFixed(1)} MB` : `${Math.round(mb)} MB`;
}

// "1.1" of "1.8 MB": megabytes with one decimal.
export function formatMB(bytes: number): string {
  return (bytes / (1024 * 1024)).toFixed(1);
}

// "1600 × 900"; "" when unknown.
export function formatDims(it: Pick<MediaItem, "width" | "height">): string {
  return it.width > 0 && it.height > 0 ? `${it.width} × ${it.height}` : "";
}

export function useMediaItem(site: number, pid: string | undefined) {
  return useQuery({
    queryKey: mediaKeys.item(site, pid ?? ""),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/media/{pid}", { params: { path: { site, pid: pid! } } })),
    enabled: pid !== undefined && pid !== "",
    staleTime: 60_000,
  });
}

export interface ListParams {
  q?: string;
  kind?: MediaKind[];
  unused?: boolean;
  recent?: boolean;
  cursor?: string;
  // The library's filters; library: hidden files too.
  library?: boolean;
  missingAlt?: boolean;
  from?: string;
  to?: string;
  by?: number;
  folder?: string;
  tag?: number;
  sort?: "newest" | "oldest" | "name" | "size";
}

export async function listMedia(site: number, q: ListParams) {
  return unwrap(
    await api.GET("/sites/{site}/media", {
      params: { path: { site }, query: { ...q, kind: q.kind && q.kind.length > 0 ? q.kind : undefined } },
      // kind=image,svg: the core reads a comma-separated list.
      querySerializer: { array: { style: "form", explode: false } },
    }),
  );
}

// Pages of a file list, newest first; more on fetchNextPage.
export function useMediaPages(site: number, q: ListParams, enabled = true) {
  const pages = useInfiniteQuery({
    queryKey: mediaKeys.list(site, q),
    queryFn: ({ pageParam }) => listMedia(site, { ...q, cursor: pageParam || undefined }),
    initialPageParam: "",
    getNextPageParam: (last) => last.next || undefined,
    enabled,
  });
  return { ...pages, items: pages.data?.pages.flatMap((p) => p.items) ?? [] };
}

export async function copyFromUrl(site: number, url: string): Promise<MediaItem> {
  return unwrap(await api.POST("/sites/{site}/media/from-url", { params: { path: { site } }, body: { url } }));
}

// Sends a captured poster frame of the video pid (captured in the browser).
export async function sendPoster(site: number, pid: string, frame: Blob): Promise<MediaItem> {
  const form = new FormData();
  form.append("file", frame, "poster.png");
  const res = await fetch(`${base(site, pid)}/poster`, { method: "POST", body: form, credentials: "same-origin", headers: { "X-Openholm": "1" } });
  const body: unknown = await res.json().catch(() => undefined);
  if (!res.ok) throw toApiError(body, res);
  return body as MediaItem;
}

// The upload broke off before the core answered; `at` is the share sent, 0…100.
export class ConnectionLost extends Error {
  constructor(readonly at: number) {
    super("connection lost");
  }
}

export class Cancelled extends Error {
  constructor() {
    super("cancelled");
  }
}

export interface SendOptions {
  // "Upload copy": keep it although the library has the same bytes.
  copy?: boolean;
  onProgress?: (loaded: number, total: number) => void;
  signal?: AbortSignal;
}

// One upload with progress (fetch reports none). Resolves with the stored file; rejects with ApiError for an
// answer of the core (409 duplicate carries the file there), ConnectionLost, or Cancelled.
export function sendFile(site: number, file: File, opts: SendOptions = {}): Promise<MediaItem> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    let sent = 0;
    xhr.open("POST", `/api/v1/sites/${site}/media`);
    xhr.withCredentials = true;
    xhr.setRequestHeader("X-Openholm", "1");
    xhr.responseType = "json";
    xhr.upload.onprogress = (e) => {
      if (!e.lengthComputable) return;
      sent = e.loaded / e.total;
      opts.onProgress?.(e.loaded, e.total);
    };
    xhr.onload = () => {
      const body: unknown = xhr.response;
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve(body as MediaItem);
        return;
      }
      const problem = typeof body === "object" && body !== null ? (body as Problem) : undefined;
      if (xhr.status === 401) window.dispatchEvent(new Event(UNAUTHORIZED_EVENT));
      reject(new ApiError(xhr.status, problem?.code, problem));
    };
    xhr.onerror = () => reject(new ConnectionLost(Math.round(sent * 100)));
    xhr.onabort = () => reject(new Cancelled());
    opts.signal?.addEventListener("abort", () => xhr.abort(), { once: true });
    const form = new FormData();
    if (opts.copy) form.append("copy", "true");
    form.append("file", file, file.name);
    xhr.send(form);
  });
}
