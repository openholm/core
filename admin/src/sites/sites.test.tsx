import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { formatDateTime } from "../content/format";
import { manifestOf, meOf, sectionIn, siteA } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

type Routes = Parameters<typeof mockApi>[0];

const listed = {
  id: 1,
  name: "site.test",
  host: "site.test",
  defaultLocale: "en",
  theme: "default",
  locales: [
    { code: "en", hidden: false },
    { code: "uk", hidden: false },
  ],
  lastPublishedAt: "2026-11-02T11:20:00.000000000Z",
};

const created = { id: 3, name: "Atelier Nord", host: "atelier-nord.localhost", roleName: "Owner" };

function manifestWithSites(siteId = 1) {
  const m = manifestOf(siteId, true);
  sectionIn(m, "workspace").items.unshift({ id: "sites", label: "Sites", route: "/settings/sites" });
  return m;
}

function signedIn(extra: Routes, owner = true) {
  let sites = [siteA];
  const api = mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json({ ...meOf(sites), isOwner: owner }),
    "GET /sites/1/manifest": () => json(manifestWithSites(1)),
    "GET /sites/3/manifest": () => json({ ...manifestWithSites(3), site: { id: 3, name: "Atelier Nord", hosts: [created.host], defaultLocale: "en" } }),
    "GET /sites/3/collections/pages/entries": () => json([]),
    "GET /sites": () => json([listed]),
    "GET /themes": () => json([{ id: "default", name: "Default" }]),
    "POST /sites": () => {
      sites = [siteA, created];
      return json({ ...listed, ...created, locales: [{ code: "en", hidden: false }], lastPublishedAt: null }, 201);
    },
    ...extra,
  });
  return api;
}

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("sites", () => {
  it("lists the sites with address, languages and last publish", async () => {
    signedIn({});
    renderApp("/settings/sites");
    expect(await screen.findByText("1 site you can open")).toBeTruthy();
    const table = await screen.findByRole("table", { name: "Sites" });
    await within(table).findByText("site.test", { selector: "[data-host]" });
    expect(within(table).getByText("uk")).toBeTruthy();
    expect(within(table).getByText(formatDateTime(listed.lastPublishedAt))).toBeTruthy();
    expect(screen.getByRole("button", { name: "New site" })).toBeTruthy();
  });

  it("a row opens the site's home when its settings are not the person's", async () => {
    signedIn({ "GET /sites/1/collections/pages/entries": () => json([]) }, false);
    const { router } = renderApp("/settings/sites");
    fireEvent.click(await screen.findByRole("button", { name: "Open the settings of site.test" }));
    // The site's first screen, its Pages, instead of a dead end.
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));
    expect(await screen.findByRole("heading", { name: "Pages" })).toBeTruthy();
  });

  it("tells a non-owner who sets sites up", async () => {
    signedIn({}, false);
    renderApp("/settings/sites");
    expect(await screen.findByText("Setting up, disabling and deleting sites is for the owner.")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "New site" })).toBeNull();
  });

  it("new site posts and opens it with a full load", async () => {
    const api = signedIn({});
    const assign = vi.fn();
    vi.stubGlobal("location", { ...window.location, assign });
    renderApp("/settings/sites/new");
    const name = await screen.findByLabelText(/^Site name/);
    fireEvent.change(name, { target: { value: "Atelier Nord" } });
    // The address follows the name until it is edited.
    expect((screen.getByLabelText(/^Address/) as HTMLInputElement).value).toBe("atelier-nord.localhost");
    await waitFor(() => expect((screen.getByLabelText(/^Theme/) as HTMLSelectElement).value).toBe("default"));
    fireEvent.click(screen.getByRole("button", { name: "Create Atelier Nord" }));

    // A fresh page, so the admin's frame-src lists the new site for its preview; it opens on that site.
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/?site=3"));
    expect(api.bodies["POST /sites"]).toEqual([{ name: "Atelier Nord", host: "atelier-nord.localhost", defaultLocale: "en", theme: "default", urlMode: "unprefixed" }]);
  });

  it("new site: the language-in-addresses choice defaults to the other languages only", async () => {
    const api = signedIn({});
    vi.stubGlobal("location", { ...window.location, assign: vi.fn() });
    renderApp("/settings/sites/new");
    const mode = (await screen.findByLabelText(/^Language in addresses/)) as HTMLSelectElement;
    expect(mode.value).toBe("unprefixed");
    expect(within(mode).getByRole("option", { name: "Only for other languages" })).toBeTruthy();
    expect(within(mode).getByRole("option", { name: "For every language" })).toBeTruthy();
    expect(screen.getByText("/about, /uk/about")).toBeTruthy();

    fireEvent.change(screen.getByLabelText(/^Site name/), { target: { value: "Atelier Nord" } });
    await waitFor(() => expect((screen.getByLabelText(/^Theme/) as HTMLSelectElement).value).toBe("default"));
    fireEvent.click(screen.getByRole("button", { name: "Create Atelier Nord" }));
    await waitFor(() => expect(api.bodies["POST /sites"]).toHaveLength(1));
    expect(api.bodies["POST /sites"]![0]).toMatchObject({ urlMode: "unprefixed" });
  });

  it("new site: picking every language sends urlMode prefixed", async () => {
    const api = signedIn({});
    vi.stubGlobal("location", { ...window.location, assign: vi.fn() });
    renderApp("/settings/sites/new");
    const mode = await screen.findByLabelText(/^Language in addresses/);
    fireEvent.change(mode, { target: { value: "prefixed" } });
    expect(screen.getByText("/en/about, /uk/about")).toBeTruthy();
    fireEvent.change(screen.getByLabelText(/^Site name/), { target: { value: "Atelier Nord" } });
    await waitFor(() => expect((screen.getByLabelText(/^Theme/) as HTMLSelectElement).value).toBe("default"));
    fireEvent.click(screen.getByRole("button", { name: "Create Atelier Nord" }));
    await waitFor(() => expect(api.bodies["POST /sites"]).toHaveLength(1));
    expect(api.bodies["POST /sites"]![0]).toEqual({ name: "Atelier Nord", host: "atelier-nord.localhost", defaultLocale: "en", theme: "default", urlMode: "prefixed" });
  });

  it("the address of a Ukrainian name is spelled in Latin, as the server spells it", async () => {
    signedIn({});
    renderApp("/settings/sites/new");
    fireEvent.change(await screen.findByLabelText(/^Site name/), { target: { value: "Майстерня Півночі" } });
    expect((screen.getByLabelText(/^Address/) as HTMLInputElement).value).toBe("maisternia-pivnochi.localhost");
  });

  it("says so when the themes cannot be loaded", async () => {
    signedIn({ "GET /themes": () => problem(500, "internal") });
    renderApp("/settings/sites/new");
    expect(await screen.findByText(/^Couldn't load the themes/, undefined, { timeout: 5000 })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Try again" })).toBeTruthy();
  });

  it("shows a taken address at the field", async () => {
    signedIn({
      "POST /sites": () => problem(422, "invalid_site", { errors: [{ location: "/host", message: "This address is taken. Pick another." }] }),
    });
    renderApp("/settings/sites/new");
    fireEvent.change(await screen.findByLabelText(/^Site name/), { target: { value: "Blog" } });
    const host = screen.getByLabelText(/^Address/);
    fireEvent.change(host, { target: { value: "site.test" } });
    await waitFor(() => expect((screen.getByLabelText(/^Theme/) as HTMLSelectElement).value).toBe("default"));
    fireEvent.click(screen.getByRole("button", { name: "Create Blog" }));
    expect(await screen.findByText("This address is taken. Pick another.")).toBeTruthy();
    expect(host.getAttribute("aria-invalid")).toBe("true");
  });
});
