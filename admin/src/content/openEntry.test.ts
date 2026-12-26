import { describe, expect, it, vi } from "vitest";
import { ApiError } from "../api/errors";
import { entryOf } from "../test/fixtures";
import { onFreshVersion, serverDraft, unsharedOf, withSharedOf } from "./openEntry";
import type { Entry } from "./useEntry";

const e = (over: Record<string, unknown> = {}) => entryOf(over) as unknown as Entry;
const conflict = () => new ApiError(409, "conflict", { status: 409, code: "conflict" } as never);

describe("serverDraft", () => {
  const base = e({ fields: { title: "A", seo: { a: 1, b: 2 } }, blocks: [{ id: "1", type: "x", data: { p: 1, q: 2 } }, { id: "2", type: "y" }] });
  const key = serverDraft(base, []);
  it("does not see the order of keys, the version or the status", () => {
    const same = e({ version: "v9", status: "published", fields: { seo: { b: 2, a: 1 }, title: "A" }, blocks: [{ type: "x", data: { q: 2, p: 1 }, id: "1" }, { id: "2", type: "y" }] });
    expect(serverDraft(same, [])).toBe(key);
  });
  it.each([
    ["the address", { slug: "other" }],
    ["a field", { fields: { title: "B", seo: { a: 1, b: 2 } } }],
    ["the order of blocks", { blocks: [{ id: "2", type: "y" }, { id: "1", type: "x", data: { p: 1, q: 2 } }] }],
  ])("sees %s", (_, over) => {
    expect(serverDraft({ ...base, ...over } as Entry, [])).not.toBe(key);
  });
  it("leaves the shared fields out", () => {
    const one = e({ fields: { title: "A", date: "1" } });
    const two = e({ fields: { title: "A", date: "2" } });
    expect(serverDraft(one, ["date"])).toBe(serverDraft(two, ["date"]));
    expect(serverDraft(one, [])).not.toBe(serverDraft(two, []));
  });
  it("no blocks and an empty list are the same", () => {
    expect(serverDraft(e({ blocks: null }), [])).toBe(serverDraft(e({ blocks: [] }), []));
  });
});

describe("shared fields", () => {
  const schema = { properties: { title: {}, date: { "x-openholm-shared": true } } };
  it("only a translation leaves them to the default language", () => {
    expect(unsharedOf("uk", "en", schema)).toEqual(["date"]);
    expect(unsharedOf("en", "en", schema)).toEqual([]);
    expect(unsharedOf("", "en", schema)).toEqual([]);
  });
  it("replaces, adds and removes them, and nothing else", () => {
    const d = { slug: "s", fields: { title: "Mine", a: 1, b: 2 }, blocks: [] };
    const next = withSharedOf(d, { title: "Theirs", a: 5, c: 3 }, ["a", "b", "c"]);
    expect(next).toEqual({ slug: "s", fields: { title: "Mine", a: 5, c: 3 }, blocks: [] });
    expect(Object.keys(next.fields)).toEqual(["title", "a", "c"]);
  });
  it("gives the same draft back when nothing moved", () => {
    const d = { slug: "s", fields: { title: "Mine", a: { x: 1 } }, blocks: [] };
    expect(withSharedOf(d, { title: "Theirs", a: { x: 1 } }, ["a", "b"])).toBe(d);
  });
});

describe("onFreshVersion", () => {
  function setup(fresh: Entry | Error, same = true) {
    let version = "v1";
    return {
      version: () => version,
      read: vi.fn(async () => {
        if (fresh instanceof Error) throw fresh;
        return fresh;
      }),
      same: () => same,
      take: vi.fn((f: Entry) => void (version = f.version)),
    };
  }
  it("calls once when nothing is in the way", async () => {
    const o = setup(e());
    const call = vi.fn(async (v: string) => v);
    expect(await onFreshVersion(call, o)).toBe("v1");
    expect(o.read).not.toHaveBeenCalled();
  });
  it("the same draft: takes the version and calls again", async () => {
    const o = setup(e({ version: "v2" }));
    const call = vi.fn(async (v: string) => {
      if (v === "v1") throw conflict();
      return v;
    });
    expect(await onFreshVersion(call, o)).toBe("v2");
    expect(o.take).toHaveBeenCalledTimes(1);
  });
  it("another draft: the conflict", async () => {
    const o = setup(e({ version: "v2" }), false);
    const call = vi.fn(async () => {
      throw conflict();
    });
    await expect(onFreshVersion(call, o)).rejects.toMatchObject({ status: 409 });
    expect(call).toHaveBeenCalledTimes(1);
    expect(o.take).not.toHaveBeenCalled();
  });
  it("a second conflict is the answer", async () => {
    const o = setup(e({ version: "v2" }));
    const call = vi.fn(async () => {
      throw conflict();
    });
    await expect(onFreshVersion(call, o)).rejects.toMatchObject({ status: 409 });
    expect(call).toHaveBeenCalledTimes(2);
  });
  it("a read that fails leaves the conflict", async () => {
    const o = setup(new TypeError("no network"));
    await expect(onFreshVersion(async () => Promise.reject(conflict()), o)).rejects.toMatchObject({ status: 409 });
  });
  it("another refusal is not looked into", async () => {
    const o = setup(e());
    const taken = new ApiError(409, "slug_taken", { status: 409, code: "slug_taken" } as never);
    await expect(onFreshVersion(async () => Promise.reject(taken), o)).rejects.toBe(taken);
    expect(o.read).not.toHaveBeenCalled();
  });
});
