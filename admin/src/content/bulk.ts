import type { QueryClient } from "@tanstack/react-query";
import { api } from "../api/client";
import { unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { t } from "../i18n/t";
import { refreshLibrary } from "../media/libraryApi";

export type BulkReq = components["schemas"]["BulkEntriesInBody"];
export type BulkOut = components["schemas"]["BulkEntriesOut"];
export type BulkItemOut = components["schemas"]["BulkItemOut"];
export type BulkAction = BulkReq["action"];

// The core takes at most this many items per call (adminapi bulkMax).
export const BULK_MAX = 200;

// The nouns a count names: the collection's singular and plural label, lowercased ("product", "products").
export interface BulkNouns {
  one: string;
  many: string;
}

export const nounOf = (nouns: BulkNouns, n: number) => (n === 1 ? nouns.one : nouns.many);

// Runs (or, with check, asks about) a bulk action on the named entries, 200 at a time, and answers every item and
// trash id in the order asked. The first call's failure is thrown (a 422 about the times goes back to the Schedule
// sheet); a later call's failure fails its own entries, so what the earlier calls did is never lost.
export async function runBulk(site: number, type: string, req: BulkReq): Promise<BulkOut> {
  const all = req.items ?? [];
  const out: BulkOut = { items: [], trashIds: [] };
  for (let i = 0; i < all.length; i += BULK_MAX) {
    const items = all.slice(i, i + BULK_MAX);
    try {
      const res = unwrap(await api.POST("/sites/{site}/collections/{type}/entries/bulk", { params: { path: { site, type } }, body: { ...req, items } }));
      out.items.push(...res.items);
      out.trashIds.push(...res.trashIds);
    } catch (err) {
      if (i === 0) throw err;
      out.items.push(
        ...items.map((it) => ({ id: it.id, docId: "", locale: "", title: "", live: false, outcome: "failed" as const, reason: t("bulk.callFailed"), issues: [] })),
      );
    }
  }
  return out;
}

// The document an item belongs to; an entry not found (no docId) stands for itself.
export const docOf = (it: Pick<BulkItemOut, "docId" | "id">) => it.docId || `entry:${it.id}`;

// What a run came to per document: done when a language of it was done and none failed; failed when one failed;
// skipped when there was nothing to do in any of them.
export function docOutcomes(items: BulkItemOut[]): Map<string, "done" | "failed" | "skipped"> {
  const out = new Map<string, "done" | "failed" | "skipped">();
  for (const it of items) {
    const doc = docOf(it);
    const was = out.get(doc);
    if (it.outcome === "failed" || was === "failed") out.set(doc, "failed");
    else if (it.outcome === "done" || was === "done") out.set(doc, "done");
    else out.set(doc, "skipped");
  }
  return out;
}

// The toast of a run, counted in documents: "5 products published", "2 products unpublished · 1 not", "1 product
// not scheduled". Anything left undone makes it an error toast (it stays until closed, with Details).
export function bulkToast(kind: BulkAction, items: BulkItemOut[], nouns: BulkNouns): { message: string; tone: "success" | "error" } {
  const docs = [...docOutcomes(items).values()];
  const done = docs.filter((o) => o === "done").length;
  const not = docs.length - done;
  if (done === 0) return { message: t(`bulk.none.${kind}`, { n: not, noun: nounOf(nouns, not) }), tone: "error" };
  const message = t(`bulk.done.${kind}`, { n: done, noun: nounOf(nouns, done) });
  return not === 0 ? { message, tone: "success" } : { message: t("bulk.not", { text: message, n: not }), tone: "error" };
}

// What a run changed, read again: the lists and editors of entries; the Scheduled screen (a schedule set, or dropped by
// a publish, an unpublish or the trash); the trash; the menu's items and badges (manifest: Scheduled, Trash); the
// library's live uses after a publish, an unpublish or the trash (refreshLibrary reads the manifest too).
export async function afterBulk(client: QueryClient, site: number, action: BulkAction) {
  const library = action === "publish" || action === "unpublish" || action === "trash";
  const keys = ["entries", "entry", "schedules", ...(action === "trash" ? ["trash"] : []), ...(library ? [] : ["manifest"])];
  await Promise.all([...keys.map((key) => client.invalidateQueries({ queryKey: [key, site] })), ...(library ? [refreshLibrary(client, site)] : [])]);
}

// "en-US, de-DE and pl-PL".
export function andList(xs: string[]): string {
  if (xs.length <= 1) return xs.join("");
  return `${xs.slice(0, -1).join(", ")} ${t("bulk.and")} ${xs[xs.length - 1]}`;
}
