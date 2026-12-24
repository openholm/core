import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { manifestOf, meOf, sectionIn } from "../test/fixtures";
import { json, mockApi, noContent, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";
import { SaveBar } from "./SaveBar";

type Routes = Parameters<typeof mockApi>[0];

const saveNote = "Save makes changes live — settings have no drafts.";

const general = {
  id: "general",
  label: "General",
  scope: "site",
  schema: {
    type: "object",
    title: "General",
    description: saveNote,
    properties: {
      name: { type: "string", title: "Site name", description: "Shown in the switcher, in browser tabs and wherever the theme uses it.", minLength: 1 },
      tagline: {
        type: "object",
        title: "Tagline · per language",
        description: "Visitors see the tagline in their language. An empty one falls back to the default language.",
        "x-openholm-locales": true,
        additionalProperties: { type: "string", maxLength: 200 },
      },
    },
  },
  value: { name: "site.test", tagline: { en: "Notes" } },
};

const analytics = {
  id: "analytics",
  label: "Analytics",
  scope: "site",
  schema: { type: "object", title: "Analytics", description: saveNote, properties: { snippet: { type: "string", title: "Analytics snippet", maxLength: 20000 } } },
  value: { snippet: "" },
};

const locales = [
  { code: "en", default: true, hidden: false, documents: 4 },
  { code: "uk", default: false, hidden: false, documents: 2 },
];

const confirmCopy =
  "Every page gets a new address. Old addresses are forwarded to the new ones, but search engines take time to catch up. Redirects you set in SEO → Redirects and links typed by hand in pages and menus are not changed.";

const withHidden = [...locales, { code: "de", default: false, hidden: true, documents: 1 }];

// The manifest the server builds for a person who may edit the given settings groups.
function manifestWith(groups: { id: string; label: string }[], extra: { id: string; label: string; route: string }[] = []) {
  const m = manifestOf(1, true);
  const settings = sectionIn(m, "site.general");
  settings.items = [
    ...groups.map((g) => ({ id: `site.${g.id}`, label: g.label, route: `/settings/site/${g.id}` })),
    { id: "languages", label: "Languages", route: "/settings/languages" },
    { id: "redirects", label: "Redirects", route: "/settings/redirects" },
    ...extra,
    ...settings.items,
  ];
  return m;
}

function signedIn(extra: Routes, opts: { owner?: boolean; groups?: { id: string; label: string }[] } = {}) {
  const groups = opts.groups ?? [general];
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json({ ...meOf(), isOwner: opts.owner ?? false }),
    "GET /sites/1/manifest": () => json(manifestWith(groups)),
    "GET /sites/1/settings": () => json(groups),
    "GET /sites/1/locales": () => json(locales),
    ...extra,
  });
}

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("site settings", () => {
  it("settings group saves and shows 422", async () => {
    let attempt = 0;
    const api = signedIn({
      "PUT /sites/1/settings/general": async (req) => {
        attempt++;
        if (attempt === 1) return problem(422, "invalid_settings", { errors: [{ location: "/name", message: "name is required" }] });
        return json({ ...general, value: await req.json() });
      },
    });
    renderApp("/settings/site/general");
    expect(await screen.findByRole("heading", { level: 1, name: "General" })).toBeTruthy();
    expect(screen.getByText("Settings · site.test")).toBeTruthy();
    const name = (await screen.findByLabelText(/^Site name/)) as HTMLInputElement;
    expect(name.value).toBe("site.test");
    // One row per site language.
    expect((screen.getByLabelText("Tagline · en") as HTMLInputElement).value).toBe("Notes");
    expect(screen.queryByRole("button", { name: "Save — goes live" })).toBeNull();

    fireEvent.change(name, { target: { value: " " } });
    fireEvent.change(screen.getByLabelText("Tagline · uk"), { target: { value: "Нотатки" } });
    expect(await screen.findByText("2 changes")).toBeTruthy();
    expect(screen.getByText(/goes live on site\.test when you save/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Save — goes live" }));

    expect(await screen.findByText("1 problem")).toBeTruthy();
    expect(screen.getByText("Site name needs fixing. Nothing was saved; the website still shows the old settings.")).toBeTruthy();
    expect(name.getAttribute("aria-invalid")).toBe("true");
    expect(screen.getByText("name is required")).toBeTruthy();

    fireEvent.change(name, { target: { value: "Alex" } });
    fireEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Save — goes live" })).toBeNull());
    expect(api.bodies["PUT /sites/1/settings/general"]?.[1]).toEqual({ name: "Alex", tagline: { en: "Notes", uk: "Нотатки" } });
  });

  it("an installation group speaks for the whole admin, not the open site", async () => {
    const branding = {
      id: "branding",
      label: "Branding",
      scope: "installation",
      schema: { type: "object", title: "Branding", properties: { name: { type: "string", title: "Product name", maxLength: 40 } } },
      value: { name: "" },
    };
    signedIn({ "PUT /sites/1/settings/branding": async (req) => json({ ...branding, value: await req.json() }) }, { groups: [branding] });
    renderApp("/settings/site/branding");
    expect(await screen.findByRole("heading", { level: 1, name: "Branding" })).toBeTruthy();
    expect(screen.getByText("Settings · Workspace")).toBeTruthy();
    expect(screen.queryByText("Settings · site.test")).toBeNull();
    fireEvent.change(await screen.findByLabelText(/^Product name/), { target: { value: "Acme" } });
    expect(await screen.findByText(/applies to the whole admin when you save/)).toBeTruthy();
    expect(screen.queryByText(/goes live on site\.test/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    expect(await screen.findByText("Saved. Reload to see it.")).toBeTruthy();
    expect(screen.queryByText(/live on site\.test/)).toBeNull();
  });

  it("editing a refused field clears its error and recounts the problems", async () => {
    signedIn({
      "PUT /sites/1/settings/general": () =>
        problem(422, "invalid_settings", { errors: [{ location: "/name", message: "name is required" }, { location: "/tagline/uk", message: "too long" }] }),
    });
    renderApp("/settings/site/general");
    const name = (await screen.findByLabelText(/^Site name/)) as HTMLInputElement;
    fireEvent.change(name, { target: { value: " " } });
    fireEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    expect(await screen.findByText("2 problems")).toBeTruthy();
    fireEvent.change(name, { target: { value: "Alex" } });
    expect(screen.queryByText("name is required")).toBeNull();
    expect(name.getAttribute("aria-invalid")).toBeNull();
    expect(screen.getByText("1 problem")).toBeTruthy();
    expect(screen.getByText(/^Tagline · per language needs fixing/)).toBeTruthy();
  });

  it("keeps the form still while saving", async () => {
    let answer: (r: Response) => void = () => {};
    signedIn({ "PUT /sites/1/settings/general": () => new Promise<Response>((r) => (answer = r)) });
    renderApp("/settings/site/general");
    const name = (await screen.findByLabelText(/^Site name/)) as HTMLInputElement;
    fireEvent.change(name, { target: { value: "Alex" } });
    fireEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    await waitFor(() => expect(name.closest("fieldset")?.disabled).toBe(true));
    answer(json({ ...general, value: { name: "Alex", tagline: { en: "Notes" } } }));
    await waitFor(() => expect(name.closest("fieldset")?.disabled).toBe(false));
  });

  it("hidden languages get no tagline row and keep their value", async () => {
    const api = signedIn({
      "GET /sites/1/locales": () => json(withHidden),
      "GET /sites/1/settings": () => json([{ ...general, value: { name: "site.test", tagline: { en: "Notes", de: "Notizen" } } }]),
      "PUT /sites/1/settings/general": async (req) => json({ ...general, value: await req.json() }),
    });
    renderApp("/settings/site/general");
    fireEvent.change(await screen.findByLabelText("Tagline · uk"), { target: { value: "Нотатки" } });
    expect(screen.queryByLabelText("Tagline · de")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    await waitFor(() => expect(api.count("PUT /sites/1/settings/general")).toBe(1));
    expect(api.bodies["PUT /sites/1/settings/general"]?.[0]).toEqual({ name: "site.test", tagline: { en: "Notes", de: "Notizen", uk: "Нотатки" } });
  });

  it("discard puts the saved values back", async () => {
    signedIn({});
    renderApp("/settings/site/general");
    const name = (await screen.findByLabelText(/^Site name/)) as HTMLInputElement;
    fireEvent.change(name, { target: { value: "Other" } });
    fireEvent.click(await screen.findByRole("button", { name: "Discard" }));
    expect(name.value).toBe("site.test");
    expect(screen.queryByText("1 change")).toBeNull();
  });

  it("a failed save keeps the changes", async () => {
    signedIn({ "PUT /sites/1/settings/general": () => problem(500, "internal") });
    renderApp("/settings/site/general");
    fireEvent.change(await screen.findByLabelText(/^Site name/), { target: { value: "Other" } });
    fireEvent.click(await screen.findByRole("button", { name: "Save — goes live" }));
    expect(await screen.findByText("Not saved")).toBeTruthy();
    expect(screen.getByText(/Your change is kept here; the website still shows the old settings\./)).toBeTruthy();
    expect(screen.getByRole("button", { name: "Try again" })).toBeTruthy();
  });

  it("analytics group hidden for non-owners", async () => {
    // The server leaves the owner-only group out of the manifest and of the settings list.
    signedIn({});
    renderApp("/settings/site/general");
    await screen.findByRole("heading", { level: 1, name: "General" });
    const nav = screen.getByRole("navigation", { name: "Settings" });
    expect(within(nav).getByRole("link", { name: "General" })).toBeTruthy();
    expect(within(nav).queryByRole("link", { name: "Analytics" })).toBeNull();
    vi.unstubAllGlobals();

    signedIn({});
    renderApp("/settings/site/analytics");
    expect(await screen.findByText("Page not found")).toBeTruthy();
  });

  it("the owner edits Analytics", async () => {
    signedIn({}, { owner: true, groups: [general, analytics] });
    renderApp("/settings/site/analytics");
    expect(await screen.findByRole("heading", { level: 1, name: "Analytics" })).toBeTruthy();
    expect(await screen.findByLabelText(/^Analytics snippet/)).toBeTruthy();
  });

  it("/settings/site opens the first group", async () => {
    signedIn({});
    renderApp("/settings/site");
    expect(await screen.findByRole("heading", { level: 1, name: "General" })).toBeTruthy();
  });
});

describe("languages", () => {
  it("lists the languages and adds one", async () => {
    const api = signedIn({
      "POST /sites/1/locales": async (req) => {
        const { code } = (await req.json()) as { code: string };
        if (code === "about") return problem(422, "invalid_locale", { errors: [{ location: "/code", message: "not a language code (two or three lower-case letters)" }] });
        return json([...locales, { code, default: false, hidden: false, documents: 0 }], 201);
      },
    });
    renderApp("/settings/languages");
    const table = await screen.findByRole("table", { name: "Languages" });
    await within(table).findByText("uk");
    expect(screen.getByText("2 languages · en is the default")).toBeTruthy();
    expect(within(table).getByText("Default")).toBeTruthy();
    expect(within(table).getAllByText("Shown")).toHaveLength(2);

    fireEvent.click(screen.getByRole("button", { name: "Add a language" }));
    const dialog = await screen.findByRole("dialog", { name: "Add a language to site.test" });
    const field = within(dialog).getByLabelText(/^Language/);
    fireEvent.change(field, { target: { value: "about" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add about" }));
    expect(await within(dialog).findByText("not a language code (two or three lower-case letters)")).toBeTruthy();
    expect(field.getAttribute("aria-invalid")).toBe("true");

    fireEvent.change(field, { target: { value: "de" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add de" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(api.bodies["POST /sites/1/locales"]?.[1]).toEqual({ code: "de" });
  });

  it("hides a language after asking", async () => {
    const api = signedIn({
      "PUT /sites/1/locales/uk": () => json([locales[0], { ...locales[1], hidden: true }]),
    });
    renderApp("/settings/languages");
    const table = await screen.findByRole("table", { name: "Languages" });
    await within(table).findByText("uk");
    fireEvent.click(within(table).getByRole("button", { name: "Actions for uk" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Hide…" }));
    const dialog = await screen.findByRole("dialog", { name: "Hide uk?" });
    expect(within(dialog).getByText("Nothing is deleted. Showing it again brings everything back.")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Hide uk" }));
    await within(table).findByText("Hidden");
    expect(api.bodies["PUT /sites/1/locales/uk"]).toEqual([{ hidden: true }]);
  });

  it("shows the language-in-addresses mode and changes it after the confirm", async () => {
    const api = signedIn({
      "PUT /sites/1/url-mode": () => json({ id: 1, name: "site.test", host: "site.test", defaultLocale: "en", theme: "default", urlMode: "prefixed", locales: [], lastPublishedAt: null }),
    });
    renderApp("/settings/languages");
    const mode = (await screen.findByLabelText(/^Language in addresses/)) as HTMLSelectElement;
    expect(mode.value).toBe("unprefixed");
    expect(screen.getByText("/about, /uk/about")).toBeTruthy();

    // Cancel sends nothing and keeps the mode.
    fireEvent.change(mode, { target: { value: "prefixed" } });
    let dialog = await screen.findByRole("dialog", { name: "Change language in addresses?" });
    expect(within(dialog).getByText(confirmCopy)).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(api.count("PUT /sites/1/url-mode")).toBe(0);
    expect(mode.value).toBe("unprefixed");

    // Confirm sends the PUT and shows the new mode.
    fireEvent.change(mode, { target: { value: "prefixed" } });
    dialog = await screen.findByRole("dialog", { name: "Change language in addresses?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Change addresses" }));
    await waitFor(() => expect(mode.value).toBe("prefixed"));
    expect(api.bodies["PUT /sites/1/url-mode"]).toEqual([{ urlMode: "prefixed" }]);
    expect(screen.getByText("/en/about, /uk/about")).toBeTruthy();
  });

  it("shows the error when the mode is refused", async () => {
    signedIn({ "PUT /sites/1/url-mode": () => problem(403, "forbidden") });
    renderApp("/settings/languages");
    const mode = (await screen.findByLabelText(/^Language in addresses/)) as HTMLSelectElement;
    fireEvent.change(mode, { target: { value: "prefixed" } });
    const dialog = await screen.findByRole("dialog", { name: "Change language in addresses?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Change addresses" }));
    expect(await screen.findByText("The addresses were not changed.", { exact: false })).toBeTruthy();
    expect(mode.value).toBe("unprefixed");
  });

  it("says what one language means", async () => {
    signedIn({ "GET /sites/1/locales": () => json([locales[0]]) });
    renderApp("/settings/languages");
    expect(await screen.findByText("One language.")).toBeTruthy();
  });
});

describe("redirects", () => {
  const list = [{ id: 3, from: "/old", to: "/new", createdBy: 7, createdByName: "Alex Doe", createdAt: "2026-11-02T11:30:00Z" }];

  it("redirect loop error shown at the field", async () => {
    const api = signedIn({
      "GET /sites/1/redirects": () => json(list),
      "POST /sites/1/redirects": () => problem(422, "invalid_redirect", { errors: [{ location: "/to", message: "Loop: /a redirects back to /b" }] }),
    });
    renderApp("/settings/redirects");
    await screen.findByText("/old");
    expect(screen.getByText("A changed page address redirects automatically — those aren’t listed here.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "New redirect" }));
    const dialog = await screen.findByRole("dialog", { name: "New redirect" });
    fireEvent.change(within(dialog).getByLabelText(/^Old address/), { target: { value: "/b" } });
    const to = within(dialog).getByLabelText(/^New address/);
    fireEvent.change(to, { target: { value: "/a" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add redirect" }));
    expect(await within(dialog).findByText("Loop: /a redirects back to /b")).toBeTruthy();
    expect(to.getAttribute("aria-invalid")).toBe("true");
    expect(within(dialog).getByLabelText(/^Old address/).getAttribute("aria-invalid")).toBeNull();
    expect(api.bodies["POST /sites/1/redirects"]).toEqual([{ from: "/b", to: "/a" }]);
  });

  it("a refusal without a field shows in the dialog", async () => {
    signedIn({
      "GET /sites/1/redirects": () => json(list),
      "POST /sites/1/redirects": () => problem(422, "invalid_redirect", { errors: [{ location: "/body", message: "Something is off with this redirect" }] }),
    });
    renderApp("/settings/redirects");
    await screen.findByText("/old");
    fireEvent.click(screen.getByRole("button", { name: "New redirect" }));
    const dialog = await screen.findByRole("dialog", { name: "New redirect" });
    fireEvent.change(within(dialog).getByLabelText(/^Old address/), { target: { value: "/x" } });
    fireEvent.change(within(dialog).getByLabelText(/^New address/), { target: { value: "/y" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add redirect" }));
    expect(await within(dialog).findByText("Something is off with this redirect")).toBeTruthy();
  });

  it("filters, edits and deletes", async () => {
    const more = [...list, { id: 4, from: "/blog/x", to: "https://example.com/x", createdBy: null, createdByName: "", createdAt: "2026-11-03T08:00:00Z" }];
    const api = signedIn({
      "GET /sites/1/redirects": () => json(more),
      "PUT /sites/1/redirects/3": async (req) => json({ ...list[0], ...((await req.json()) as object) }),
      "DELETE /sites/1/redirects/4": () => noContent(),
    });
    renderApp("/settings/redirects");
    await screen.findByText("/blog/x");
    fireEvent.change(screen.getByLabelText("Search"), { target: { value: "blog" } });
    expect(screen.queryByText("/old")).toBeNull();
    fireEvent.change(screen.getByLabelText("Search"), { target: { value: "" } });

    fireEvent.click(screen.getByRole("button", { name: "Actions for /old" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Edit…" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit redirect" });
    fireEvent.change(within(dialog).getByLabelText(/^New address/), { target: { value: "/newer" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(api.bodies["PUT /sites/1/redirects/3"]).toEqual([{ from: "/old", to: "/newer" }]);

    fireEvent.click(screen.getByRole("button", { name: "Actions for /blog/x" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Delete…" }));
    const confirm = await screen.findByRole("dialog", { name: "Delete the redirect from /blog/x?" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Delete redirect" }));
    await waitFor(() => expect(api.count("DELETE /sites/1/redirects/4")).toBe(1));
  });
});

describe("save bar", () => {
  it("reads out a change of state, not every new count", () => {
    const bar = (changes: number, state: Parameters<typeof SaveBar>[0]["state"]) => (
      <SaveBar what="settings" changes={changes} host="site.test" state={state} online onDiscard={() => {}} onSave={() => {}} />
    );
    const { rerender } = render(bar(1, { kind: "idle" }));
    const status = screen.getByRole("status");
    expect(status.textContent).toBe("Unsaved changes");
    rerender(bar(2, { kind: "idle" }));
    expect(screen.getByText("2 changes")).toBeTruthy();
    expect(status.textContent).toBe("Unsaved changes");
    rerender(bar(2, { kind: "failed" }));
    expect(status.textContent).toBe("Not saved. The server didn’t answer.");
  });
});
