import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../api/client";
import { unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { refreshLibrary } from "../media/libraryApi";
import type { PublicationStatus } from "../ui";
import type { ScheduleRequest, ScheduleSkip } from "./schedule";

export type Entry = components["schemas"]["EntryOut"];

export interface EntryInput {
  slug: string;
  fields: unknown;
  // Left out for a type without blocks (manifest hasBlocks false).
  blocks?: unknown[];
}

// The status pill of an entry: live with a newer draft reads "Changed". A missing language has no pill;
// callers show its coverage instead.
export function pillOf(e: Pick<Entry, "status" | "changed">): PublicationStatus {
  if (e.status === "missing") return "draft";
  return e.status === "published" && e.changed ? "changed" : e.status;
}

const listKey = (site: number, type: string) => ["entries", site, type] as const;
const entryKey = (site: number, type: string, id: string) => ["entry", site, type, id] as const;

// Rows of a type in a language (the site's default one when none is given), one per document (a document not in
// that language is a "missing" row); the list leaves blocks out.
export function entriesQuery(site: number, type: string, locale?: string) {
  return {
    queryKey: locale === undefined ? listKey(site, type) : ([...listKey(site, type), locale] as const),
    queryFn: async () =>
      unwrap(await api.GET("/sites/{site}/collections/{type}/entries", { params: { path: { site, type }, query: locale === undefined ? {} : { locale } } })) ?? [],
  };
}

export function useEntries(site: number, type: string, locale?: string) {
  return useQuery(entriesQuery(site, type, locale));
}

export function entryQuery(site: number, type: string, id: string) {
  return {
    queryKey: entryKey(site, type, id),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/collections/{type}/entries/{id}", { params: { path: { site, type, id } } })),
  };
}

export function useEntry(site: number, type: string, id: string) {
  return useQuery(entryQuery(site, type, id));
}

// The write calls of one collection. Each returns the entry as the server now has it (delete: nothing) or
// throws ApiError; the caches are kept in step here so screens only handle the outcome.
export function useEntryCalls(site: number, type: string) {
  const client = useQueryClient();
  const changed = (entry: Entry) => {
    client.setQueryData(entryKey(site, type, entry.id), entry);
    // The row of a cached list is patched from the answer, so the next call from the list carries the new
    // version at once; the list itself is refetched when it is next shown. Fields stay: the list shows some of
    // them (listFields).
    const { blocks: _blocks, ...row } = entry;
    client.setQueriesData<Entry[]>({ queryKey: listKey(site, type) }, (rows) => rows?.map((r) => (r.id === entry.id ? { ...r, ...row } : r)));
    void client.invalidateQueries({ queryKey: listKey(site, type), refetchType: "none" });
    return entry;
  };
  const path = (id: string) => ({ site, type, id });
  // The Scheduled screen and the menu's Scheduled item and badge (manifest) follow a schedule set or dropped.
  const schedulesMoved = () => {
    void client.invalidateQueries({ queryKey: ["schedules", site] });
    void client.invalidateQueries({ queryKey: ["manifest", site] });
  };

  return {
    // locale: the language of the new document; the site's default one when none is given.
    async create(input: EntryInput, locale?: string): Promise<Entry> {
      const entry = unwrap(
        await api.POST("/sites/{site}/collections/{type}/entries", { params: { path: { site, type }, query: locale === undefined ? {} : { locale } }, body: input }),
      );
      void client.invalidateQueries({ queryKey: listKey(site, type) });
      void refreshLibrary(client, site); // its files have a use now (Where used, Missing alt)
      return entry;
    },
    async update(id: string, input: EntryInput, version: string): Promise<Entry> {
      const res = await api.PUT("/sites/{site}/collections/{type}/entries/{id}", { params: { path: path(id) }, body: { ...input, version } });
      return changed(unwrap(res));
    },
    // The entry as the server has it now; the cached one stays, so nothing on screen moves by itself.
    async read(id: string): Promise<Entry> {
      return unwrap(await api.GET("/sites/{site}/collections/{type}/entries/{id}", { params: { path: path(id) } }));
    },
    // Takes an entry that was read into the caches, as a write's answer.
    keep: changed,
    async publish(id: string, version: string, note?: string): Promise<Entry> {
      const body = note ? { version, note } : { version };
      const res = await api.POST("/sites/{site}/collections/{type}/entries/{id}/publish", { params: { path: path(id) }, body });
      void refreshLibrary(client, site); // live uses moved: the library's numbers and the menu's badge
      void client.invalidateQueries({ queryKey: ["schedules", site] }); // a pending or failed publish is dropped
      return changed(unwrap(res));
    },
    async unpublish(id: string, version: string): Promise<Entry> {
      const res = await api.POST("/sites/{site}/collections/{type}/entries/{id}/unpublish", { params: { path: path(id) }, body: { version } });
      void refreshLibrary(client, site);
      void client.invalidateQueries({ queryKey: ["schedules", site] }); // a pending or failed unpublish is dropped
      return changed(unwrap(res));
    },
    // Notifies members who can publish that this draft is ready; only for members who can edit without publish rights.
    async readyToPublish(id: string): Promise<{ email: number; telegram: boolean }> {
      return unwrap(await api.POST("/sites/{site}/collections/{type}/entries/{id}/ready-to-publish", { params: { path: path(id) } }));
    },
    // Sets when the draft goes live and/or when the entry leaves the site (languages "all": every language of its
    // document that has something to do). The answer names the entry first, then the other languages it changed,
    // and the languages it left alone. 422 while the draft has issues.
    async schedule(id: string, body: ScheduleRequest): Promise<{ entries: Entry[]; skipped: ScheduleSkip[] }> {
      const res = unwrap(await api.PUT("/sites/{site}/collections/{type}/entries/{id}/schedule", { params: { path: path(id) }, body }));
      for (const entry of res.entries) changed(entry);
      schedulesMoved();
      return res;
    },
    // Drops the pending publish or unpublish, or dismisses one that failed.
    async unschedule(id: string, action: "publish" | "unpublish"): Promise<Entry> {
      const res = await api.DELETE("/sites/{site}/collections/{type}/entries/{id}/schedule", { params: { path: path(id), query: { action } } });
      const entry = changed(unwrap(res));
      schedulesMoved();
      return entry;
    },
    // The draft goes back to the live copy; the discarded draft stays as a checkpoint on the server.
    async discard(id: string, version: string): Promise<Entry> {
      const res = await api.POST("/sites/{site}/collections/{type}/entries/{id}/discard", { params: { path: path(id) }, body: { version } });
      return changed(unwrap(res));
    },
    // The draft becomes a copy of a version or checkpoint; the replaced draft stays as a checkpoint and nothing goes live.
    async restore(id: string, revision: number, version: string): Promise<Entry> {
      const res = await api.POST("/sites/{site}/collections/{type}/entries/{id}/restore", { params: { path: path(id) }, body: { revision, version } });
      return changed(unwrap(res));
    },
    // Copies one block from a version or checkpoint into the draft; other blocks, fields and slug stay as they are,
    // and the replaced draft stays as a checkpoint.
    async restoreBlock(
      id: string,
      revision: number,
      target: { blockId?: string; blockIndex?: number },
      version: string,
    ): Promise<Entry> {
      const body: { revision: number; blockId?: string; blockIndex?: number; version: string } = { revision, version };
      if (target.blockId) body.blockId = target.blockId;
      if (target.blockIndex !== undefined) body.blockIndex = target.blockIndex;
      const res = await api.POST("/sites/{site}/collections/{type}/entries/{id}/restore-block", { params: { path: path(id) }, body });
      const entry = changed(unwrap(res));
      void client.invalidateQueries({ queryKey: ["history", site, type, id] });
      void refreshLibrary(client, site);
      return entry;
    },
    // A draft of the same document in another language: a copy of this entry's live copy (its draft when never
    // published), or empty.
    async translate(id: string, locale: string, mode: "copy" | "empty"): Promise<Entry> {
      const entry = unwrap(await api.POST("/sites/{site}/collections/{type}/entries/{id}/translations", { params: { path: path(id) }, body: { locale, mode } }));
      // Cached, so the screen that opens it knows at once it is a language of this document (its tab switches).
      client.setQueryData(entryKey(site, type, entry.id), entry);
      void client.invalidateQueries({ queryKey: listKey(site, type) });
      return entry;
    },
    // A new draft document copied from this entry's document in every language it has ("Copy of …", free addresses);
    // the answer is the copy in this entry's language.
    async duplicate(id: string): Promise<Entry> {
      const entry = unwrap(await api.POST("/sites/{site}/collections/{type}/entries/{id}/duplicate", { params: { path: path(id) } }));
      void client.invalidateQueries({ queryKey: listKey(site, type) });
      return entry;
    },
    // A translation matches its source's live version again — `sourceVersion`, the one reviewed (409 source_changed
    // when the source was published again meanwhile); no version is made.
    async upToDate(id: string, version: string, sourceVersion: number): Promise<Entry> {
      const res = await api.POST("/sites/{site}/collections/{type}/entries/{id}/up-to-date", {
        params: { path: path(id) },
        body: { version, sourceVersion },
      });
      return changed(unwrap(res));
    },
    // Moves the entry to the trash (all: every language of its document at once); the row it became there is
    // returned, so Undo can restore it.
    async remove(id: string, version: string, all = false): Promise<string> {
      const { trashId } = unwrap(await api.DELETE("/sites/{site}/collections/{type}/entries/{id}", { params: { path: path(id), query: all ? { version, all } : { version } } }));
      client.removeQueries({ queryKey: entryKey(site, type, id) });
      void client.invalidateQueries({ queryKey: listKey(site, type) });
      void client.invalidateQueries({ queryKey: ["trash", site] });
      void refreshLibrary(client, site);
      return trashId;
    },
  };
}
