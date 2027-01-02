import { useQuery } from "@tanstack/react-query";
import { api } from "../api/client";
import { unwrap } from "../api/errors";
import type { components } from "../api/schema";
import type { BlockDef, UnavailableDef, UnsupportedDef } from "../content/draft";
import { t } from "../i18n/t";
import type { Entry } from "../content/useEntry";

export type Revision = components["schemas"]["RevisionOut"];

// Metadata of every version and checkpoint of an entry; enabled false waits (an id not known yet).
export function useHistory(site: number, type: string, id: string, enabled = true) {
  return useQuery({
    queryKey: ["history", site, type, id] as const,
    queryFn: async () => unwrap(await api.GET("/sites/{site}/collections/{type}/entries/{id}/history", { params: { path: { site, type, id } } })) ?? [],
    enabled,
  });
}

// One revision with its slug, fields and blocks. A revision never changes, so it is fetched once.
export function useRevision(site: number, type: string, id: string, rev: number | null) {
  return useQuery({
    queryKey: ["revision", site, type, id, rev] as const,
    queryFn: async () => unwrap(await api.GET("/sites/{site}/collections/{type}/entries/{id}/revisions/{rev}", { params: { path: { site, type, id, rev: rev! } } })),
    enabled: rev !== null,
    staleTime: Infinity,
  });
}

// Newest first.
export function sortRevisions(revisions: Revision[]): Revision[] {
  return [...revisions].sort((x, y) => (x.createdAt === y.createdAt ? y.id - x.id : x.createdAt < y.createdAt ? 1 : -1));
}

// The number the next publish will get.
export function nextVersion(revisions: Revision[]): number {
  return revisions.reduce((max, r) => Math.max(max, r.n), 0) + 1;
}

// The version number the website shows, 0 when nothing is live.
export function liveVersion(entry: Pick<Entry, "status" | "publishedVersion">): number {
  return entry.status === "published" ? entry.publishedVersion : 0;
}

// The draft is a state of its own, not a version: it exists while it is unpublished or differs from the live copy.
export function hasDraft(entry: Pick<Entry, "status" | "changed">): boolean {
  return entry.changed || entry.status === "draft";
}

export function revisionName(r: Pick<Revision, "kind" | "n">): string {
  return r.kind === "version" ? `v${r.n}` : t("history.checkpoint");
}

// "one" form for a count of 1: the key with a ".one" suffix.
export function count(key: string, n: number, vars: Record<string, string | number> = {}): string {
  return t(n === 1 ? `${key}.one` : key, { ...vars, k: n });
}

// Who made a revision: "Ann", or "Ann via token Claude" when an access token saved it; "via token Claude" when the
// account has no name; "" when unknown.
export function authorName(r: Pick<Revision, "createdByName" | "createdByTokenName">): string {
  return viaToken(r.createdByName, r.createdByTokenName);
}

// "Ann", "Ann via token Claude", "via token Claude" or "": a person's name with the access token they wrote through.
export function viaToken(name: string, token: string): string {
  if (!token) return name;
  return name ? t("history.viaToken", { name, token }) : t("history.viaTokenOnly", { token });
}

export interface BlockRestoreTarget {
  revision: number;
  blockId?: string;
  blockIndex: number;
  label: string;
  // Identifies which block button is busy while restoring.
  key: string;
}

export interface BlockAvailability {
  supported: boolean;
  label: string;
  // Set when supported is false: explains why the block cannot be restored on the current theme.
  reason?: string;
}

// Whether a historical block type can be restored into the site's current theme(s), plus its display label.
export function blockAvailability(
  type: string,
  defs: Record<string, BlockDef>,
  unavailable: Record<string, UnavailableDef> = {},
  unsupported: Record<string, UnsupportedDef> = {},
): BlockAvailability {
  if (type && Object.hasOwn(defs, type)) {
    return { supported: true, label: defs[type]!.label || type };
  }
  if (type && Object.hasOwn(unavailable, type)) {
    const info = unavailable[type]!;
    return { supported: false, label: info.label || type, reason: t("editor.blockOtherTheme", { theme: info.themeName }) };
  }
  if (type && Object.hasOwn(unsupported, type)) {
    const info = unsupported[type]!;
    return { supported: false, label: info.label || type, reason: t("editor.blockUnsupported") };
  }
  return { supported: false, label: type || t("editor.block.unknown"), reason: t("editor.blockUnsupported") };
}
