import { shapeOf } from "../coverage";
import { isHome } from "../address";
import { scheduleOf } from "../schedule";
import type { Entry } from "../useEntry";
import type { Anchor, ListParams, RowStatus } from "./listParams";

// The one pill of a row (List "Status"): Scheduled over Draft and Changed, Unpublished for a draft that was live.
export function rowStatus(e: Entry): RowStatus {
  if (e.status === "missing") return "missing";
  if (scheduleOf(e)?.publishAt) return "scheduled";
  if (e.status === "published") return e.changed ? "changed" : "published";
  return e.publishedAt ? "unpublished" : "draft";
}

export interface ModelEnv {
  now: Date;
  // The Author column's name of a row (sort).
  authorOf: (e: Entry) => string;
  // Whether a row's listFields field holds one of ids.
  fieldMatch: (e: Entry, field: string, ids: string[]) => boolean;
}

const DAY = 24 * 60 * 60 * 1000;

// The start of a local day "YYYY-MM-DD".
function dayStart(s: string): number {
  const [y = 0, m = 1, d = 1] = s.split("-").map(Number);
  return new Date(y, m - 1, d).getTime();
}

function anchorTime(a: Anchor, now: Date): number {
  if ("days" in a) return now.getTime() - a.days * DAY;
  if ("year" in a) return new Date(now.getFullYear(), 0, 1).getTime();
  return dayStart(a.date);
}

function updatedMatch(e: Entry, p: ListParams, now: Date): boolean {
  const u = p.updated;
  if (!u) return true;
  const t = Date.parse(e.updatedAt);
  if (Number.isNaN(t)) return false;
  if (u.op === "between") return t >= dayStart(u.from) && t < dayStart(u.to) + DAY;
  const at = anchorTime(u.at, now);
  return u.op === "after" ? t >= at : t < at;
}

const statusOrder: RowStatus[] = ["draft", "changed", "scheduled", "published", "unpublished", "missing"];

// The rows that pass the search and the filters, in the list's order: the type's home page first, the rows missing in
// this language last, the rest by the sort (default: Updated, newest first).
export function applyParams(rows: Entry[], p: ListParams, env: ModelEnv): Entry[] {
  const q = p.q.trim().toLowerCase();
  const shown = rows.filter((e) => {
    if (q !== "" && !e.title.toLowerCase().includes(q) && !(e.address ?? "").toLowerCase().includes(q)) return false;
    if (p.status.length > 0 && !p.status.includes(rowStatus(e))) return false;
    if (p.coverage) {
      const cov = p.coverage;
      const l = e.languages?.find((x) => x.locale === cov.locale);
      if (!l || !cov.shapes.includes(shapeOf(l))) return false;
    }
    if (!updatedMatch(e, p, env.now)) return false;
    return Object.entries(p.fields).every(([name, ids]) => ids.length === 0 || env.fieldMatch(e, name, ids));
  });
  const sort = p.sort ?? { key: "updated", dir: "desc" };
  const sign = sort.dir === "asc" ? 1 : -1;
  const cmp = (a: Entry, b: Entry): number => {
    switch (sort.key) {
      case "title":
        return a.title.localeCompare(b.title);
      case "author":
        return env.authorOf(a).localeCompare(env.authorOf(b));
      case "status":
        return statusOrder.indexOf(rowStatus(a)) - statusOrder.indexOf(rowStatus(b));
      case "updated":
        return Date.parse(a.updatedAt) - Date.parse(b.updatedAt);
    }
  };
  const rank = (e: Entry) => (e.status === "missing" ? 2 : isHome(e.slug) ? 0 : 1);
  return [...shown].sort((a, b) => rank(a) - rank(b) || (rank(a) === 2 ? 0 : sign * cmp(a, b)));
}

// One page of rows (from 1); a page past the end is the last one.
export function pageOf<T>(rows: T[], page: number, size: number): { rows: T[]; page: number; from: number; to: number; total: number } {
  const total = rows.length;
  const last = Math.max(1, Math.ceil(total / size));
  const p = Math.min(Math.max(1, page), last);
  const start = (p - 1) * size;
  const cut = rows.slice(start, start + size);
  return { rows: cut, page: p, from: cut.length > 0 ? start + 1 : 0, to: start + cut.length, total };
}
