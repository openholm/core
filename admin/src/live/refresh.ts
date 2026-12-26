import type { QueryClient } from "@tanstack/react-query";
import { GLOBAL_TYPE } from "../content/globals";
import { refreshInbox } from "../inbox/api";
import type { Signal } from "./connection";
import { RESYNC } from "./connection";

// Changes that move the menu's numbers too, unlike a saved draft.
const COUNTED = new Set(["content.published", "content.unpublished", "content.trashed", "content.deleted"]);

// Marks what the signals changed as old, so what is on screen is read again (and the rest when it is opened). `open` are
// the entries open for editing: they read themselves, never under a save (content/useFollowEntry.ts).
export function refreshFor(client: QueryClient, site: number, signals: Signal[], open: ReadonlySet<string>) {
  const keys = new Map<string, readonly unknown[]>();
  const add = (...key: unknown[]) => keys.set(JSON.stringify(key), key);
  // undefined: every type.
  const types = new Set<string | undefined>();
  let inbox = false;

  for (const s of signals) {
    if (s.name.startsWith("content.")) {
      types.add(s.type);
      add("taxonomy-tree", site);
      if (COUNTED.has(s.name)) add("history", site, ...(s.type === undefined ? [] : [s.type]));
      if (s.type === undefined || s.type === GLOBAL_TYPE) add("globals", site);
      if (COUNTED.has(s.name)) add("manifest", site);
    } else if (s.name === "schedules.changed") {
      types.add(s.type);
      for (const key of ["schedules", "manifest", "counts"]) add(key, site);
    } else if (s.name.startsWith("forms.")) {
      inbox = true;
    } else if (s.name === "jobs.changed") {
      add("jobs");
    } else if (s.name === RESYNC) {
      types.add(undefined);
      for (const key of ["taxonomy-tree", "history", "globals", "schedules", "manifest", "counts"]) add(key, site);
      add("jobs");
      add("release");
      inbox = true;
    }
  }

  for (const type of types) {
    const scope = type === undefined ? [site] : [site, type];
    void client.invalidateQueries({ queryKey: ["entries", ...scope] });
    void client.invalidateQueries({ queryKey: ["entry", ...scope], predicate: (q) => !open.has(String(q.queryKey[3])) });
  }
  for (const queryKey of keys.values()) void client.invalidateQueries({ queryKey });
  if (inbox) refreshInbox(client, site);
}
