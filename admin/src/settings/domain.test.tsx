import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { manifestOf, meOf, sectionIn } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

type Host = { host: string; primary: boolean };

// An owner whose manifest lists the Domain item, over a server that keeps the hosts in memory.
function signedIn(start: Host[]) {
  let hosts = start;
  const list = (status = 200) => json({ hosts }, status);
  const m = manifestOf(1, true);
  sectionIn(m, "site.general").items.unshift({ id: "domain", label: "Domain", route: "/settings/domain" });
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json({ ...meOf(), isOwner: true }),
    "GET /sites/1/manifest": () => json(m),
    "GET /sites/1/hosts": () => list(),
    "POST /sites/1/hosts": async (req) => {
      const { host } = (await req.json()) as { host: string };
      if (host.includes("admin")) return problem(422, "host_admin", { errors: [{ location: "/host", message: "server words" }] });
      hosts = [...hosts, { host: host.trim().toLowerCase(), primary: false }];
      return list(201);
    },
    "PUT /sites/1/hosts/primary": async (req) => {
      const { host } = (await req.json()) as { host: string };
      hosts = hosts.map((h) => ({ ...h, primary: h.host === host })).sort((a, b) => Number(b.primary) - Number(a.primary));
      return list();
    },
    "DELETE /sites/1/hosts/demo.site.test": () => {
      hosts = hosts.filter((h) => h.host !== "demo.site.test");
      return list();
    },
  });
}

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("domain", () => {
  it("add, make primary and remove a host", async () => {
    const api = signedIn([{ host: "demo.site.test", primary: true }]);
    renderApp("/settings/domain");
    expect(await screen.findByRole("heading", { level: 1, name: "Domain" })).toBeTruthy();
    const list = await screen.findByRole("list", { name: "Addresses" });
    const first = await within(list).findByText("demo.site.test");
    expect(within(first.closest("li")!).getByText("Primary")).toBeTruthy();
    // The primary host has no actions.
    expect(within(list).queryByRole("button", { name: "Actions for demo.site.test" })).toBeNull();

    // A refusal is said at the field; nothing is added.
    const field = screen.getByLabelText(/^New address/);
    fireEvent.change(field, { target: { value: "admin.site.test" } });
    fireEvent.click(screen.getByRole("button", { name: "Add address" }));
    // Said in the admin's words, by the refusal's code.
    expect(await screen.findByText("This is the address of the admin. Use another one.")).toBeTruthy();
    expect(field.getAttribute("aria-invalid")).toBe("true");

    fireEvent.change(field, { target: { value: "site.test" } });
    expect(field.getAttribute("aria-invalid")).not.toBe("true");
    fireEvent.click(screen.getByRole("button", { name: "Add address" }));
    await within(list).findByText("site.test");
    expect(api.bodies["POST /sites/1/hosts"]).toEqual([{ host: "admin.site.test" }, { host: "site.test" }]);
    await waitFor(() => expect((field as HTMLInputElement).value).toBe(""));

    // Make primary: asked first, then the mark moves.
    fireEvent.click(within(list).getByRole("button", { name: "Actions for site.test" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Make primary…" }));
    let dialog = await screen.findByRole("dialog", { name: "Make site.test primary?" });
    expect(within(dialog).getByText("Links, search results and the sitemap will use site.test; the other addresses will send visitors to it.")).toBeTruthy();
    // Visible outside: Enter must not confirm, so focus starts on Cancel; the button stays primary.
    await waitFor(() => expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Cancel" })));
    expect(api.count("PUT /sites/1/hosts/primary")).toBe(0);
    const meCalls = api.count("GET /me");
    fireEvent.click(within(dialog).getByRole("button", { name: "Make primary" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    // The session holds the sites' primary hosts (switcher, "goes live on", previews): it is read again.
    await waitFor(() => expect(api.count("GET /me")).toBeGreaterThan(meCalls));
    expect(api.bodies["PUT /sites/1/hosts/primary"]).toEqual([{ host: "site.test" }]);
    await waitFor(() => expect(within(within(list).getByText("site.test").closest("li")!).queryByText("Primary")).toBeTruthy());
    expect(within(within(list).getByText("demo.site.test").closest("li")!).queryByText("Primary")).toBeNull();

    // Remove: asked first with what visitors get, then the row goes.
    fireEvent.click(within(list).getByRole("button", { name: "Actions for demo.site.test" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Remove…" }));
    dialog = await screen.findByRole("dialog", { name: "Remove demo.site.test?" });
    expect(within(dialog).getByText("Visitors on this address will get an error")).toBeTruthy();
    await waitFor(() => expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Cancel" })));
    expect(api.count("DELETE /sites/1/hosts/demo.site.test")).toBe(0);
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(within(list).queryByText("demo.site.test")).toBeNull());
    expect(api.count("DELETE /sites/1/hosts/demo.site.test")).toBe(1);
  });

  it("a refused remove says why in the admin's words", async () => {
    const m = manifestOf(1, true);
    sectionIn(m, "site.general").items.unshift({ id: "domain", label: "Domain", route: "/settings/domain" });
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json({ ...meOf(), isOwner: true }),
      "GET /sites/1/manifest": () => json(m),
      "GET /sites/1/hosts": () => json({ hosts: [{ host: "a.example", primary: true }, { host: "b.example", primary: false }] }),
      "DELETE /sites/1/hosts/b.example": () => problem(409, "host_primary", { detail: "server words" }),
    });
    renderApp("/settings/domain");
    const list = await screen.findByRole("list", { name: "Addresses" });
    fireEvent.click(await within(list).findByRole("button", { name: "Actions for b.example" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Remove…" }));
    const dialog = await screen.findByRole("dialog", { name: "Remove b.example?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove" }));
    expect(await screen.findByText("This is the primary address. Make another address primary first.")).toBeTruthy();
  });

  it("is not found without the Domain item", async () => {
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(manifestOf(1, true)),
    });
    renderApp("/settings/domain");
    await screen.findByText("Page not found");
  });
});
