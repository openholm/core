import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { callJSON } from "../api/client";
import type { components } from "../api/schema";
import type { BlockDef } from "./draft";

// Hand-typed client of the globals module's API (module operations are not in the core's generated types). Keep it in
// step with openholm.com/modules/globals/api.go (GlobalOut, createIn).

// The content type of the global blocks.
export const GLOBAL_TYPE = "globals.block";

// A global block as the editor shows it: in the insert menu and on a reference card.
export interface GlobalItem {
  // What a reference stores.
  doc: string;
  // The row read: in the page's language, else the default language's.
  id: string;
  locale: string;
  title: string;
  // Published: pages show its live blocks.
  live: boolean;
  // Live, with a draft that differs from what pages show.
  draftChanged: boolean;
  // The live blocks when live, else the draft's.
  blocks: unknown[];
  // Documents outside the trash that show it.
  uses: number;
}

export type DocUse = components["schemas"]["DocUseOut"];

// What the canvas gets about global blocks from the editor screen.
export interface CanvasGlobals {
  // The site's global blocks, by title (the Patterns tab).
  list: GlobalItem[];
  // The same by document; undefined while not known (loading, or not allowed): reference cards name the type only.
  byDoc?: ReadonlyMap<string, GlobalItem>;
  // Saves blocks as a new published global block and answers its document; undefined: not offered here.
  save?: (title: string, blocks: unknown[]) => Promise<string>;
  // Opens a global block's editor; undefined: no Edit button.
  edit?: (g: GlobalItem) => void;
}

const base = (site: number) => `/modules/globals/${site}/blocks`;
const listKey = (site: number) => ["globals", site] as const;

// The site's global blocks, each read in locale (else the default language).
export function useGlobals(site: number, locale: string, enabled = true) {
  return useQuery({
    queryKey: [...listKey(site), locale],
    queryFn: () => callJSON<GlobalItem[]>("GET", `${base(site)}${locale ? `?locale=${encodeURIComponent(locale)}` : ""}`),
    enabled,
    retry: false,
  });
}

// Saves blocks as a new global block, published at once; the lists are read again.
export function useCreateGlobal(site: number) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (body: { title: string; blocks: unknown[] }) => callJSON<{ doc: string; id: string }>("POST", base(site), body),
    onSettled: () => client.invalidateQueries({ queryKey: listKey(site) }),
  });
}

// The entries that show a global block.
export function useGlobalUses(site: number, doc: string, enabled = true) {
  return useQuery({
    queryKey: [...listKey(site), "uses", doc],
    queryFn: () => callJSON<DocUse[]>("GET", `${base(site)}/${encodeURIComponent(doc)}/uses`),
    enabled: enabled && doc !== "",
    retry: false,
  });
}

// The blocks summed up for a menu row: labels joined by " + ", a run of one type counted ("Heading + Card (3)").
export function patternSummary(blocks: unknown[], defs: Record<string, BlockDef>): string {
  const runs: { type: string; n: number }[] = [];
  for (const b of blocks) {
    const type = typeof b === "object" && b !== null && typeof (b as { type?: unknown }).type === "string" ? (b as { type: string }).type : "";
    if (type === "") continue;
    const last = runs[runs.length - 1];
    if (last && last.type === type) last.n++;
    else runs.push({ type, n: 1 });
  }
  return runs
    .map(({ type, n }) => {
      const label = Object.hasOwn(defs, type) ? defs[type]!.label : type;
      return n > 1 ? `${label} (${n})` : label;
    })
    .join(" + ");
}
