import { describe, expect, it } from "vitest";
import { entryOf } from "../../test/fixtures";
import type { Entry } from "../useEntry";
import { emptyParams } from "./listParams";
import type { ListParams } from "./listParams";
import { applyParams, pageOf, rowStatus } from "./listModel";

const row = (over: Record<string, unknown>) => entryOf(over) as unknown as Entry;
const lang = (locale: string, status: string, extra: Record<string, unknown> = {}) => ({ locale, id: status === "missing" ? "" : `${locale}-id`, status, changed: false, outdated: false, ...extra });

const now = new Date("2026-12-14T12:00:00Z");
const env = { now, authorOf: (e: Entry) => e.createdByName, fieldMatch: () => true };
const titles = (rows: Entry[]) => rows.map((e) => e.title);
const apply = (rows: Entry[], p: Partial<ListParams>) => titles(applyParams(rows, { ...emptyParams, ...p }, env));

describe("row status", () => {
  it("covers every pill", () => {
    expect(rowStatus(row({ status: "published" }))).toBe("published");
    expect(rowStatus(row({ status: "published", changed: true }))).toBe("changed");
    expect(rowStatus(row({ status: "draft" }))).toBe("draft");
    expect(rowStatus(row({ status: "draft", publishedAt: "2026-10-01T10:00:00Z" }))).toBe("unpublished");
    expect(rowStatus(row({ status: "draft", schedule: { publishAt: "2026-12-20T09:00:00Z" } }))).toBe("scheduled");
    expect(rowStatus(row({ status: "published", changed: true, schedule: { publishAt: "2026-12-20T09:00:00Z" } }))).toBe("scheduled");
    expect(rowStatus(row({ status: "missing", id: "" }))).toBe("missing");
  });
});

describe("filters and sort", () => {
  const rows = [
    row({ id: "a", title: "About", slug: "about", address: "/about", status: "published", updatedAt: "2026-12-10T10:00:00Z", createdByName: "Olena" }),
    row({ id: "h", title: "Home", slug: "home", address: "/", status: "published", updatedAt: "2026-01-01T10:00:00Z", createdByName: "Alex" }),
    row({ id: "s", title: "Services", slug: "services", address: "/services", status: "draft", updatedAt: "2026-12-13T10:00:00Z", createdByName: "Alex",
      languages: [lang("uk", "draft"), lang("en", "missing")] }),
    row({ id: "", docId: "d9", title: "Contacts", slug: "", address: "", status: "missing", updatedAt: "" }),
    row({ id: "o", title: "Old news", slug: "old-news", address: "/old-news", status: "draft", publishedAt: "2026-05-01T10:00:00Z", updatedAt: "2026-06-01T10:00:00Z", createdByName: "Alex",
      languages: [lang("uk", "draft"), lang("en", "published", { outdated: true })] }),
  ];

  it("default sort: home first, newest first, missing last", () => {
    expect(apply(rows, {})).toEqual(["Home", "Services", "About", "Old news", "Contacts"]);
  });

  it("search matches title and address, any case", () => {
    expect(apply(rows, { q: "ABO" })).toEqual(["About"]);
    expect(apply(rows, { q: "/old" })).toEqual(["Old news"]);
  });

  it("status filter, several at once", () => {
    expect(apply(rows, { status: ["draft"] })).toEqual(["Services"]);
    expect(apply(rows, { status: ["unpublished", "missing"] })).toEqual(["Old news", "Contacts"]);
  });

  it("language coverage", () => {
    expect(apply(rows, { coverage: { locale: "en", shapes: ["none"] } })).toEqual(["Services"]);
    expect(apply(rows, { coverage: { locale: "en", shapes: ["old"] } })).toEqual(["Old news"]);
  });

  it("updated: within and older than 30 days, this year, dates", () => {
    expect(apply(rows, { updated: { op: "after", at: { days: 30 } } })).toEqual(["Services", "About"]);
    expect(apply(rows, { updated: { op: "before", at: { days: 30 } } })).toEqual(["Home", "Old news"]);
    expect(apply(rows, { updated: { op: "after", at: { year: true } } })).toEqual(["Home", "Services", "About", "Old news"]);
    expect(apply(rows, { updated: { op: "between", from: "2026-06-01", to: "2026-12-10" } })).toEqual(["About", "Old news"]);
  });

  it("sort by title and author", () => {
    expect(apply(rows, { sort: { key: "title", dir: "asc" } })).toEqual(["Home", "About", "Old news", "Services", "Contacts"]);
    expect(apply(rows, { sort: { key: "title", dir: "desc" } })).toEqual(["Home", "Services", "Old news", "About", "Contacts"]);
    expect(apply(rows, { sort: { key: "author", dir: "desc" } })[1]).toBe("About");
  });

  it("home leaves when filtered out", () => {
    expect(apply(rows, { status: ["draft"] })).not.toContain("Home");
  });
});

describe("pages", () => {
  const n = Array.from({ length: 30 }, (_, i) => i + 1);
  it("cuts a page and tells the range", () => {
    expect(pageOf(n, 1, 25)).toMatchObject({ page: 1, from: 1, to: 25, total: 30 });
    expect(pageOf(n, 2, 25).rows).toEqual([26, 27, 28, 29, 30]);
  });
  it("filter change resets page: a page past the end clamps to the last", () => {
    expect(pageOf([1, 2, 3], 3, 25)).toMatchObject({ page: 1, from: 1, to: 3, total: 3, rows: [1, 2, 3] });
    expect(pageOf([], 2, 25)).toMatchObject({ page: 1, from: 0, to: 0, total: 0 });
  });
});
