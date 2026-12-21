import type { QueryClient } from "@tanstack/react-query";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { api } from "../api/client";
import { expectOk, unwrap } from "../api/errors";
import type { components } from "../api/schema";

export type MediaStats = components["schemas"]["MediaStats"];
export type MediaGroup = components["schemas"]["MediaGroup"];
export type BulkResult = components["schemas"]["BulkResult"];
export type BulkAction = "tag" | "untag" | "move" | "delete" | "hide" | "restore" | "purge";
export type GroupKind = "folders" | "tags";

// The core takes at most this many files per bulk call or zip.
export const BULK_MAX = 200;

const statsKey = (site: number) => ["media", site, "stats"] as const;
const groupsKey = (site: number, kind: GroupKind) => ["media", site, kind] as const;

export function useMediaStats(site: number) {
  return useQuery({
    queryKey: statsKey(site),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/media/stats", { params: { path: { site } } })),
  });
}

export function useGroups(site: number, kind: GroupKind) {
  return useQuery({
    queryKey: groupsKey(site, kind),
    queryFn: async () =>
      kind === "folders"
        ? unwrap(await api.GET("/sites/{site}/media/folders", { params: { path: { site } } }))
        : unwrap(await api.GET("/sites/{site}/media/tags", { params: { path: { site } } })),
  });
}

// Pages of the trash, the file trashed last first; more on fetchNextPage. For media.manage.
export function useTrashPages(site: number, enabled: boolean) {
  const pages = useInfiniteQuery({
    queryKey: ["media", site, "trash"] as const,
    queryFn: async ({ pageParam }) =>
      unwrap(await api.GET("/sites/{site}/media/trash", { params: { path: { site }, query: { cursor: pageParam || undefined } } })),
    initialPageParam: "",
    getNextPageParam: (last) => last.next || undefined,
    enabled,
  });
  return { ...pages, items: pages.data?.pages.flatMap((p) => p.items) ?? [] };
}

// A new file (an upload, a copy from a URL, a poster attached): the library's lists and numbers show it; a file
// already shown has not changed.
export function refreshLists(client: QueryClient) {
  return client.invalidateQueries({ predicate: (q) => q.queryKey[0] === "media" && (q.queryKey[2] === "list" || q.queryKey[2] === "stats") });
}

// Everything the library shows changed: lists, numbers, folders and tags, and the menu's badge.
export async function refreshLibrary(client: QueryClient, site: number) {
  await Promise.all([client.invalidateQueries({ queryKey: ["media", site] }), client.invalidateQueries({ queryKey: ["manifest", site] })]);
}

function chunks<T>(list: T[]): T[][] {
  const out: T[][] = [];
  for (let i = 0; i < list.length; i += BULK_MAX) out.push(list.slice(i, i + BULK_MAX));
  return out;
}

// A bulk action over any number of files, BULK_MAX at a time; the outcome of every file. A call that fails marks
// its files failed and the next ones still go: what the earlier calls did (trashed files) is never lost.
export async function bulk(site: number, action: BulkAction, pids: string[], value?: string): Promise<BulkResult[]> {
  const results: BulkResult[] = [];
  for (const part of chunks(pids)) {
    const body = { action, pids: part, ...(value === undefined ? {} : { value }) };
    try {
      const out = unwrap(await api.POST("/sites/{site}/media/bulk", { params: { path: { site } }, body }));
      results.push(...out.results);
    } catch {
      results.push(...part.map((pid) => ({ pid, ok: false, code: "failed" })));
    }
  }
  return results;
}

// Undo of a delete: the files come back from the trash.
export async function restore(site: number, pids: string[]) {
  for (const pid of pids) unwrap(await api.POST("/sites/{site}/media/{pid}/restore", { params: { path: { site, pid } } }));
}

// "Create or get": the folder with that name.
export async function createFolder(site: number, name: string): Promise<MediaGroup> {
  return unwrap(await api.POST("/sites/{site}/media/folders", { params: { path: { site } }, body: { name } }));
}

export async function renameGroup(site: number, kind: GroupKind, id: number, name: string) {
  const params = { path: { site, id } };
  return kind === "folders"
    ? unwrap(await api.PATCH("/sites/{site}/media/folders/{id}", { params, body: { name } }))
    : unwrap(await api.PATCH("/sites/{site}/media/tags/{id}", { params, body: { name } }));
}

export async function removeGroup(site: number, kind: GroupKind, id: number) {
  const params = { path: { site, id } };
  if (kind === "folders") expectOk(await api.DELETE("/sites/{site}/media/folders/{id}", { params }));
  else expectOk(await api.DELETE("/sites/{site}/media/tags/{id}", { params }));
}

// Zip addresses of the files, BULK_MAX per zip.
export function downloadUrls(site: number, pids: string[]): string[] {
  return chunks(pids).map((part) => `/api/v1/sites/${site}/media/download?pids=${part.join(",")}`);
}
