import type { QueryClient } from "@tanstack/react-query";
import { useQuery } from "@tanstack/react-query";
import { api } from "../api/client";
import { expectOk, toApiError, unwrap } from "../api/errors";
import type { components, paths } from "../api/schema";
import type { MediaItem } from "./api";
import { mediaKeys, versioned } from "./api";

export type MediaUse = components["schemas"]["MediaUse"];
export type MediaPresets = components["schemas"]["MediaPresets"];
export type MediaCrop = components["schemas"]["MediaCrop"];
export type MediaPatched = components["schemas"]["MediaPatched"];
export type UnfilledUse = components["schemas"]["UnfilledUse"];
// A change of a file (PATCH): updatedAt is added by patchFile.
export type FilePatch = Omit<NonNullable<paths["/sites/{site}/media/{pid}"]["patch"]["requestBody"]>["content"]["application/json"], "updatedAt">;
type AltBody = NonNullable<paths["/sites/{site}/media/{pid}/uses/alt"]["put"]["requestBody"]>["content"]["application/json"];

const base = (site: number, pid: string) => `/api/v1/sites/${site}/media/${pid}`;
// The original through the admin's route: previews, the PDF viewer, Download.
// Previews pass the file's version (see versioned in api.ts); a download or a copied address has none.
export const rawUrl = (site: number, pid: string, version?: string) => versioned(`${base(site, pid)}/raw`, version);

export const usesKey = (site: number, pid: string) => ["media", site, "uses", pid] as const;
// Kept apart from ["media", site]: a change of a file does not change the site's presets.
const presetsKey = (site: number) => ["media-presets", site] as const;

// Where the file is used.
export function useUses(site: number, pid: string) {
  return useQuery({
    queryKey: usesKey(site, pid),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/media/{pid}/uses", { params: { path: { site, pid } } })),
  });
}

// The site's public origin, languages and crop presets.
export function usePresets(site: number) {
  return useQuery({
    queryKey: presetsKey(site),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/media/presets", { params: { path: { site } } })),
    staleTime: 5 * 60_000,
  });
}

// Changes the file with the updatedAt it has in the cache when the change goes out; the answer becomes the cached
// file.
export async function patchFile(client: QueryClient, site: number, item: MediaItem, change: FilePatch): Promise<MediaPatched> {
  const at = client.getQueryData<MediaItem>(mediaKeys.item(site, item.pid))?.updatedAt ?? item.updatedAt;
  const out = unwrap(
    await api.PATCH("/sites/{site}/media/{pid}", { params: { path: { site, pid: item.pid } }, body: { updatedAt: at, ...change } }),
  );
  // A read of the file started before this change must not bring its older state back over it.
  await client.cancelQueries({ queryKey: mediaKeys.item(site, item.pid) });
  client.setQueryData(mediaKeys.item(site, item.pid), out.item);
  return out;
}

// Sets the alt of one use in the draft of its entry.
export async function setUseAlt(site: number, pid: string, body: AltBody): Promise<MediaUse> {
  return unwrap(await api.PUT("/sites/{site}/media/{pid}/uses/alt", { params: { path: { site, pid } }, body }));
}

// Moves the file to the trash; ApiError 409 in_use carries where it is used.
export async function trashFile(site: number, pid: string) {
  expectOk(await api.DELETE("/sites/{site}/media/{pid}", { params: { path: { site, pid } } }));
}

// New bytes for the file: multipart, so sent like a poster rather than through the JSON client.
export async function replaceFile(site: number, pid: string, file: File): Promise<MediaItem> {
  const form = new FormData();
  form.append("file", file, file.name);
  const res = await fetch(`${base(site, pid)}/file`, { method: "PUT", body: form, credentials: "same-origin", headers: { "X-Openholm": "1" } });
  const body: unknown = await res.json().catch(() => undefined);
  if (!res.ok) throw toApiError(body, res);
  return body as MediaItem;
}
