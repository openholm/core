import type { Shape } from "../coverage";

// What a content list shows: search, filters, sort and Table/Cards. It lives in the URL query and,
// named, in a saved view (params; versioned by v so later fields can be added). The page is the URL's alone.
export type RowStatus = "published" | "changed" | "draft" | "scheduled" | "unpublished" | "missing";
export const rowStatuses: RowStatus[] = ["published", "changed", "draft", "scheduled", "unpublished", "missing"];

// A point of the Updated filter: N days ago or the start of this year (kept relative, so a saved view stays true), or a
// day ("YYYY-MM-DD", the browser's zone as every date of the admin).
export type Anchor = { days: 7 | 30 } | { year: true } | { date: string };
export type UpdatedFilter = { op: "after" | "before"; at: Anchor } | { op: "between"; from: string; to: string };
export type SortKey = "title" | "status" | "updated" | "author";
export type Mode = "table" | "cards";

export interface ListParams {
  v: 1;
  q: string;
  status: RowStatus[];
  coverage: { locale: string; shapes: Shape[] } | null;
  updated: UpdatedFilter | null;
  // The type's listFields chips: field name → the ids picked.
  fields: Record<string, string[]>;
  // null: the default, Updated newest first.
  sort: { key: SortKey; dir: "asc" | "desc" } | null;
  mode: Mode;
}

export const emptyParams: ListParams = { v: 1, q: "", status: [], coverage: null, updated: null, fields: {}, sort: null, mode: "table" };

const shapes: Shape[] = ["full", "half", "draft", "old", "none"];
const sortKeys: SortKey[] = ["title", "status", "updated", "author"];
const day = /^\d{4}-\d{2}-\d{2}$/;

const list = (v: string | null) => (v ?? "").split(",").filter((x) => x !== "");

function anchorText(a: Anchor): string {
  if ("days" in a) return `${a.days}d`;
  if ("year" in a) return "year";
  return a.date;
}

function readAnchor(s: string): Anchor | null {
  if (s === "7d") return { days: 7 };
  if (s === "30d") return { days: 30 };
  if (s === "year") return { year: true };
  return day.test(s) ? { date: s } : null;
}

function updatedText(u: UpdatedFilter): string {
  return u.op === "between" ? `between:${u.from}..${u.to}` : `${u.op}:${anchorText(u.at)}`;
}

function readUpdated(s: string | null): UpdatedFilter | null {
  if (!s) return null;
  const [op, rest = ""] = s.split(/:(.*)/s, 2) as [string, string?];
  if (op === "between") {
    const [from = "", to = ""] = rest.split("..");
    return day.test(from) && day.test(to) ? { op, from, to } : null;
  }
  if (op !== "after" && op !== "before") return null;
  const at = readAnchor(rest);
  return at ? { op, at } : null;
}

// The params a URL query holds, with the page (from 1) and the saved view's id. What the site or the type no longer
// has (a language, a listFields field) and values that make no sense are dropped.
export function readParams(search: URLSearchParams, ctx: { locales: string[]; fields: string[] }): ListParams & { page: number; view: number | null } {
  const status = list(search.get("status")).filter((s): s is RowStatus => (rowStatuses as string[]).includes(s));
  let coverage: ListParams["coverage"] = null;
  const cov = search.get("cov");
  if (cov) {
    const [locale = "", rest = ""] = cov.split(":", 2);
    const picked = list(rest).filter((s): s is Shape => (shapes as string[]).includes(s));
    if (ctx.locales.includes(locale) && picked.length > 0) coverage = { locale, shapes: picked };
  }
  const fields: Record<string, string[]> = {};
  for (const [k, v] of search) {
    if (!k.startsWith("f.")) continue;
    const name = k.slice(2);
    const ids = list(v);
    if (ctx.fields.includes(name) && ids.length > 0) fields[name] = ids;
  }
  let sort: ListParams["sort"] = null;
  const [key = "", dir = ""] = (search.get("sort") ?? "").split(".");
  if ((sortKeys as string[]).includes(key) && (dir === "asc" || dir === "desc")) sort = { key: key as SortKey, dir };
  const page = Number.parseInt(search.get("page") ?? "", 10);
  const view = Number.parseInt(search.get("view") ?? "", 10);
  return {
    v: 1,
    q: search.get("q") ?? "",
    status,
    coverage,
    updated: readUpdated(search.get("upd")),
    fields,
    sort,
    mode: search.get("mode") === "cards" ? "cards" : "table",
    page: Number.isFinite(page) && page > 0 ? page : 1,
    view: Number.isFinite(view) && view > 0 ? view : null,
  };
}

// The URL query of params, page and view; defaults are left out, apart from mode.
export function writeParams(p: ListParams, page: number, view: number | null): URLSearchParams {
  const s = new URLSearchParams();
  if (p.q !== "") s.set("q", p.q);
  if (p.status.length > 0) s.set("status", p.status.join(","));
  if (p.coverage) s.set("cov", `${p.coverage.locale}:${p.coverage.shapes.join(",")}`);
  if (p.updated) s.set("upd", updatedText(p.updated));
  for (const [name, ids] of Object.entries(p.fields)) if (ids.length > 0) s.set(`f.${name}`, ids.join(","));
  if (p.sort) s.set("sort", `${p.sort.key}.${p.sort.dir}`);
  // Always named: a list address (Back, a saved view's link) shows the same view in any browser, whatever Table/Cards
  // that browser keeps for a bare /c/:type.
  s.set("mode", p.mode);
  if (page > 1) s.set("page", String(page));
  if (view !== null) s.set("view", String(view));
  return s;
}

// The params of a saved view: what it stored over the defaults, without the page.
export function paramsOf(stored: unknown, ctx: { locales: string[]; fields: string[] }): ListParams {
  if (typeof stored !== "object" || stored === null) return emptyParams;
  const p = { ...emptyParams, ...(stored as Partial<ListParams>) };
  // Through the URL form, so a stored view is checked like a typed address.
  const { page: _page, view: _view, ...rest } = readParams(writeParams(p, 1, null), ctx);
  return rest;
}

const sorted = (xs: string[]) => [...xs].sort().join(",");

// Whether two params show the same list (the order inside a list does not matter).
export function sameParams(a: ListParams, b: ListParams): boolean {
  const norm = (p: ListParams) => {
    const s = writeParams({ ...p, status: [...p.status].sort(), coverage: p.coverage && { ...p.coverage, shapes: [...p.coverage.shapes].sort() as Shape[] } }, 1, null);
    const fields = Object.keys(p.fields)
      .filter((k) => (p.fields[k] ?? []).length > 0)
      .sort()
      .map((k) => `${k}=${sorted(p.fields[k] ?? [])}`);
    for (const k of [...s.keys()]) if (k.startsWith("f.")) s.delete(k);
    s.sort();
    return `${s.toString()}|${fields.join("&")}`;
  };
  return norm(a) === norm(b);
}
