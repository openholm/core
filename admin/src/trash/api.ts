import type { QueryClient } from "@tanstack/react-query";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import { useNavigate } from "react-router";
import { api } from "../api/client";
import { unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { t } from "../i18n/t";
import { useToast } from "../ui";

export type TrashItem = components["schemas"]["TrashItemOut"];
export type TrashEntry = components["schemas"]["TrashEntryOut"];
export type TrashResult = components["schemas"]["TrashResult"];

// A trash row to restore, with new addresses (by entry id) for the ones another page took meanwhile.
export interface RestoreRow {
  type: string;
  trashId: string;
  slugs?: Record<string, string>;
}

// The core takes at most this many rows per call.
export const TRASH_MAX = 200;

const trashKey = (site: number) => ["trash", site] as const;

// The site's trash (every type the person may delete), the row moved last first.
export function useTrash(site: number) {
  return useQuery({
    queryKey: trashKey(site),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/trash", { params: { path: { site } } })).items,
  });
}

// What a change of the trash moves: the trash, the menu's item and its badge, the lists and editors of entries (a
// restored entry is a draft there, a deleted one is gone) and the vocabularies' term trees (a restored term is back
// in its list and pickers).
export async function refreshTrash(client: QueryClient, site: number) {
  await Promise.all(
    ["trash", "manifest", "entries", "entry", "taxonomy-tree"].map((key) => client.invalidateQueries({ queryKey: [key, site] })),
  );
}

function chunks<T>(list: T[]): T[][] {
  const out: T[][] = [];
  for (let i = 0; i < list.length; i += TRASH_MAX) out.push(list.slice(i, i + TRASH_MAX));
  return out;
}

// One outcome per row asked, in the order asked. A call that fails marks its rows failed and the next ones still go:
// what the earlier calls did is never lost.
async function inChunks<R extends { type: string; trashId: string }>(
  rows: R[],
  call: (rows: R[]) => Promise<TrashResult[]>,
): Promise<TrashResult[]> {
  const out: TrashResult[] = [];
  for (const part of chunks(rows)) {
    try {
      out.push(...(await call(part)));
    } catch {
      out.push(...part.map((r) => ({ trashId: r.trashId, ok: false, code: "failed" as const })));
    }
  }
  return out;
}

// Brings rows back as drafts, each whole or not at all.
export function restoreRows(site: number, rows: RestoreRow[]): Promise<TrashResult[]> {
  return inChunks(rows, async (items) => unwrap(await api.POST("/sites/{site}/trash/restore", { params: { path: { site } }, body: { items } })).results);
}

// Deletes rows forever, at once.
export function purgeRows(site: number, rows: RestoreRow[]): Promise<TrashResult[]> {
  const items = (part: RestoreRow[]) => part.map((r) => ({ type: r.type, trashId: r.trashId }));
  return inChunks(rows, async (part) => unwrap(await api.POST("/sites/{site}/trash/purge", { params: { path: { site } }, body: { items: items(part) } })).results);
}

// A document or a language moved to the trash: a toast with Undo (drafts only), which restores the row the delete
// returned. It holds longer than other toasts and does not depend on the screen that deleted: the editor may be gone
// by the time Undo is clicked.
export function useMovedToTrash(site: number) {
  const toast = useToast();
  const client = useQueryClient();
  const navigate = useNavigate();
  return useCallback(
    (row: { type: string; trashId: string; title: string; live?: boolean }) => {
      const undo = () => {
        toast.dismiss(id);
        void restoreRows(site, [{ type: row.type, trashId: row.trashId }])
          .then(([result]) => {
            if (result?.ok) toast.push({ message: t("trash.restoredOne", { title: row.title }), tone: "success" });
            else
              toast.push({
                message: t("trash.undoFailed", { title: row.title }),
                tone: "error",
                action: { label: t("trash.open"), onClick: () => void navigate("/trash") },
              });
          })
          .then(() => refreshTrash(client, site));
      };
      // live: a live entry went, which asked first; no Undo for it, the trash restores it.
      const id = toast.push({
        message: t("trash.moved", { title: row.title }),
        tone: "success",
        ...(row.live ? {} : { timeout: 8000, action: { label: t("trash.undo"), onClick: undo } }),
      });
    },
    [toast, client, navigate, site],
  );
}
