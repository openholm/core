import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { entryOf, manifestOf, meOf } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";
import { projectFieldsSchema } from "../test/schemas";
import { canPublishAll, canUnpublishAll, publishAll } from "./allLanguages";
import { formatDateTime, formatTime } from "./format";

type Routes = Parameters<typeof mockApi>[0];

const BASE = "/sites/1/collections/pages/entries";

function signedIn(extra: Routes, manifest: Record<string, unknown> = {}) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json({ ...manifestOf(1), ...manifest }),
    ...extra,
  });
}

const lang = (locale: string, id: string, status: string, over: Record<string, unknown> = {}) => ({ locale, id, status, changed: false, outdated: false, ...over });
const SOURCE_AT = "2026-11-02T11:40:00Z";

// en is the source (live v2); uk was made from en v1, so it is outdated; de is missing.
function enSource(langs = [lang("en", "e1", "published"), lang("uk", "e2", "published", { changed: true, outdated: true }), lang("de", "", "missing")]) {
  return entryOf({
    id: "e1",
    status: "published",
    publishedVersion: 2,
    lastPublishedAt: SOURCE_AT,
    live: { slug: "about" },
    languages: langs,
  });
}

function ukTranslation(over: Record<string, unknown> = {}) {
  return entryOf({
    id: "e2",
    locale: "uk",
    title: "Про мене",
    fields: { title: "Про мене" },
    status: "published",
    changed: true,
    outdated: true,
    sourceLocale: "en",
    sourceVersion: 1,
    publishedVersion: 1,
    lastPublishedAt: "2026-11-01T09:00:00Z",
    live: { slug: "about" },
    version: "v5",
    languages: [lang("en", "e1", "published"), lang("uk", "e2", "published", { changed: true, outdated: true }), lang("de", "", "missing")],
    ...over,
  });
}

// Ctrl+S: saves now instead of waiting for the autosave delay.
function saveNow() {
  fireEvent.keyDown(document, { key: "s", code: "KeyS", ctrlKey: true });
}

beforeEach(() => localStorage.clear());
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("languages in the editor", () => {
  it("language chips show outdated", async () => {
    const api = signedIn({
      [`GET ${BASE}/e2`]: () => json(ukTranslation()),
      [`GET ${BASE}/e1`]: () => json(enSource()),
      [`POST ${BASE}/e2/up-to-date`]: () =>
        json(
          ukTranslation({
            outdated: false,
            sourceVersion: 2,
            version: "v6",
            languages: [lang("en", "e1", "published"), lang("uk", "e2", "published", { changed: true }), lang("de", "", "missing")],
          }),
        ),
    });
    renderApp("/c/pages/e2");
    const chips = await screen.findByRole("group", { name: "Translations" });
    // Outdated wins over Changed; the tooltip names when the source changed once the source is loaded.
    const uk = await within(chips).findByRole("button", { name: `uk · Outdated · source changed ${formatTime(new Date(SOURCE_AT))}` });
    expect(uk.getAttribute("aria-pressed")).toBe("true");
    // Default first, in the site's order.
    const names = within(chips)
      .getAllByRole("button")
      .map((b) => b.getAttribute("aria-label"));
    expect(names).toEqual(["en · Published", uk.getAttribute("aria-label"), "de · Missing"]);

    expect(await screen.findByText("uk is outdated")).toBeTruthy();
    // The header shows both: Changed (status) and Outdated.
    expect(screen.getByText("Changed")).toBeTruthy();
    expect(screen.getByText("Outdated")).toBeTruthy();
    expect(screen.getByText(`en changed after uk was updated from v1 (v1 → v2, last change ${formatDateTime(SOURCE_AT)}). The live uk page still shows the old text.`)).toBeTruthy();

    await userEvent.click(screen.getByRole("button", { name: "Mark as up to date" }));
    // The source version reviewed goes along: the one the banner shows.
    await waitFor(() => expect(api.bodies[`POST ${BASE}/e2/up-to-date`]).toEqual([{ version: "v5", sourceVersion: 2 }]));
    expect(await screen.findByText("uk is marked up to date with en v2.")).toBeTruthy();
    expect(screen.queryByText("uk is outdated")).toBeNull();
    expect(screen.queryByText("Outdated")).toBeNull();
    expect(within(chips).getByRole("button", { name: "uk · Changed" })).toBeTruthy();
  });

  it("mark as up to date refused when the source went live again", async () => {
    let sourceReads = 0;
    signedIn({
      [`GET ${BASE}/e2`]: () => json(ukTranslation()),
      [`GET ${BASE}/e1`]: () => {
        sourceReads++;
        return json(sourceReads === 1 ? enSource() : entryOf({ ...enSource(), publishedVersion: 3 }));
      },
      [`POST ${BASE}/e2/up-to-date`]: () => problem(409, "source_changed"),
    });
    renderApp("/c/pages/e2");
    await screen.findByText("uk is outdated");
    await userEvent.click(screen.getByRole("button", { name: "Mark as up to date" }));
    expect(await screen.findByText("en was published again since you reviewed it. Review the newer changes first.")).toBeTruthy();
    // The newer source version is read, and the translation stays outdated.
    expect(await screen.findByText(/\(v1 → v3,/)).toBeTruthy();
    expect(screen.getByText("uk is outdated")).toBeTruthy();
  });

  it("a single-language site shows no chips", async () => {
    signedIn({ [`GET ${BASE}/e1`]: () => json(entryOf({ id: "e1", languages: [lang("en", "e1", "draft")] })) });
    renderApp("/c/pages/e1");
    await screen.findByRole("textbox", { name: "Page title" });
    expect(screen.queryByRole("group", { name: "Translations" })).toBeNull();
  });

  it("add translation copy", async () => {
    const source = entryOf({
      id: "e1",
      status: "published",
      publishedVersion: 3,
      lastPublishedAt: SOURCE_AT,
      live: { slug: "about" },
      languages: [lang("en", "e1", "published"), lang("uk", "", "missing")],
    });
    const created = entryOf({ id: "e2", locale: "uk", sourceLocale: "en", sourceVersion: 3, languages: [lang("en", "e1", "published"), lang("uk", "e2", "draft")] });
    const api = signedIn({
      [`GET ${BASE}/e1`]: () => json(source),
      [`POST ${BASE}/e1/translations`]: () => json(created, 201),
      [`GET ${BASE}/e2`]: () => json(created),
    });
    renderApp("/c/pages/e1");
    const chips = await screen.findByRole("group", { name: "Translations" });
    await userEvent.click(within(chips).getByRole("button", { name: "uk · Missing" }));

    const dialog = screen.getByRole("dialog", { name: "Add uk to “About”" });
    expect(within(dialog).getByText("Creates a uk draft. Nothing goes live until you publish it.")).toBeTruthy();
    expect(within(dialog).getByRole("radio", { name: /Copy from/ }).getAttribute("aria-checked")).toBe("true");
    expect(within(dialog).getByText("en · v3 published")).toBeTruthy();
    expect(within(dialog).getByText("Every field and block is copied, with images and links.")).toBeTruthy();
    expect(within(dialog).getByRole("radio", { name: /Start empty/ })).toBeTruthy();
    await userEvent.click(within(dialog).getByRole("button", { name: "Create uk draft" }));

    await waitFor(() => expect(api.bodies[`POST ${BASE}/e1/translations`]).toEqual([{ locale: "uk", mode: "copy" }]));
    // The new draft opens.
    expect(await screen.findByRole("button", { name: "uk · Draft", pressed: true })).toBeTruthy();
  });

  it("add translation can start empty", async () => {
    const source = entryOf({ id: "e1", languages: [lang("en", "e1", "draft"), lang("uk", "", "missing")] });
    const api = signedIn({
      [`GET ${BASE}/e1`]: () => json(source),
      [`POST ${BASE}/e1/translations`]: () => json(entryOf({ id: "e2", locale: "uk" }), 201),
      [`GET ${BASE}/e2`]: () => json(entryOf({ id: "e2", locale: "uk" })),
    });
    renderApp("/c/pages/e1");
    await userEvent.click(await screen.findByRole("button", { name: "uk · Missing" }));
    const dialog = screen.getByRole("dialog", { name: "Add uk to “About”" });
    // A source never published is copied from its draft.
    expect(within(dialog).getByText("en · draft")).toBeTruthy();
    await userEvent.click(within(dialog).getByRole("radio", { name: /Start empty/ }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Create uk draft" }));
    await waitFor(() => expect(api.bodies[`POST ${BASE}/e1/translations`]).toEqual([{ locale: "uk", mode: "empty" }]));
  });

  it("refreshes the chips when the language was added elsewhere", async () => {
    let reads = 0;
    const before = [lang("en", "e1", "draft"), lang("uk", "", "missing")];
    const after = [lang("en", "e1", "draft"), lang("uk", "e2", "draft")];
    signedIn({
      [`GET ${BASE}/e1`]: () => json(entryOf({ id: "e1", languages: reads++ === 0 ? before : after })),
      [`POST ${BASE}/e1/translations`]: () => problem(422, "invalid", { errors: [{ location: "/locale", message: "the page is already in this language" }] }),
    });
    renderApp("/c/pages/e1");
    await userEvent.click(await screen.findByRole("button", { name: "uk · Missing" }));
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Create uk draft" }));
    expect(await screen.findByText("Couldn't add uk: the page is already in this language")).toBeTruthy();
    expect(await screen.findByRole("button", { name: "uk · Draft" })).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("review changes shows source diff", async () => {
    const rev = (id: number, n: number, title: string) => ({
      id,
      kind: "version",
      n,
      slug: "about",
      createdAt: n === 1 ? "2026-11-01T08:00:00Z" : SOURCE_AT,
      createdBy: 7,
      createdByName: "Alex Doe",
      note: "",
      fields: { title },
      blocks: [],
    });
    signedIn({
      [`GET ${BASE}/e2`]: () => json(ukTranslation()),
      [`GET ${BASE}/e1`]: () => json(enSource()),
      [`GET ${BASE}/e1/history`]: () => json([rev(12, 2, "About us"), rev(11, 1, "About")].map(({ fields: _f, blocks: _b, ...r }) => r)),
      [`GET ${BASE}/e1/revisions/11`]: () => json(rev(11, 1, "About")),
      [`GET ${BASE}/e1/revisions/12`]: () => json(rev(12, 2, "About us")),
    });
    renderApp("/c/pages/e2");
    await screen.findByText("uk is outdated");
    await userEvent.click(screen.getByRole("button", { name: "Review changes" }));

    const panel = await screen.findByRole("complementary", { name: "Changes in en" });
    expect(within(panel).getByText("v1 → v2")).toBeTruthy();
    const added = await within(panel).findByText((_, el) => el?.tagName === "INS" && el.textContent?.trim() === "us");
    expect(added).toBeTruthy();
    // The canvas stays beside it; closing brings the panel back.
    expect(screen.getByRole("textbox", { name: "Page title" })).toBeTruthy();
    await userEvent.click(within(panel).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("complementary", { name: "Changes in en" })).toBeNull();
    expect(screen.getByRole("complementary", { name: "Page details" })).toBeTruthy();
  });

  it("lists every language in the Translations section", async () => {
    signedIn({
      [`GET ${BASE}/e1`]: () => json(enSource()),
      [`GET ${BASE}/e2`]: () => json(ukTranslation()),
    });
    renderApp("/c/pages/e1");
    const head = await screen.findByRole("button", { name: /^Translations/ });
    expect(head.textContent).toContain("uk outdated");
    await userEvent.click(head);
    const rows = screen.getByRole("list", { name: "Translations" });
    const items = within(rows).getAllByRole("listitem");
    expect(items).toHaveLength(3);
    expect(within(items[0]!).getByText("Default · editing")).toBeTruthy();
    expect(await within(items[1]!).findByText(`Source changed · ${formatTime(new Date(SOURCE_AT))}`)).toBeTruthy();
    expect(within(items[1]!).getByText("Outdated")).toBeTruthy();
    expect(within(items[1]!).getByRole("button", { name: "Review changes" })).toBeTruthy();
    expect(within(items[2]!).getByText("Missing")).toBeTruthy();
    await userEvent.click(within(items[2]!).getByRole("button", { name: "Add" }));
    expect(screen.getByRole("dialog", { name: "Add de to “About”" })).toBeTruthy();
  });
});

describe("SEO panel", () => {
  it("seo panel counter and generated text", async () => {
    const long = "Words that run on ".repeat(10).trim(); // 179 characters
    const api = signedIn({
      [`GET ${BASE}/e1`]: () =>
        json(
          entryOf({
            id: "e1",
            fields: { title: "About", description: long },
            blocks: [{ id: "p0000001", type: "paragraph", data: { spans: [{ text: "Hello from the first paragraph." }] } }],
          }),
        ),
      [`PUT ${BASE}/e1`]: () => json(entryOf({ id: "e1", version: "v2" })),
    });
    renderApp("/c/pages/e1");
    const head = await screen.findByRole("button", { name: /^SEO/ });
    expect(head.textContent).toContain("1 issue");
    await userEvent.click(head);

    expect(screen.getByText("Google · site.test › about")).toBeTruthy();
    expect(screen.getByText("About — site.test")).toBeTruthy();
    expect(screen.getByText("Social card · site.test")).toBeTruthy();
    expect(screen.getByText(`▲ ${long.length} / 160`)).toBeTruthy();
    expect(screen.getByText(/Longer than Google shows/)).toBeTruthy();

    await userEvent.click(screen.getByRole("button", { name: "Shorten" }));
    const meta = screen.getByRole("textbox", { name: "Meta description" }) as HTMLTextAreaElement;
    expect(meta.value.length).toBeLessThanOrEqual(160);
    expect(screen.getByText(`${meta.value.length} / 160`)).toBeTruthy();

    // Empty: the text generated from the content stands in.
    await userEvent.clear(meta);
    expect(screen.getByText("generated from content")).toBeTruthy();
    expect(screen.getAllByText("Hello from the first paragraph.").length).toBeGreaterThan(1);

    const hide = screen.getByRole("switch", { name: "Hide from search engines" });
    expect(screen.getByText("Off")).toBeTruthy();
    await userEvent.click(hide);
    expect(screen.getByText("On")).toBeTruthy();
    saveNow();
    // The switch is a field of the draft: it goes out with the next save.
    const last = () => api.bodies[`PUT ${BASE}/e1`]?.at(-1) as { fields: Record<string, unknown> } | undefined;
    await waitFor(() => expect(last()?.fields["seo"]).toEqual({ noindex: true }));
    expect(last()?.fields["description"]).toBe("");
  });

  it("switching Hide on and off again leaves the page unchanged", async () => {
    signedIn({
      [`GET ${BASE}/e1`]: () => json(entryOf({ id: "e1", fields: { title: "About", description: "Short." }, status: "published", live: { slug: "about" }, publishedVersion: 1 })),
    });
    renderApp("/c/pages/e1");
    await userEvent.click(await screen.findByRole("button", { name: /^SEO/ }));
    const hide = screen.getByRole("switch", { name: "Hide from search engines" });
    await userEvent.click(hide);
    expect(screen.getByText("Changed")).toBeTruthy();
    await userEvent.click(hide);
    // No empty seo object is left behind to differ from the saved fields.
    expect(screen.queryByText("Changed")).toBeNull();
    expect(screen.getByText("Published")).toBeTruthy();
  });

  it("titles the home page by its SEO title, else the site name", async () => {
    const home = (fields: Record<string, unknown>) => entryOf({ id: "e1", slug: "home", title: "Home", fields: { title: "Home", description: "Short.", ...fields } });
    signedIn({
      [`GET ${BASE}/e1`]: () => json(home({})),
      [`GET ${BASE}/e2`]: () => json(home({ seo: { title: "Welcome" } })),
    });
    const { router } = renderApp("/c/pages/e1");
    await userEvent.click(await screen.findByRole("button", { name: /^SEO/ }));
    // No SEO title: the site name, in the result and on the social card (not the entry title "Home").
    const titles = () => [screen.getByText(/^Google · /).nextElementSibling?.textContent, screen.getByText(/^Social card · /).nextElementSibling?.textContent];
    expect(titles()).toEqual(["site.test", "site.test"]);

    await act(() => router.navigate("/c/pages/e2"));
    await userEvent.click(await screen.findByRole("button", { name: /^SEO/ }));
    // Its own title as it is: no pattern on the home page.
    await waitFor(() => expect(titles()).toEqual(["Welcome", "Welcome"]));
  });

  it("checklist Go to opens SEO and More on an seo field", async () => {
    signedIn({
      [`GET ${BASE}/e1`]: () =>
        json(entryOf({ id: "e1", fields: { title: "About", seo: { canonical: "http://x" } }, issues: [{ pointer: "/fields/seo/canonical", message: "Must start with https://" }] })),
    });
    renderApp("/c/pages/e1");
    // No description and an invalid field.
    expect((await screen.findByRole("button", { name: /^SEO/ })).textContent).toContain("2 issues");
    await userEvent.click(screen.getByRole("button", { name: /^Publish checklist/ }));
    await userEvent.click(within(screen.getByRole("list", { name: "Publish checklist" })).getByRole("button", { name: "Go to" }));
    const canonical = await screen.findByRole("textbox", { name: "Canonical URL" });
    await waitFor(() => expect(document.activeElement).toBe(canonical));
    expect(screen.getByRole("button", { name: "More: social text and image, canonical" }).getAttribute("aria-expanded")).toBe("true");
  });

  it("edits a project's summary as its meta description", async () => {
    // The collection is project-like: its description field is `summary`, and its schema forbids `description`.
    const base = manifestOf(1);
    const projects = { ...base.collections.pages, fields: projectFieldsSchema, descriptionField: "summary", fixedSlugs: [] };
    const api = signedIn(
      {
        [`GET ${BASE}/e1`]: () => json(entryOf({ id: "e1", slug: "nimbus", title: "Nimbus", fields: { title: "Nimbus", summary: "A coconut app." } })),
        [`PUT ${BASE}/e1`]: () => json(entryOf({ id: "e1", version: "v2" })),
      },
      { collections: { pages: projects } },
    );
    renderApp("/c/pages/e1");
    // The summary is filled, so there is no "no description" issue.
    const head = await screen.findByRole("button", { name: /^SEO/ });
    expect(head.textContent).not.toContain("issue");
    await userEvent.click(head);
    // The Google result shows the summary, not text generated from the blocks.
    expect(screen.getByText(/^Google · /).parentElement?.lastElementChild?.textContent).toBe("A coconut app.");
    const meta = screen.getByRole("textbox", { name: "Meta description" }) as HTMLTextAreaElement;
    expect(meta.value).toBe("A coconut app.");
    expect(meta.getAttribute("data-pointer")).toBe("/fields/summary");
    expect(screen.getByText("Google and link previews. Same text as the “Summary” field.")).toBeTruthy();

    await userEvent.type(meta, " Offline.");
    saveNow();
    const last = () => api.bodies[`PUT ${BASE}/e1`]?.at(-1) as { fields: Record<string, unknown> } | undefined;
    await waitFor(() => expect(last()?.fields["summary"]).toBe("A coconut app. Offline."));
    // Nothing the schema forbids goes into the draft.
    expect(last()?.fields).not.toHaveProperty("description");
  });

  it("shows no meta description and counts no issue when the type has no such field", async () => {
    const base = manifestOf(1);
    const { summary: _summary, ...props } = projectFieldsSchema["properties"] as Record<string, unknown>;
    const plain = { ...base.collections.pages, fields: { ...projectFieldsSchema, properties: props }, descriptionField: "summary", fixedSlugs: [] };
    signedIn({ [`GET ${BASE}/e1`]: () => json(entryOf({ id: "e1", slug: "nimbus", fields: { title: "Nimbus" } })) }, { collections: { pages: plain } });
    renderApp("/c/pages/e1");
    const head = await screen.findByRole("button", { name: /^SEO/ });
    expect(head.textContent).not.toContain("issue");
    await userEvent.click(head);
    expect(screen.getByRole("switch", { name: "Hide from search engines" })).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: "Meta description" })).toBeNull();
  });

  // One warning at pointer on the entry e1 with fields; the checklist open.
  async function withWarning(pointer: string, fields: Record<string, unknown>, collections?: Record<string, unknown>) {
    const api = signedIn({ [`GET ${BASE}/e1`]: () => json(entryOf({ id: "e1", fields, warnings: [{ pointer, message: "Look here" }] })) }, { permissions: ["pages.create", "media.upload"], ...(collections ? { collections } : {}) });
    renderApp("/c/pages/e1");
    await userEvent.click(await screen.findByRole("button", { name: /^Publish checklist/ }));
    const goTo = () => userEvent.click(within(screen.getByRole("list", { name: "Publish checklist" })).getByRole("button", { name: "Go to" }));
    return { api, goTo };
  }

  it("Go to opens More for the social image, each time", async () => {
    const { goTo } = await withWarning("/fields/seo/image/id", { title: "About", description: "Short." });
    const focused = () => (document.activeElement as HTMLElement | null)?.dataset["pointer"];
    await goTo();
    await waitFor(() => expect(focused()).toBe("/fields/seo/image/id"));
    const more = screen.getByRole("button", { name: "More: social text and image, canonical" });
    await userEvent.click(more);
    expect(more.getAttribute("aria-expanded")).toBe("false");
    await goTo();
    await waitFor(() => expect(focused()).toBe("/fields/seo/image/id"));
  });

  it("Go to reaches a summary", async () => {
    const projects = { ...manifestOf(1).collections.pages, fields: projectFieldsSchema, descriptionField: "summary", fixedSlugs: [] };
    const { goTo } = await withWarning("/fields/summary", { title: "Nimbus" }, { pages: projects });
    await goTo();
    await waitFor(() => expect((document.activeElement as HTMLElement | null)?.dataset["pointer"]).toBe("/fields/summary"));
  });

  it("SEO warnings leave Publish enabled", async () => {
    await withWarning("/fields/description", { title: "About" });
    expect((screen.getByRole("button", { name: "Publish" }) as HTMLButtonElement).disabled).toBe(false);
    expect(screen.getByText("Ready · 1 suggestion")).toBeTruthy();
  });

  it("keeps social text and canonical behind More", async () => {
    signedIn({ [`GET ${BASE}/e1`]: () => json(entryOf({ id: "e1", fields: { title: "About", description: "Short.", seo: { socialTitle: "Hi" } } })) });
    renderApp("/c/pages/e1");
    await userEvent.click(await screen.findByRole("button", { name: /^SEO/ }));
    expect(screen.queryByRole("textbox", { name: "Canonical URL" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "More: social text and image, canonical" }));
    expect((screen.getByRole("textbox", { name: "Social title" }) as HTMLInputElement).value).toBe("Hi");
    expect(screen.getByRole("textbox", { name: "Social description" })).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "Canonical URL" })).toBeTruthy();
    expect(document.querySelector('[data-pointer="/fields/seo/image/id"]')).not.toBeNull();
    expect(screen.getByText("Social image")).toBeTruthy();
  });
});

describe("Show in menu", () => {
  const item = (id: number, parent: number, label: string, doc = "") => ({
    id,
    parent,
    kind: "page",
    doc,
    type: "pages",
    labels: { en: label },
    title: label,
    url: "",
    href: "/",
    live: true,
    hidden: false,
    weight: 0,
  });

  it("show in menu respects depth", async () => {
    const api = signedIn(
      {
        [`GET ${BASE}/e1`]: () => json(entryOf({ id: "e1" })),
        [`GET ${BASE}/e1/menu`]: () => json({ inMenu: true, itemId: 4, slot: "header", parent: 0, label: "", weight: 0 }),
        // Projects › Nimbus › Notes is three levels; About (this page) has a child, so it fits only one level down.
        "GET /sites/1/menus/header": () =>
          json({
            slot: "header",
            label: "Header",
            declared: true,
            orphaned: [],
            items: [item(1, 0, "Projects"), item(2, 1, "Nimbus"), item(3, 2, "Notes"), item(4, 0, "About", "d1"), item(5, 4, "Team")],
          }),
        [`PUT ${BASE}/e1/menu`]: () => json({ inMenu: true, itemId: 4, slot: "header", parent: 1, label: "About me", weight: 5 }),
      },
      { permissions: ["pages.create", "menus.edit"], menuSlots: [{ slot: "header", label: "Header" }, { slot: "footer", label: "Footer" }] },
    );
    renderApp("/c/pages/e1");
    const head = await screen.findByRole("button", { name: /^Menu/ });
    await userEvent.click(head);
    const show = await screen.findByRole("switch", { name: "Show in menu" });
    expect(show.getAttribute("aria-checked")).toBe("true");
    expect((screen.getByRole("combobox", { name: "Menu" }) as HTMLSelectElement).value).toBe("header");

    const parent = screen.getByRole("combobox", { name: "Parent" }) as HTMLSelectElement;
    await waitFor(() => expect(within(parent).getAllByRole("option").length).toBe(2));
    const options = within(parent)
      .getAllByRole("option")
      .map((o) => o.textContent);
    expect(options).toEqual(["Top level", "Projects"]);

    await userEvent.selectOptions(parent, "1");
    await userEvent.type(screen.getByRole("textbox", { name: "Label" }), "About me");
    const weight = screen.getByRole("spinbutton", { name: "Weight" });
    await userEvent.clear(weight);
    await userEvent.type(weight, "5");
    expect(screen.getByText("Menus go live when you save — they have no drafts.")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    await waitFor(() => expect(api.bodies[`PUT ${BASE}/e1/menu`]).toEqual([{ slot: "header", parent: 1, label: "About me", weight: 5 }]));
  });

  it("refuses a weight that is not a whole number", async () => {
    const api = signedIn(
      {
        [`GET ${BASE}/e1`]: () => json(entryOf({ id: "e1" })),
        [`GET ${BASE}/e1/menu`]: () => json({ inMenu: true, itemId: 4, slot: "header", parent: 0, label: "", weight: 0 }),
        "GET /sites/1/menus/header": () => json({ slot: "header", label: "Header", declared: true, orphaned: [], items: [item(4, 0, "About", "d1")] }),
      },
      { permissions: ["pages.create", "menus.edit"], menuSlots: [{ slot: "header", label: "Header" }] },
    );
    renderApp("/c/pages/e1");
    await userEvent.click(await screen.findByRole("button", { name: /^Menu/ }));
    const weight = await screen.findByRole("spinbutton", { name: "Weight" });
    await userEvent.clear(weight);
    await userEvent.type(weight, "1.5");
    await userEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    expect(await screen.findByText("Use a whole number, like 10 or -5.")).toBeTruthy();
    expect(api.count(`PUT ${BASE}/e1/menu`)).toBe(0);
  });

  it("takes the page out of the menus", async () => {
    const api = signedIn(
      {
        [`GET ${BASE}/e1`]: () => json(entryOf({ id: "e1" })),
        [`GET ${BASE}/e1/menu`]: () => json({ inMenu: true, itemId: 4, slot: "header", parent: 0, label: "", weight: 0 }),
        "GET /sites/1/menus/header": () => json({ slot: "header", label: "Header", declared: true, orphaned: [], items: [item(4, 0, "About", "d1")] }),
        [`PUT ${BASE}/e1/menu`]: () => json({ inMenu: false, itemId: 0, slot: "", parent: 0, label: "", weight: 0 }),
      },
      { permissions: ["pages.create", "menus.edit"], menuSlots: [{ slot: "header", label: "Header" }] },
    );
    renderApp("/c/pages/e1");
    await userEvent.click(await screen.findByRole("button", { name: /^Menu/ }));
    await userEvent.click(await screen.findByRole("switch", { name: "Show in menu" }));
    await userEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    await waitFor(() => expect(api.bodies[`PUT ${BASE}/e1/menu`]).toEqual([{ slot: "" }]));
  });

  it("is not offered without the menus permission", async () => {
    signedIn({ [`GET ${BASE}/e1`]: () => json(entryOf({ id: "e1" })) }, { menuSlots: [{ slot: "header", label: "Header" }] });
    renderApp("/c/pages/e1");
    await screen.findByRole("button", { name: /^SEO/ });
    expect(screen.queryByRole("button", { name: /^Menu/ })).toBeNull();
  });
});

describe("pages list coverage", () => {
  it("shows one row per document with a dot per language", async () => {
    signedIn({
      [`GET ${BASE}`]: () =>
        json([
          entryOf({ id: "e1", slug: "about", title: "About", status: "published", languages: [lang("en", "e1", "published"), lang("uk", "e2", "published", { outdated: true })] }),
          entryOf({ id: "", docId: "d2", slug: "", title: "Contact", status: "missing", languages: [lang("en", "", "missing"), lang("uk", "e9", "draft")] }),
        ]),
    });
    renderApp("/c/pages");
    const table = await screen.findByRole("table", { name: "Pages" });
    await within(table).findByRole("link", { name: "About" });
    const rows = within(table).getAllByRole("row").slice(1);
    expect(within(rows[0]!).getByRole("button", { name: "en · Published" })).toBeTruthy();
    expect(within(rows[0]!).getByRole("button", { name: "uk · Outdated" })).toBeTruthy();
    // A document not in this language still has its row, opening a language it has.
    expect(within(rows[1]!).getByRole("link", { name: "Contact" }).getAttribute("href")).toBe("/c/pages/e9");
    expect(within(rows[1]!).getByRole("button", { name: "en · Missing" })).toBeTruthy();
    expect(within(rows[1]!).getByRole("button", { name: "uk · Draft" })).toBeTruthy();
    expect(screen.getByText("Outdated translation")).toBeTruthy();
  });
});

describe("publish or unpublish all languages from the row menu", () => {
  // One row: the document in en, with uk and a missing de.
  const row = (langs: ReturnType<typeof lang>[], over: Record<string, unknown> = {}) => entryOf({ id: "e1", slug: "about", title: "About", languages: langs, ...over });
  const en = (over: Record<string, unknown> = {}) => entryOf({ id: "e1", version: "v1", sourceLocale: "", ...over });
  const uk = (over: Record<string, unknown> = {}) => entryOf({ id: "e2", locale: "uk", version: "v7", sourceLocale: "en", ...over });
  const posts = (calls: string[]) => calls.filter((c) => c.startsWith("POST "));

  it("publish all publishes the source first, then the others in site order", async () => {
    // uk is first in site order here, to show the source goes before it.
    const api = signedIn({
      [`GET ${BASE}`]: () => json([row([lang("uk", "e2", "draft"), lang("en", "e1", "draft"), lang("de", "", "missing")])]),
      [`GET ${BASE}/e1`]: () => json(en()),
      [`GET ${BASE}/e2`]: () => json(uk()),
      [`POST ${BASE}/e1/publish`]: () => json(en({ status: "published" })),
      [`POST ${BASE}/e2/publish`]: () => json(uk({ status: "published" })),
    });
    renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Actions for About" }));
    await user.click(screen.getByRole("menuitem", { name: "Publish all languages" }));
    expect(await screen.findByText("Published en, uk")).toBeTruthy();
    expect(posts(api.calls)).toEqual([`POST ${BASE}/e1/publish`, `POST ${BASE}/e2/publish`]);
    // Each language goes with its own fresh version.
    expect(api.bodies[`POST ${BASE}/e1/publish`]).toEqual([{ version: "v1" }]);
    expect(api.bodies[`POST ${BASE}/e2/publish`]).toEqual([{ version: "v7" }]);
  });

  it("publish all goes on after a failure", async () => {
    const api = signedIn({
      [`GET ${BASE}`]: () => json([row([lang("en", "e1", "draft"), lang("uk", "e2", "draft")])]),
      [`GET ${BASE}/e1`]: () => json(en()),
      [`GET ${BASE}/e2`]: () => json(uk()),
      [`POST ${BASE}/e1/publish`]: () => problem(400, "validation", { detail: "Title is required" }),
      [`POST ${BASE}/e2/publish`]: () => json(uk({ status: "published" })),
    });
    renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Actions for About" }));
    await user.click(screen.getByRole("menuitem", { name: "Publish all languages" }));
    expect(await screen.findByText("Published uk; not published: en (Title is required)")).toBeTruthy();
    expect(posts(api.calls)).toEqual([`POST ${BASE}/e1/publish`, `POST ${BASE}/e2/publish`]);
  });

  it("publish all with every language failing shows only the failures", async () => {
    signedIn({
      [`GET ${BASE}`]: () => json([row([lang("en", "e1", "draft"), lang("uk", "e2", "draft")])]),
      [`GET ${BASE}/e1`]: () => json(en()),
      [`GET ${BASE}/e2`]: () => json(uk()),
      [`POST ${BASE}/e1/publish`]: () => problem(400, "validation", { detail: "Title is required" }),
      [`POST ${BASE}/e2/publish`]: () => problem(500, "internal"),
    });
    renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Actions for About" }));
    await user.click(screen.getByRole("menuitem", { name: "Publish all languages" }));
    expect(await screen.findByText("Not published: en (Title is required), uk (That did not work. Check your connection and try again.)")).toBeTruthy();
  });

  it("publish all skips languages with nothing to publish", async () => {
    const load = vi.fn(async (id: string) => (id === "e1" ? (en() as never) : (uk({ status: "published" }) as never)));
    const publish = vi.fn(async (id: string) => (id === "e1" ? (en({ status: "published" }) as never) : (uk() as never)));
    const e = row([lang("en", "e1", "draft"), lang("uk", "e2", "published"), lang("de", "", "missing")]) as never;
    const outcomes = await publishAll(e, load, publish);
    expect(publish.mock.calls.map((c) => c[0])).toEqual(["e1"]);
    expect(outcomes).toEqual([{ locale: "en", ok: true }]);
  });

  it("unpublish all unpublishes translations first, then the source", async () => {
    const api = signedIn({
      [`GET ${BASE}`]: () => json([row([lang("en", "e1", "published"), lang("uk", "e2", "published")], { status: "published" })]),
      [`GET ${BASE}/e1`]: () => json(en({ status: "published" })),
      [`GET ${BASE}/e2`]: () => json(uk({ status: "published" })),
      [`POST ${BASE}/e1/unpublish`]: () => json(en()),
      [`POST ${BASE}/e2/unpublish`]: () => json(uk()),
    });
    renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Actions for About" }));
    await user.click(screen.getByRole("menuitem", { name: "Unpublish all languages" }));
    expect(await screen.findByText("Unpublished uk, en")).toBeTruthy();
    expect(posts(api.calls)).toEqual([`POST ${BASE}/e2/unpublish`, `POST ${BASE}/e1/unpublish`]);
  });

  it("menu items", async () => {
    const rows = [
      row([lang("en", "e1", "draft"), lang("uk", "e2", "draft")], { id: "a", title: "Drafts" }),
      row([lang("en", "e3", "published"), lang("uk", "e4", "published")], { id: "b", title: "Live", status: "published" }),
      row([lang("en", "e5", "published"), lang("uk", "e6", "draft")], { id: "c", title: "Mixed", status: "published" }),
      row([lang("en", "e7", "published"), lang("uk", "", "missing")], { id: "d", title: "Half", status: "published" }),
      row([lang("en", "e8", "draft")], { id: "f", title: "Single" }),
    ];
    signedIn({ [`GET ${BASE}`]: () => json(rows) });
    renderApp("/c/pages");
    const user = userEvent.setup();
    const names = async (row: string) => {
      await user.click(await screen.findByRole("button", { name: `Actions for ${row}` }));
      const items = screen.getAllByRole("menuitem").map((i) => i.textContent);
      await user.keyboard("{Escape}");
      return items;
    };
    const drafts = await names("Drafts");
    expect(drafts).toContain("Publish all languages");
    expect(drafts).not.toContain("Unpublish all languages");
    const live = await names("Live");
    expect(live).toContain("Unpublish all languages");
    expect(live).not.toContain("Publish all languages");
    // en live and uk a draft: only one language is live, so there is nothing to unpublish "all" of.
    const mixed = await names("Mixed");
    expect(mixed).toContain("Publish all languages");
    expect(mixed).not.toContain("Unpublish all languages");
    // One existing language only (de-style missing one does not count): neither.
    for (const name of ["Half", "Single"]) {
      const items = await names(name);
      expect(items).not.toContain("Publish all languages");
      expect(items).not.toContain("Unpublish all languages");
    }
  });

  it("unpublish all keeps the source live when a translation failed", async () => {
    const api = signedIn({
      [`GET ${BASE}`]: () => json([row([lang("en", "e1", "published"), lang("uk", "e2", "published")], { status: "published" })]),
      [`GET ${BASE}/e1`]: () => json(en({ status: "published" })),
      [`GET ${BASE}/e2`]: () => json(uk({ status: "published" })),
      [`POST ${BASE}/e2/unpublish`]: () => problem(409, "version_conflict", { detail: "Changed by someone else" }),
      [`POST ${BASE}/e1/unpublish`]: () => json(en()),
    });
    renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Actions for About" }));
    await user.click(screen.getByRole("menuitem", { name: "Unpublish all languages" }));
    expect(await screen.findByText("Not unpublished: uk (Changed by someone else); en kept live")).toBeTruthy();
    expect(posts(api.calls)).toEqual([`POST ${BASE}/e2/unpublish`]);
  });

  it("menu items need the publish permission", async () => {
    signedIn({
      "GET /sites/1/manifest": () => json(manifestOf(1, false, { publish: false })),
      [`GET ${BASE}`]: () => json([row([lang("en", "e1", "draft"), lang("uk", "e2", "draft")])]),
    });
    renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Actions for About" }));
    expect(screen.queryByRole("menuitem", { name: "Publish all languages" })).toBeNull();
    expect(screen.queryByRole("menuitem", { name: "Unpublish all languages" })).toBeNull();
  });

  it("can-publish rules", () => {
    expect(canPublishAll(row([lang("en", "e1", "draft"), lang("uk", "e2", "published", { changed: true })]) as never)).toBe(true);
    expect(canPublishAll(row([lang("en", "e1", "draft"), lang("uk", "e2", "published")]) as never)).toBe(true);
    expect(canPublishAll(row([lang("en", "e1", "published"), lang("uk", "e2", "published")]) as never)).toBe(false);
    expect(canPublishAll(row([lang("en", "e1", "draft"), lang("uk", "", "missing")]) as never)).toBe(false);
    expect(canUnpublishAll(row([lang("en", "e1", "published"), lang("uk", "e2", "published")]) as never)).toBe(true);
    expect(canUnpublishAll(row([lang("en", "e1", "published"), lang("uk", "e2", "draft")]) as never)).toBe(false);
    expect(canUnpublishAll(row([lang("en", "e1", "draft"), lang("uk", "e2", "published")]) as never)).toBe(false);
    expect(canUnpublishAll(row([lang("en", "e1", "draft"), lang("uk", "e2", "draft")]) as never)).toBe(false);
    expect(canUnpublishAll(row([lang("en", "e1", "published"), lang("uk", "", "missing")]) as never)).toBe(false);
  });
});

describe("read-only outside the member's languages", () => {
  const scoped = (locales: string[]) => {
    const m = manifestOf(1);
    return { site: { ...m.site, editLocales: locales } };
  };

  it("makes the uk editor read-only for a member limited to en, and sends no PUT", async () => {
    const api = signedIn(
      {
        [`GET ${BASE}/e2`]: () => json(ukTranslation()),
        [`PUT ${BASE}/e2`]: () => json(ukTranslation({ version: "v6" })),
      },
      scoped(["en"]),
    );
    renderApp("/c/pages/e2");
    const title = await screen.findByRole("textbox", { name: "Page title" });
    expect(title.matches(":disabled")).toBe(true);
    expect(screen.getByText("You can read this language but not change it.")).toBeTruthy();
    expect(screen.queryByText("You can only view this page.")).toBeNull();
    // Even a forced change and a save shortcut reach no server.
    fireEvent.change(title, { target: { value: "Інше" } });
    saveNow();
    await new Promise((r) => setTimeout(r, 50));
    expect(api.count(`PUT ${BASE}/e2`)).toBe(0);
  });

  it("locks the chips of the languages outside the scope", async () => {
    signedIn({ [`GET ${BASE}/e1`]: () => json(enSource([lang("en", "e1", "published"), lang("uk", "e2", "published"), lang("de", "", "missing")])) }, scoped(["en"]));
    renderApp("/c/pages/e1");
    const chips = await screen.findByRole("group", { name: "Translations" });
    const buttons = within(chips).getAllByRole("button");
    const byCode = (code: string) => buttons.find((b) => b.textContent === code)!;
    expect(byCode("uk").getAttribute("aria-label")).toMatch(/can’t change/);
    expect(byCode("uk").querySelector("svg.lucide-lock")).toBeTruthy();
    expect(byCode("en").getAttribute("aria-label")).not.toMatch(/can’t change/);
    expect(byCode("en").querySelector("svg.lucide-lock")).toBeNull();
  });

  it("keeps an unlimited member's editor editable", async () => {
    signedIn({ [`GET ${BASE}/e2`]: () => json(ukTranslation()) }, scoped([]));
    renderApp("/c/pages/e2");
    const title = await screen.findByRole("textbox", { name: "Page title" });
    expect(title.matches(":disabled")).toBe(false);
    expect(screen.queryByText("You can read this language but not change it.")).toBeNull();
  });

  it("keeps the editor editable in a language inside the scope", async () => {
    signedIn({ [`GET ${BASE}/e2`]: () => json(ukTranslation()) }, scoped(["uk"]));
    renderApp("/c/pages/e2");
    const title = await screen.findByRole("textbox", { name: "Page title" });
    expect(title.matches(":disabled")).toBe(false);
  });
});
