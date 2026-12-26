import { QueryClient } from "@tanstack/react-query";
import { describe, expect, it } from "vitest";
import type { Signal } from "./connection";
import { refreshFor } from "./refresh";

const keys: readonly (readonly unknown[])[] = [
  ["entries", 1, "pages"],
  ["entries", 1, "pages", "uk"],
  ["entries", 1, "blog.post"],
  ["entries", 2, "pages"],
  ["entry", 1, "pages", "e1"],
  ["entry", 1, "pages", "e2"],
  ["entry", 1, "blog.post", "p1"],
  ["taxonomy-tree", 1, "category", "en"],
  ["history", 1, "pages", "e1"],
  ["globals", 1, "en"],
  ["schedules", 1],
  ["manifest", 1],
  ["manifest", 2],
  ["counts", 1],
  ["inbox-list", 1, "inbox", 0],
  ["inbox-folders", 1],
  ["inbox-message", 1, 7],
  ["jobs"],
  ["jobs", "core.backup", "runs"],
  ["release"],
  ["media", 1, "list"],
  ["menu", 1, "header", "en"],
];

// The keys read again for the signals, as "entries/1/pages".
function read(signals: Signal[], open: string[] = []) {
  const client = new QueryClient();
  for (const k of keys) client.setQueryData(k, {});
  refreshFor(client, 1, signals, new Set(open));
  return keys.filter((k) => client.getQueryState(k)!.isInvalidated).map((k) => k.join("/"));
}

const pages = ["entries/1/pages", "entries/1/pages/uk", "entry/1/pages/e1", "entry/1/pages/e2"];

describe("refreshFor", () => {
  it("a saved draft: the lists and entries of its type", () => {
    expect(read([{ name: "content.saved", type: "pages", entry: "e1" }])).toEqual([...pages, "taxonomy-tree/1/category/en"]);
  });
  it("an open entry reads itself", () => {
    expect(read([{ name: "content.saved", type: "pages", entry: "e1" }], ["e1"])).toEqual(["entries/1/pages", "entries/1/pages/uk", "entry/1/pages/e2", "taxonomy-tree/1/category/en"]);
  });
  it.each(["content.published", "content.unpublished", "content.trashed", "content.deleted"])("%s: the manifest too", (name) => {
    expect(read([{ name, type: "pages" }])).toEqual([...pages, "taxonomy-tree/1/category/en", "history/1/pages/e1", "manifest/1"]);
  });
  it("a global block: the list of blocks to place", () => {
    expect(read([{ name: "content.published", type: "globals.block" }])).toEqual(["taxonomy-tree/1/category/en", "globals/1/en", "manifest/1"]);
  });
  it("a schedule: Scheduled, the bell, the manifest, the type", () => {
    expect(read([{ name: "schedules.changed", type: "pages", entry: "e1" }])).toEqual([...pages, "schedules/1", "manifest/1", "counts/1"]);
  });
  it.each(["forms.submitted", "forms.changed"])("%s: the Inbox, never the open message", (name) => {
    expect(read([{ name }])).toEqual(["manifest/1", "counts/1", "inbox-list/1/inbox/0", "inbox-folders/1"]);
  });
  it("jobs", () => {
    expect(read([{ name: "jobs.changed" }])).toEqual(["jobs", "jobs/core.backup/runs"]);
  });
  it("resync: all of it, the site's alone", () => {
    expect(read([{ name: "resync" }], ["e2"])).toEqual(
      ["entries/1/pages", "entries/1/pages/uk", "entries/1/blog.post", "entry/1/pages/e1", "entry/1/blog.post/p1", "taxonomy-tree/1/category/en", "history/1/pages/e1", "globals/1/en", "schedules/1", "manifest/1", "counts/1", "inbox-list/1/inbox/0", "inbox-folders/1", "jobs", "jobs/core.backup/runs", "release"],
    );
  });
  it("a name it does not know", () => {
    expect(read([{ name: "menus.changed" }])).toEqual([]);
  });
});
