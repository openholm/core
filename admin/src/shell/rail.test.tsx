import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { beforeEach, describe, expect, it } from "vitest";
import { manifestOf, meOf, sectionIn } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { renderApp, renderTree } from "../test/renderApp";
import { PanelContent } from "./panelSlot";
import { Shell } from "./Shell";

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
});

type M = ReturnType<typeof manifestOf>;

function serve(m: M) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(m),
  });
}

// Content (Pages), Media, Inbox and a settings section.
function full(): M {
  const m = manifestOf(1, true);
  sectionIn(m, "media").items.push({ id: "media", label: "Media", route: "/media" });
  sectionIn(m, "messages").items.push({ id: "inbox", label: "Inbox", route: "/inbox" });
  // The core lists sections in its order: content, media, messages, then the settings ones.
  const order = ["content", "media", "messages", "site.access", "workspace"];
  m.sections.sort((a, b) => order.indexOf(a.id) - order.indexOf(b.id));
  return m;
}

const rail = () => screen.getByRole("navigation", { name: "Sections" });
const panel = (name = "Content navigation") => screen.queryByRole("complementary", { name });

describe("rail and section panel", () => {
  it("rail lists main sections then Settings", async () => {
    serve(full());
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    const links = within(rail()).getAllByRole("link").map((a) => a.textContent);
    expect(links).toEqual(["Content", "Media", "Inbox", "Settings"]);
    expect(within(rail()).queryByText("Dashboard")).toBeNull();
    expect(within(rail()).getByRole("link", { name: "Content" }).getAttribute("aria-current")).toBe("page");
    expect(within(rail()).getByRole("link", { name: "Settings" }).getAttribute("href")).toBe("/settings/people");
  });

  it("content panel with one type", async () => {
    serve(manifestOf());
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    const p = panel()!;
    expect(within(p).getByText("Content")).toBeTruthy();
    expect(within(p).getByRole("button", { name: "New document" })).toBeTruthy();
    expect(within(p).getByText("Types")).toBeTruthy();
    expect(within(p).getByRole("link", { name: "Pages" })).toBeTruthy();
  });

  it("new document menu lists the types the person may create", async () => {
    serve(manifestOf());
    const { router } = renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    const user = userEvent.setup();
    await user.click(within(panel()!).getByRole("button", { name: "New document" }));
    await user.click(screen.getByRole("menuitem", { name: "New page" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/new"));
  });

  it("groups and footer", async () => {
    const m = manifestOf();
    const content = sectionIn(m, "content");
    content.items[0]!.group = "types";
    content.items.push({ id: "scheduled", label: "Scheduled", route: "/scheduled", group: "workflow" }, { id: "trash", label: "Trash", route: "/trash", group: "footer" });
    serve(m);
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    const p = panel()!;
    const text = p.textContent ?? "";
    expect(text.indexOf("Workflow")).toBeLessThan(text.indexOf("Scheduled"));
    expect(text.indexOf("Scheduled")).toBeLessThan(text.indexOf("Trash"));
    expect(within(p).queryByText("Footer")).toBeNull();
    const links = within(p).getAllByRole("link").map((a) => a.textContent);
    expect(links[links.length - 1]).toBe("Trash");
  });

  it("module groups sit between Types and Workflow, flat", async () => {
    const m = manifestOf();
    const content = sectionIn(m, "content");
    content.items.push(
      { id: "blog.post", label: "Posts", route: "/c/blog.post", group: "blog" },
      { id: "taxonomy.blog_categories", label: "Categories", route: "/t/taxonomy.blog_categories", group: "blog" },
      { id: "taxonomy.blog_tags", label: "Tags", route: "/t/taxonomy.blog_tags", group: "blog" },
      { id: "blog.author", label: "Authors", route: "/c/blog.author", group: "blog" },
      { id: "scheduled", label: "Scheduled", route: "/scheduled", group: "workflow" },
      { id: "trash", label: "Trash", route: "/trash", group: "footer" },
    );
    content.groups = [{ id: "blog", label: "Blog" }];
    serve(m);
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages", level: 1 });
    const p = panel()!;
    const text = p.textContent ?? "";
    const order = ["Types", "Pages", "Blog", "Posts", "Categories", "Tags", "Authors", "Workflow", "Scheduled"].map((w) => text.indexOf(w));
    expect(order.every((at) => at >= 0)).toBe(true);
    expect(order).toEqual([...order].sort((a, b) => a - b));
    const blog = within(p).getByRole("heading", { name: "Blog", level: 2 }).closest("section")!;
    expect(within(blog).getAllByRole("link").map((a) => a.textContent)).toEqual(["Posts", "Categories", "Tags", "Authors"]);
    // One level: no list inside the group's list.
    expect(blog.querySelectorAll("ul ul")).toHaveLength(0);
    // Every item of the group has the document icon, as in Types.
    expect(blog.querySelectorAll("svg")).toHaveLength(4);
  });

  it("module group without items is not drawn", async () => {
    const m = manifestOf();
    sectionIn(m, "content").groups = [{ id: "blog", label: "Blog" }];
    serve(m);
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages", level: 1 });
    expect(within(panel()!).queryByRole("heading", { name: "Blog" })).toBeNull();
  });

  it("item in an undeclared group falls back to Types", async () => {
    const m = manifestOf();
    sectionIn(m, "content").items.push({ id: "gone.x", label: "Gone", route: "/c/gone.x", group: "gone" });
    serve(m);
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages", level: 1 });
    const types = within(panel()!).getByRole("heading", { name: "Types", level: 2 }).closest("section")!;
    expect(within(types).getAllByRole("link").map((a) => a.textContent)).toEqual(["Pages", "Gone"]);
  });

  it("items show their own icons", async () => {
    const m = manifestOf();
    const content = sectionIn(m, "content");
    content.items[0]!.icon = "file";
    content.items.push(
      { id: "blog.post", label: "Posts", route: "/c/blog.post", group: "blog", icon: "newspaper" },
      { id: "taxonomy.blog_tags", label: "Tags", route: "/t/taxonomy.blog_tags", group: "blog", icon: "tag" },
    );
    content.groups = [{ id: "blog", label: "Blog" }];
    serve(m);
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages", level: 1 });
    const svgOf = (name: string) => within(panel()!).getByRole("link", { name }).querySelector("svg")!.getAttribute("class") ?? "";
    expect(svgOf("Pages")).toContain("lucide-file-text");
    expect(svgOf("Posts")).toContain("lucide-newspaper");
    expect(svgOf("Tags")).toContain("lucide-tag");
  });

  it("own icon beats group default", async () => {
    const m = manifestOf();
    sectionIn(m, "content").items.push({ id: "scheduled", label: "Scheduled", route: "/scheduled", group: "workflow", icon: "package" });
    serve(m);
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages", level: 1 });
    const cls = within(panel()!).getByRole("link", { name: "Scheduled" }).querySelector("svg")!.getAttribute("class") ?? "";
    expect(cls).toContain("lucide-package");
    expect(cls).not.toContain("lucide-clock");
  });

  it("unknown icon falls back to the document", async () => {
    const m = manifestOf();
    sectionIn(m, "content").items.push({ id: "x.y", label: "Odd", route: "/c/x.y", icon: "nope" });
    serve(m);
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages", level: 1 });
    expect(within(panel()!).getByRole("link", { name: "Odd" }).querySelector("svg")!.getAttribute("class")).toContain("lucide-file-text");
  });

  it("media has no panel", async () => {
    const m = full();
    sectionIn(m, "media").items[0]!.badge = { count: 9, label: "media.lib.missingAlt", route: "/media?missingAlt=1" };
    serve(m);
    renderApp("/media");
    await waitFor(() => expect(within(rail()).getByRole("link", { name: "Media" }).getAttribute("aria-current")).toBe("page"));
    expect(screen.queryByRole("complementary", { name: /navigation$/ })).toBeNull();
    expect(within(rail()).queryByText("9")).toBeNull();
  });

  it("editor folds the panel", async () => {
    serve(manifestOf());
    const { router } = renderApp("/c/pages/1");
    await waitFor(() => expect(rail()).toBeTruthy());
    expect(panel()).toBeNull();
    const user = userEvent.setup();
    await user.keyboard("{Meta>}\\{/Meta}");
    expect(await screen.findByRole("complementary", { name: "Content navigation" })).toBeTruthy();
    await router.navigate("/c/pages/2");
    await waitFor(() => expect(panel()).toBeNull());
  });

  it("fold outside the editor is remembered", async () => {
    serve(manifestOf());
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    expect(panel()).toBeTruthy();
    await userEvent.setup().keyboard("{Control>}\\{/Control}");
    await waitFor(() => expect(panel()).toBeNull());
    expect(localStorage.getItem("openholm.panel.folded")).toBe("1");
  });

  it("the active rail entry unfolds a folded panel", async () => {
    serve(manifestOf());
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    const user = userEvent.setup();
    await user.keyboard("{Control>}\\{/Control}");
    await waitFor(() => expect(panel()).toBeNull());
    await user.click(within(rail()).getByRole("link", { name: "Content" }));
    expect(await screen.findByRole("complementary", { name: "Content navigation" })).toBeTruthy();
    expect(localStorage.getItem("openholm.panel.folded")).toBe("0");
  });

  it("a Cyrillic layout still folds with Ctrl+\\", async () => {
    serve(manifestOf());
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    fireEvent.keyDown(window, { key: "ё", code: "Backslash", ctrlKey: true });
    await waitFor(() => expect(panel()).toBeNull());
  });

  it("panel slot", async () => {
    const m = full();
    sectionIn(m, "messages").items[0]!.route = "/x";
    serve(m);
    renderTree(
      <Routes>
        <Route element={<Shell />}>
          <Route path="/x" element={<PanelContent>Folders here</PanelContent>} />
        </Route>
      </Routes>,
      "/x",
    );
    const p = await screen.findByRole("complementary", { name: "Inbox navigation" });
    expect(within(p).getByText("Folders here")).toBeTruthy();
  });

  it("settings mode lives in the panel", async () => {
    serve(full());
    renderApp("/settings/people");
    const p = await screen.findByRole("complementary", { name: "Settings navigation" });
    expect(within(p).getByRole("navigation", { name: "Settings" })).toBeTruthy();
    expect(within(rail()).getByRole("link", { name: "Settings" }).getAttribute("aria-current")).toBe("page");
  });
});
