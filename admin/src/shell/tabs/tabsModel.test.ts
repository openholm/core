import { describe, expect, it } from "vitest";
import type { DocRoute, DocTab, TabsState } from "./tabsModel";
import { closeTabs, docRouteOf, EMPTY_TABS, loadTabs, MAX_TABS, neighbourOf, openRoute, setScreen, tabKey, tabsStorageKey, updateTab, visibleTabs } from "./tabsModel";

const seed = { title: "Seed", icon: "file" };

function tab(id: string, at = 0, type = "pages"): DocTab {
  return { key: tabKey(type, id), type, id, docId: `d-${id}`, path: `/c/${type}/${id}`, title: id, locale: "en", icon: "file", at };
}

function route(path: string): DocRoute {
  const r = docRouteOf(path.split("?")[0]!, path.includes("?") ? "?" + path.split("?")[1] : "");
  if (!r) throw new Error(`not a doc route: ${path}`);
  return r;
}

const state = (tabs: DocTab[], active: string | null, screen: string | null = null): TabsState => ({ screen, tabs, active });

describe("docRouteOf", () => {
  it("reads the editor, history, translate and new screens", () => {
    expect(docRouteOf("/c/pages/e1", "")).toEqual({ type: "pages", id: "e1", sub: "editor", path: "/c/pages/e1" });
    expect(docRouteOf("/c/pages/e1/history", "")).toEqual({ type: "pages", id: "e1", sub: "history", path: "/c/pages/e1/history" });
    expect(docRouteOf("/c/pages/e1/translate", "?from=uk")).toEqual({ type: "pages", id: "e1", sub: "translate", path: "/c/pages/e1/translate?from=uk" });
    expect(docRouteOf("/c/pages/new", "")).toEqual({ type: "pages", id: "new", sub: "editor", path: "/c/pages/new" });
  });

  it("is null for lists and other screens", () => {
    expect(docRouteOf("/c/pages", "")).toBeNull();
    expect(docRouteOf("/media", "")).toBeNull();
    expect(docRouteOf("/c/pages/e1/other", "")).toBeNull();
  });
});

describe("openRoute", () => {
  it("opens after the active", () => {
    const s = openRoute(state([tab("a"), tab("b")], "pages:a"), route("/c/pages/c"), route("/c/pages/a"), false, seed, 5);
    expect(s.tabs.map((x) => x.id)).toEqual(["a", "c", "b"]);
    expect(s.active).toBe("pages:c");
    expect(s.tabs[1]).toMatchObject({ title: "Seed", icon: "file", at: 5, docId: "" });
  });

  it("opens at the end with no active tab", () => {
    const s = openRoute(state([tab("a"), tab("b")], null), route("/c/pages/c"), null, false, seed, 5);
    expect(s.tabs.map((x) => x.id)).toEqual(["a", "b", "c"]);
  });

  it("focus keeps the sub-screen", () => {
    let s = openRoute(EMPTY_TABS, route("/c/pages/a"), null, false, seed, 1);
    s = openRoute(s, route("/c/pages/a/history"), route("/c/pages/a"), false, seed, 2);
    expect(s.tabs).toHaveLength(1);
    expect(s.tabs[0]!.path).toBe("/c/pages/a/history");
    expect(s.tabs[0]!.at).toBe(2);
  });

  it("focuses an open tab that is not active", () => {
    const s = openRoute(state([tab("a"), tab("b")], "pages:b"), route("/c/pages/a"), route("/c/pages/b"), false, seed, 9);
    expect(s.tabs.map((x) => x.id)).toEqual(["a", "b"]);
    expect(s.active).toBe("pages:a");
  });

  it("same document replaces in place", () => {
    const s = openRoute(state([tab("x"), tab("uk1"), tab("y")], "pages:uk1"), route("/c/pages/en1"), route("/c/pages/uk1"), true, seed, 3);
    expect(s.tabs.map((x) => x.key)).toEqual(["pages:x", "pages:en1", "pages:y"]);
    expect(s.tabs[1]).toMatchObject({ id: "en1", path: "/c/pages/en1", docId: "d-uk1", title: "Seed" });
    expect(s.active).toBe("pages:en1");
  });

  it("same document from a screen that is not the active tab adds a tab", () => {
    const s = openRoute(state([tab("x"), tab("uk1")], "pages:x"), route("/c/pages/en1"), route("/c/pages/uk1"), true, seed, 3);
    expect(s.tabs.map((x) => x.id)).toEqual(["x", "en1", "uk1"]);
  });

  it("new becomes the created document", () => {
    let s = openRoute(state([tab("a")], "pages:a"), route("/c/pages/new"), route("/c/pages/a"), false, { title: "New page", icon: "file" }, 1);
    expect(s.tabs.map((x) => x.key)).toEqual(["pages:a", "pages:new"]);
    s = openRoute(s, route("/c/pages/e9"), route("/c/pages/new"), false, seed, 2);
    expect(s.tabs.map((x) => x.key)).toEqual(["pages:a", "pages:e9"]);
    expect(s.active).toBe("pages:e9");
  });

  it("cap drops the oldest non-active", () => {
    const tabs = Array.from({ length: MAX_TABS }, (_, i) => tab(`t${i}`, 100 + i));
    // The active tab is the oldest; the next-oldest goes.
    tabs[3] = { ...tabs[3]!, at: 1 };
    tabs[7] = { ...tabs[7]!, at: 2 };
    const s = openRoute(state(tabs, "pages:t3"), route("/c/pages/n"), route("/c/pages/t3"), false, seed, 500);
    expect(s.tabs).toHaveLength(MAX_TABS);
    expect(s.tabs.some((x) => x.id === "t3")).toBe(true);
    expect(s.tabs.some((x) => x.id === "t7")).toBe(false);
    expect(s.tabs.some((x) => x.id === "n")).toBe(true);
  });
});

describe("closing and neighbours", () => {
  it("closeTabs clears the active it removes", () => {
    const s = closeTabs(state([tab("a"), tab("b")], "pages:a"), ["pages:a"]);
    expect(s.tabs.map((x) => x.id)).toEqual(["b"]);
    expect(s.active).toBeNull();
    expect(closeTabs(state([tab("a"), tab("b")], "pages:a"), ["pages:b"]).active).toBe("pages:a");
  });

  it("neighbourOf takes the right, else the left, else none", () => {
    const s = state([tab("a"), tab("b"), tab("c")], "pages:b");
    expect(neighbourOf(s, "pages:b")!.id).toBe("c");
    expect(neighbourOf(s, "pages:c")!.id).toBe("b");
    expect(neighbourOf(state([tab("a")], "pages:a"), "pages:a")).toBeNull();
  });
});

describe("updateTab and setScreen", () => {
  it("returns the same object when nothing changes", () => {
    const s = state([tab("a")], "pages:a");
    expect(updateTab(s, "pages:a", { title: "a", locale: "en" })).toBe(s);
    expect(updateTab(s, "pages:zz", { title: "x" })).toBe(s);
    const u = updateTab(s, "pages:a", { title: "About", docId: "d9" });
    expect(u.tabs[0]).toMatchObject({ title: "About", docId: "d9" });
    const w = setScreen(s, "/c/pages");
    expect(w.screen).toBe("/c/pages");
    expect(setScreen(w, "/c/pages")).toBe(w);
  });
});

describe("visibleTabs", () => {
  it("keeps the active tab visible", () => {
    expect(visibleTabs(["a", "b", "c", "d"], "d", 2)).toEqual({ shown: ["a", "d"], hidden: ["b", "c"] });
    expect(visibleTabs(["a", "b", "c", "d"], "b", 2)).toEqual({ shown: ["a", "b"], hidden: ["c", "d"] });
    expect(visibleTabs(["a", "b"], "b", 5)).toEqual({ shown: ["a", "b"], hidden: [] });
    expect(visibleTabs(["a", "b", "c"], "c", 0)).toEqual({ shown: ["c"], hidden: ["a", "b"] });
  });
});

describe("storage", () => {
  it("names the key by account and site", () => {
    expect(tabsStorageKey(7, 3)).toBe("openholm.tabs.7.3");
  });

  it("load drops bad data", () => {
    expect(loadTabs(null)).toEqual(EMPTY_TABS);
    expect(loadTabs("{")).toEqual(EMPTY_TABS);
    expect(loadTabs('{"tabs":"x"}')).toEqual(EMPTY_TABS);
    expect(loadTabs("[1,2]")).toEqual(EMPTY_TABS);
    const good = Array.from({ length: 25 }, (_, i) => tab(`g${i}`, i));
    const raw = JSON.stringify({
      screen: "//evil/c/pages",
      active: "pages:g1",
      tabs: [{ ...tab("bad"), path: "//evil/c/pages/bad" }, { ...tab("x"), title: 5 }, { foo: 1 }, tab("g0"), ...good],
    });
    const s = loadTabs(raw);
    expect(s.tabs.length).toBeLessThanOrEqual(MAX_TABS);
    expect(s.tabs.every((x) => x.id.startsWith("g"))).toBe(true);
    // A duplicate key is kept once.
    expect(s.tabs.filter((x) => x.id === "g0")).toHaveLength(1);
    expect(s.screen).toBeNull();
    expect(s.active).toBe("pages:g1");
  });

  it("load keeps a good state and drops an active it does not hold", () => {
    const raw = JSON.stringify({ screen: "/c/pages?status=draft", active: "pages:zz", tabs: [tab("a")] });
    expect(loadTabs(raw)).toEqual({ screen: "/c/pages?status=draft", active: null, tabs: [tab("a")] });
  });

  it("load drops a tab whose path is not its own document", () => {
    const raw = JSON.stringify({ screen: null, active: null, tabs: [{ ...tab("a"), path: "/media" }, { ...tab("b"), path: "/c/pages/zz" }] });
    expect(loadTabs(raw).tabs).toEqual([]);
  });
});
