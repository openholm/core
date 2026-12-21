import { describe, expect, it } from "vitest";
import type { ListParams } from "./listParams";
import { emptyParams, readParams, sameParams, writeParams } from "./listParams";

const ctx = { locales: ["uk", "en"], fields: ["tags", "author"] };

describe("list params in the URL", () => {
  it("defaults write only the mode", () => {
    expect(writeParams(emptyParams, 1, null).toString()).toBe("mode=table");
  });

  it("every key round-trips", () => {
    const p: ListParams = {
      v: 1,
      q: "about us",
      status: ["draft", "changed"],
      coverage: { locale: "en", shapes: ["none", "old"] },
      updated: { op: "between", from: "2026-10-01", to: "2026-11-01" },
      fields: { tags: ["g1", "g2"] },
      sort: { key: "title", dir: "asc" },
      mode: "cards",
    };
    const search = writeParams(p, 3, 12);
    expect(search.get("status")).toBe("draft,changed");
    expect(search.get("cov")).toBe("en:none,old");
    expect(search.get("upd")).toBe("between:2026-10-01..2026-11-01");
    expect(search.get("sort")).toBe("title.asc");
    expect(search.get("f.tags")).toBe("g1,g2");
    expect(search.get("mode")).toBe("cards");
    const back = readParams(search, ctx);
    expect(back.page).toBe(3);
    expect(back.view).toBe(12);
    expect(sameParams(back, p)).toBe(true);
  });

  it("relative and dated Updated filters round-trip", () => {
    const cases: [string, ListParams["updated"]][] = [
      ["after:30d", { op: "after", at: { days: 30 } }],
      ["before:30d", { op: "before", at: { days: 30 } }],
      ["after:7d", { op: "after", at: { days: 7 } }],
      ["after:year", { op: "after", at: { year: true } }],
      ["after:2026-10-03", { op: "after", at: { date: "2026-10-03" } }],
    ];
    for (const [text, updated] of cases) {
      const search = writeParams({ ...emptyParams, updated }, 1, null);
      expect(search.get("upd")).toBe(text);
      expect(readParams(search, ctx).updated).toEqual(updated);
    }
  });

  it("unknown locale and field are dropped", () => {
    const back = readParams(new URLSearchParams("cov=de:none&f.colour=red&f.tags=g1"), ctx);
    expect(back.coverage).toBeNull();
    expect(back.fields).toEqual({ tags: ["g1"] });
  });

  it("bad values are ignored", () => {
    const back = readParams(new URLSearchParams("upd=sideways&status=draft,lost&sort=colour.up&page=-2&mode=grid&view=x&cov=en:square"), ctx);
    expect(back.updated).toBeNull();
    expect(back.status).toEqual(["draft"]);
    expect(back.sort).toBeNull();
    expect(back.page).toBe(1);
    expect(back.mode).toBe("table");
    expect(back.view).toBeNull();
    expect(back.coverage).toBeNull();
  });

  it("sameParams ignores order inside lists", () => {
    expect(sameParams({ ...emptyParams, status: ["draft", "changed"] }, { ...emptyParams, status: ["changed", "draft"] })).toBe(true);
    expect(sameParams({ ...emptyParams, q: "a" }, emptyParams)).toBe(false);
  });
});
