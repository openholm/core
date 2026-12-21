import { useCallback, useMemo } from "react";
import { useSearchParams } from "react-router";
import type { ListParams, MediaKind } from "./api";

export type LibrarySort = NonNullable<ListParams["sort"]>;
export type LibraryView = "grid" | "list";

// The library's filters, kept in the address so a link (the nav badge's "Missing alt") opens them.
export interface LibraryFilters {
  q: string;
  kind: MediaKind[];
  from: string;
  to: string;
  by: number;
  folder: string;
  tag: number;
  unused: boolean;
  missingAlt: boolean;
  sort: LibrarySort;
  view: LibraryView;
}

export const KINDS: MediaKind[] = ["image", "gif", "svg", "pdf", "video"];
const SORTS: LibrarySort[] = ["newest", "oldest", "name", "size"];
const DAY = /^\d{4}-\d{2}-\d{2}$/;

// The address keys the filters use; anything else (?site=, the open file) is left alone.
const KEYS = ["q", "kind", "from", "to", "by", "folder", "tag", "unused", "missingAlt", "sort", "view"];

const num = (v: string | null) => {
  const n = Number(v);
  return Number.isInteger(n) && n > 0 ? n : 0;
};

export function parseFilters(sp: URLSearchParams): LibraryFilters {
  const sort = sp.get("sort") as LibrarySort;
  const folder = sp.get("folder") ?? "";
  return {
    q: sp.get("q") ?? "",
    kind: (sp.get("kind") ?? "").split(",").filter((k): k is MediaKind => KINDS.includes(k as MediaKind)),
    from: DAY.test(sp.get("from") ?? "") ? sp.get("from")! : "",
    to: DAY.test(sp.get("to") ?? "") ? sp.get("to")! : "",
    by: num(sp.get("by")),
    folder: folder === "none" || num(folder) > 0 ? folder : "",
    tag: num(sp.get("tag")),
    unused: sp.get("unused") === "1",
    missingAlt: sp.get("missingAlt") === "1",
    sort: SORTS.includes(sort) ? sort : "newest",
    view: sp.get("view") === "list" ? "list" : "grid",
  };
}

// Writes f into sp, defaults left out.
function writeFilters(sp: URLSearchParams, f: LibraryFilters) {
  for (const k of KEYS) sp.delete(k);
  if (f.q) sp.set("q", f.q);
  if (f.kind.length > 0) sp.set("kind", f.kind.join(","));
  if (f.from) sp.set("from", f.from);
  if (f.to) sp.set("to", f.to);
  if (f.by) sp.set("by", String(f.by));
  if (f.folder) sp.set("folder", f.folder);
  if (f.tag) sp.set("tag", String(f.tag));
  if (f.unused) sp.set("unused", "1");
  if (f.missingAlt) sp.set("missingAlt", "1");
  if (f.sort !== "newest") sp.set("sort", f.sort);
  if (f.view !== "grid") sp.set("view", f.view);
}

// What the list asks the core for: hidden files too.
export function listParamsOf(f: LibraryFilters): ListParams {
  return {
    library: true,
    q: f.q || undefined,
    kind: f.kind.length > 0 ? f.kind : undefined,
    from: f.from || undefined,
    to: f.to || undefined,
    by: f.by || undefined,
    folder: f.folder || undefined,
    tag: f.tag || undefined,
    unused: f.unused || undefined,
    missingAlt: f.missingAlt || undefined,
    sort: f.sort === "newest" ? undefined : f.sort,
  };
}

// True when the list is narrowed (the order and the view do not narrow it).
export const isFiltered = (f: LibraryFilters) =>
  f.q !== "" || f.kind.length > 0 || f.from !== "" || f.to !== "" || f.by > 0 || f.folder !== "" || f.tag > 0 || f.unused || f.missingAlt;

// The filters from the address and a setter that keeps the other parameters.
export function useLibraryFilters() {
  const [sp, setSp] = useSearchParams();
  const filters = useMemo(() => parseFilters(sp), [sp]);
  const set = useCallback(
    (change: Partial<LibraryFilters>) =>
      setSp(
        (prev) => {
          const next = new URLSearchParams(prev);
          writeFilters(next, { ...parseFilters(prev), ...change });
          return next;
        },
        { replace: true },
      ),
    [setSp],
  );
  // Clear filters: the order and the view stay.
  const clear = useCallback(
    () => set({ q: "", kind: [], from: "", to: "", by: 0, folder: "", tag: 0, unused: false, missingAlt: false }),
    [set],
  );
  return { filters, set, clear };
}

// The file the library shows in its detail drawer, ?file=<pid>. replace: stepping from file to file keeps one
// history entry.
export function useOpenFile(): (pid: string, replace?: boolean) => void {
  const [, setSp] = useSearchParams();
  return useCallback(
    (pid: string, replace = false) =>
      setSp(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.set("file", pid);
          return next;
        },
        { replace },
      ),
    [setSp],
  );
}

// The open file's pid ("" for none) and closing the drawer; the filters stay.
export function useFileParam(): { pid: string; close: () => void } {
  const [sp, setSp] = useSearchParams();
  const close = useCallback(
    () =>
      setSp((prev) => {
        const next = new URLSearchParams(prev);
        next.delete("file");
        return next;
      }),
    [setSp],
  );
  return { pid: sp.get("file") ?? "", close };
}
