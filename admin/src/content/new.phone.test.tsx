import type { Editor } from "@tiptap/core";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { entryOf, manifestOf, meOf } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { setPhone } from "../test/phone";
import { renderApp } from "../test/renderApp";

const LIST = "GET /sites/1/collections/pages/entries";
const POST = "POST /sites/1/collections/pages/entries";
type Manifest = ReturnType<typeof manifestOf>;
type Body = { slug: string; fields: Record<string, unknown>; blocks: { id: string; type: string; data: unknown }[] };

const starters = [
  { id: "landing", label: "Landing page", blocks: [{ id: "same000001", type: "hero", data: {} }, { type: "paragraph", data: { spans: [{ text: "Hi" }] } }] },
  { id: "contacts", label: "Contacts", blocks: [{ type: "heading", data: { level: 2, spans: [{ text: "Contacts" }] } }] },
];
const withStarters = (m: Manifest) => {
  Object.assign(m.collections.pages, { starters });
  return m;
};
function serve(change: (m: Manifest) => unknown = (m) => m, extra: Parameters<typeof mockApi>[0] = {}) {
  let made: Record<string, unknown> = {};
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(change(manifestOf(1))),
    [LIST]: () => json([entryOf()]),
    [POST]: async (req) => {
      made = (await req.clone().json()) as Record<string, unknown>;
      return json(entryOf({ ...made, id: "e9" }), 201);
    },
    "GET /sites/1/collections/pages/entries/e9": () => json(entryOf({ ...made, id: "e9" })),
    ...extra,
  });
}

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  setPhone(true);
});
afterEach(() => vi.unstubAllGlobals());

const user = userEvent.setup();
const newScreen = () => screen.findByRole("dialog", { name: "New page" });
const title = (el: HTMLElement) => within(el).getByRole("textbox", { name: "Page title" }) as HTMLInputElement;
const url = (el: HTMLElement) => within(el).getByRole("textbox", { name: "URL" }) as HTMLInputElement;
const create = (el: HTMLElement) => user.click(within(el).getByRole("button", { name: "Create" }));
const sent = (api: ReturnType<typeof serve>) => (api.bodies[POST] ?? []).at(-1) as unknown as Body;

describe("a new document on a phone", () => {
  it("New in the list opens the screen; the URL follows the title until it is typed by hand", async () => {
    serve();
    renderApp("/c/pages");
    await user.click(await screen.findByRole("button", { name: "New page" }));
    const el = await newScreen();
    await user.type(title(el), "About us");
    expect(url(el).value).toBe("about-us");
    await user.clear(url(el));
    await user.type(url(el), "team");
    await user.type(title(el), " now");
    expect(url(el).value).toBe("team");
    // No starters in the theme: nothing to start from.
    expect(within(el).queryByRole("radio")).toBeNull();
  });

  it("Create saves the draft with the starter's blocks and opens it; Back leads to the list", async () => {
    const api = serve(withStarters);
    const { router } = renderApp("/c/pages");
    await user.click(await screen.findByRole("button", { name: "New page" }));
    const el = await newScreen();
    expect(within(el).getAllByRole("radio").map((r) => r.parentElement!.textContent)).toEqual(["Empty page", "Landing page", "Contacts"]);
    expect((within(el).getByRole("radio", { name: "Empty page" }) as HTMLInputElement).checked).toBe(true);
    await user.type(title(el), "Offer");
    await user.click(within(el).getByRole("radio", { name: "Landing page" }));
    // The hero has no title yet: the checklist asks for it before publishing, not Create.
    await create(el);
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e9"));
    expect(api.count(POST)).toBe(1);
    expect(sent(api)).toMatchObject({ slug: "offer", fields: { title: "Offer" } });
    expect(sent(api).blocks.map((b) => b.type)).toEqual(["hero", "paragraph"]);
    expect(sent(api).blocks[0]!.id).toMatch(/^[a-z0-9]{6,32}$/);
    expect(sent(api).blocks[0]!.id).not.toBe("same000001");
    expect(await screen.findByRole("button", { name: "Blocks" })).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    await act(() => router.navigate(-1));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));
  });

  it("an empty required field of the document does not stop Create", async () => {
    const api = serve((m) => {
      const f = m.collections.pages.fields as { required?: string[]; properties: Record<string, unknown> };
      m.collections.pages.fields = { ...f, required: [...(f.required ?? []), "kind"], properties: { ...f.properties, kind: { type: "string", title: "Kind", minLength: 1 } } } as never;
      return m;
    });
    renderApp("/c/pages/new");
    const el = await newScreen();
    await user.type(title(el), "Offer");
    await create(el);
    await waitFor(() => expect(api.count(POST)).toBe(1));
  });

  it("an empty title or a bad URL is told at its field and nothing is sent", async () => {
    const api = serve();
    renderApp("/c/pages/new");
    const el = await newScreen();
    await create(el);
    expect(title(el).getAttribute("aria-invalid")).toBe("true");
    expect(document.activeElement).toBe(title(el));
    await user.type(title(el), "Offer");
    expect(title(el).getAttribute("aria-invalid")).toBeNull();
    await user.clear(url(el));
    await user.type(url(el), "No spaces");
    await create(el);
    expect(url(el).getAttribute("aria-invalid")).toBe("true");
    expect(api.count(POST)).toBe(0);
  });

  it("a taken URL is told at the URL; the title and the starter stay, and another URL goes through", async () => {
    let refuse = true;
    const api = serve(withStarters, {
      [POST]: () => (refuse ? problem(422, "validation", { errors: [{ location: "/slug", message: "taken" }] }) : json(entryOf({ id: "e9" }), 201)),
    });
    renderApp("/c/pages/new");
    const el = await newScreen();
    await user.type(title(el), "About");
    await user.click(within(el).getByRole("radio", { name: "Contacts" }));
    await create(el);
    await waitFor(() => expect(url(el).getAttribute("aria-invalid")).toBe("true"));
    expect(within(el).getByText("taken")).toBeTruthy();
    expect(title(el).value).toBe("About");
    expect((within(el).getByRole("radio", { name: "Contacts" }) as HTMLInputElement).checked).toBe(true);
    refuse = false;
    await user.type(url(el), "-2");
    await create(el);
    await waitFor(() => expect(api.count(POST)).toBe(2));
    expect(sent(api).slug).toBe("about-2");
    expect(sent(api).blocks.map((b) => b.type)).toEqual(["heading"]);
  });

  it("a refusal that belongs to neither field stands above the form", async () => {
    serve(undefined, { [POST]: () => problem(422, "validation", { errors: [{ location: "/fields/kind", message: "Pick a kind first" }] }) });
    renderApp("/c/pages/new");
    const el = await newScreen();
    await user.type(title(el), "About");
    await create(el);
    expect((await within(el).findByRole("alert")).textContent).toContain("Pick a kind first");
  });

  it("no failed save is told when a field is to blame, now or after it was filled in", async () => {
    serve();
    renderApp("/c/pages/new");
    const el = await newScreen();
    await create(el);
    expect(title(el).getAttribute("aria-invalid")).toBe("true");
    expect(within(el).queryByText(/Couldn't save/)).toBeNull();
    await user.type(title(el), "Offer");
    expect(within(el).queryByText(/Couldn't save/)).toBeNull();
  });

  it("a save the server failed is told, with Retry", async () => {
    let fail = true;
    const api = serve(undefined, { [POST]: () => (fail ? problem(500, "internal") : json(entryOf({ id: "e9" }), 201)) });
    renderApp("/c/pages/new");
    const el = await newScreen();
    await user.type(title(el), "Offer");
    await create(el);
    const retry = await within(el).findByRole("button", { name: /Retry/ });
    fail = false;
    await user.click(retry);
    await waitFor(() => expect(api.count(POST)).toBe(2));
  });

  it("the starter cannot be changed while the document is being created", async () => {
    let answer = () => {};
    serve(withStarters, {
      [POST]: async () => {
        await new Promise<void>((r) => (answer = r));
        return json(entryOf({ id: "e9" }), 201);
      },
    });
    renderApp("/c/pages/new");
    const el = await newScreen();
    await user.type(title(el), "Offer");
    await create(el);
    await waitFor(() => expect((within(el).getByRole("radio", { name: "Contacts" }) as HTMLInputElement).matches(":disabled")).toBe(true));
    act(() => answer());
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("two quick taps on Create send one request", async () => {
    const api = serve();
    const { router } = renderApp("/c/pages/new");
    const el = await newScreen();
    await user.type(title(el), "Offer");
    const button = within(el).getByRole("button", { name: "Create" });
    act(() => {
      button.click();
      button.click();
    });
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e9"));
    expect(api.count(POST)).toBe(1);
  });

  it("Back with a title typed asks first; without one it leaves", async () => {
    serve();
    const { router } = renderApp("/c/pages/new");
    const el = await newScreen();
    await user.type(title(el), "Offer");
    await user.click(within(el).getByRole("button", { name: "Back" }));
    expect(await screen.findByRole("button", { name: "Leave" })).toBeTruthy();
    expect(router.state.location.pathname).toBe("/c/pages/new");
    await user.click(screen.getByRole("button", { name: "Leave" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));
  });

  it("turned to a desktop width and back, the title and URL stay; text typed there is sent and no starter offered", async () => {
    const api = serve(withStarters);
    renderApp("/c/pages/new");
    await user.type(title(await newScreen()), "Offer");
    setPhone(false);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect((screen.getByRole("textbox", { name: "Page title" }) as HTMLTextAreaElement).value).toBe("Offer");
    const canvas = screen.getByRole("textbox", { name: "Page content" }) as HTMLElement & { editor: Editor };
    act(() => void canvas.editor.commands.insertContent("Typed wide"));
    setPhone(true);
    const el = await newScreen();
    expect(title(el).value).toBe("Offer");
    expect(url(el).value).toBe("offer");
    expect(within(el).queryByRole("radio")).toBeNull();
    await create(el);
    await waitFor(() => expect(JSON.stringify(sent(api)?.blocks)).toContain("Typed wide"));
  });

  it("says that the document starts in the default language when another one is picked", async () => {
    localStorage.setItem("openholm.lang.1", "uk");
    serve(undefined, { "GET /sites": () => json([{ id: 1, name: "site.test", host: "site.test", defaultLocale: "en", locales: [{ code: "en", hidden: false }, { code: "uk", hidden: false }] }]) });
    renderApp("/c/pages/new");
    expect(await within(await newScreen()).findByText(/starts in en/)).toBeTruthy();
  });

  it("the desktop's first Save still asks for every required field", async () => {
    setPhone(false);
    const api = serve((m) => {
      const f = m.collections.pages.fields as { required?: string[]; properties: Record<string, unknown> };
      m.collections.pages.fields = { ...f, required: [...(f.required ?? []), "kind"], properties: { ...f.properties, kind: { type: "string", title: "Kind", minLength: 1 } } } as never;
      return m;
    });
    renderApp("/c/pages/new");
    await user.type(await screen.findByRole("textbox", { name: "Page title" }), "Offer");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(document.querySelector('[aria-invalid="true"]')).toBeTruthy());
    expect(api.count(POST)).toBe(0);
  });
});
