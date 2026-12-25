import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { manifestOf, meOf } from "../test/fixtures";
import { json, mockApi, noContent, problem } from "../test/mockApi";
import { setPhone } from "../test/phone";
import { renderApp } from "../test/renderApp";

type Routes = Parameters<typeof mockApi>[0];

const permissions = [
  { id: "users.manage", label: "Manage people on the site", group: "People" },
  { id: "pages.edit", label: "Edit pages", group: "Pages" },
];

const roles = [
  { id: 2, key: "editor", name: "Editor", permissions: ["pages.edit"], users: 0 },
  { id: 4, key: "author", name: "Author", permissions: ["pages.edit"], users: 1 },
];

// The site: uk is the default language, en a translation (the blog site's shape).
const siteLocales = [
  { code: "uk", default: true, documents: 4, hidden: false },
  { code: "en", default: false, documents: 3, hidden: false },
  { code: "de", default: false, documents: 0, hidden: false },
];

const people = [
  { id: 9, email: "sam@example.com", name: "Sam Rivera", roleId: 2, roleName: "Editor", isOwner: false, disabled: false, lastActiveAt: null, locales: [] },
  { id: 11, email: "kate@example.com", name: "Kate Morgan", roleId: 4, roleName: "Author", isOwner: false, disabled: false, lastActiveAt: null, locales: ["en"] },
];

function signedIn(extra: Routes) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json({ ...manifestOf(1, true), permissions: ["users.manage", "pages.edit"] }),
    "GET /sites/1/people": () => json(people),
    "GET /sites/1/locales": () => json(siteLocales),
    "GET /roles": () => json(roles),
    "GET /permissions": () => json(permissions),
    ...extra,
  });
}

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

async function openInvite() {
  await screen.findByRole("table", { name: "People" });
  fireEvent.click(screen.getByRole("button", { name: "Invite person" }));
  const dialog = await screen.findByRole("dialog", { name: "Invite person" });
  await waitFor(() => expect(within(dialog).getByRole("option", { name: "Editor" })).toBeTruthy());
  await within(dialog).findByRole("button", { name: "en" });
  return dialog;
}

function chip(scope: HTMLElement, code: string) {
  return within(scope).getByRole("button", { name: code });
}

async function openDrawer(name: string) {
  fireEvent.click(await screen.findByRole("button", { name }));
  const drawer = await screen.findByRole("dialog", { name });
  await within(drawer).findByRole("button", { name: "en" });
  return drawer;
}

describe("people languages", () => {
  it("shows the codes next to the role of a limited person", async () => {
    signedIn({});
    renderApp("/settings/people");
    const table = await screen.findByRole("table", { name: "People" });
    expect(await within(table).findByText("Author · en")).toBeTruthy();
    expect(within(table).getByText("Editor")).toBeTruthy();
  });

  it("an invite posts the chosen languages", async () => {
    const api = signedIn({ "POST /sites/1/people": () => json({ inviteUrl: "https://admin.example.com/invite?token=abc" }) });
    renderApp("/settings/people");
    const dialog = await openInvite();
    fireEvent.change(within(dialog).getByLabelText(/^Email/), { target: { value: "kate@studio.test" } });
    fireEvent.change(within(dialog).getByLabelText(/^Role/), { target: { value: "2" } });
    fireEvent.click(chip(dialog, "en"));
    expect(chip(dialog, "en").getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(within(dialog).getByRole("button", { name: "Create invite link" }));
    await within(dialog).findByLabelText("Invite link");
    expect(api.bodies["POST /sites/1/people"]).toEqual([{ email: "kate@studio.test", roleId: 2, locales: ["en"] }]);
  });

  it("an invite with no language chosen means all languages", async () => {
    const api = signedIn({ "POST /sites/1/people": () => json({ inviteUrl: "https://admin.example.com/invite?token=abc" }) });
    renderApp("/settings/people");
    const dialog = await openInvite();
    expect(within(dialog).getByText("All languages")).toBeTruthy();
    fireEvent.change(within(dialog).getByLabelText(/^Email/), { target: { value: "kate@studio.test" } });
    fireEvent.change(within(dialog).getByLabelText(/^Role/), { target: { value: "2" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create invite link" }));
    await within(dialog).findByLabelText("Invite link");
    expect(api.bodies["POST /sites/1/people"]).toEqual([{ email: "kate@studio.test", roleId: 2, locales: [] }]);
  });

  it("choosing a role preselects no language and adds no access summary", async () => {
    signedIn({});
    renderApp("/settings/people");
    const dialog = await openInvite();
    fireEvent.change(within(dialog).getByLabelText(/^Role/), { target: { value: "4" } });
    for (const code of ["uk", "en", "de"]) expect(chip(dialog, code).getAttribute("aria-pressed")).toBe("false");
    expect(within(dialog).getByText("All languages")).toBeTruthy();
    expect(within(dialog).queryByText(/They will be able to/)).toBeNull();
    // A limit without the default language still notes that the default stays read-only.
    fireEvent.click(chip(dialog, "en"));
    expect(within(dialog).getByText("uk stays read-only: the source is visible but can’t be changed.")).toBeTruthy();
  });

  it("an invite shows the server's reason when the languages are beyond the manager's own", async () => {
    signedIn({ "POST /sites/1/people": () => problem(403, "locale_scope", { detail: "You can only give the languages you can edit." }) });
    renderApp("/settings/people");
    const dialog = await openInvite();
    fireEvent.change(within(dialog).getByLabelText(/^Email/), { target: { value: "kate@studio.test" } });
    fireEvent.change(within(dialog).getByLabelText(/^Role/), { target: { value: "2" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create invite link" }));
    const alert = await within(dialog).findByRole("alert");
    expect(alert.textContent).toContain("You can only give the languages you can edit.");
  });

  it("the drawer saves the role and the languages together", async () => {
    const api = signedIn({ "PUT /sites/1/people/9": () => noContent() });
    renderApp("/settings/people");
    const drawer = await openDrawer("Sam Rivera");
    fireEvent.change(within(drawer).getByLabelText("Role on this site"), { target: { value: "4" } });
    expect(chip(drawer, "en").getAttribute("aria-pressed")).toBe("false");
    fireEvent.click(chip(drawer, "en"));
    fireEvent.click(within(drawer).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.bodies["PUT /sites/1/people/9"]).toEqual([{ roleId: 4, locales: ["en"] }]));
  });

  it("the drawer lifts a limit with an empty list", async () => {
    const api = signedIn({ "PUT /sites/1/people/11": () => noContent() });
    renderApp("/settings/people");
    const drawer = await openDrawer("Kate Morgan");
    expect(chip(drawer, "en").getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(chip(drawer, "en"));
    expect(within(drawer).getByText("All languages")).toBeTruthy();
    fireEvent.click(within(drawer).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.bodies["PUT /sites/1/people/11"]).toEqual([{ roleId: 4, locales: [] }]));
  });

  it("the drawer keeps Save off until the role or the languages change", async () => {
    signedIn({});
    renderApp("/settings/people");
    const drawer = await openDrawer("Sam Rivera");
    expect((within(drawer).getByRole("button", { name: "Save" }) as HTMLButtonElement).disabled).toBe(true);
  });
});

describe("invite page", () => {
  it("shows the languages the invite is limited to", async () => {
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: false }),
      "GET /auth/invite": () => json({ email: "kate@studio.test", siteName: "site.test", roleName: "Editor", locales: ["en"] }),
    });
    renderApp("/invite?token=inv1");
    expect(await screen.findByText("Languages: en")).toBeTruthy();
  });

  it("shows no languages line for an unlimited invite", async () => {
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: false }),
      "GET /auth/invite": () => json({ email: "kate@studio.test", siteName: "site.test", roleName: "Editor", locales: [] }),
    });
    renderApp("/invite?token=inv1");
    await screen.findByText("You were invited as Editor.");
    expect(screen.queryByText(/^Languages:/)).toBeNull();
  });
});

describe("people on a phone", () => {
  it("a tap on a row opens the person", async () => {
    setPhone(true);
    signedIn({});
    renderApp("/settings/people");
    const row = await within(await screen.findByRole("list", { name: "People" })).findByRole("button", { name: /Sam Rivera.*Active.*Editor/ });
    fireEvent.click(row);
    expect(await screen.findByRole("dialog", { name: "Sam Rivera" })).toBeTruthy();
  });
});
