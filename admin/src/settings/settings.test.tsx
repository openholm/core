import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { formatDateTime } from "../content/format";
import { manifestOf, meOf } from "../test/fixtures";
import { json, mockApi, noContent, problem } from "../test/mockApi";
import { App } from "../app/App";
import { createQueryClient } from "../app/queryClient";
import { renderApp, renderTree } from "../test/renderApp";

type Routes = Parameters<typeof mockApi>[0];

const permissions = [
  { id: "users.manage", label: "Manage people on the site", group: "People" },
  { id: "pages.create", label: "Create pages", group: "Pages" },
  { id: "pages.publish", label: "Publish pages", group: "Pages" },
];

const roles = [
  { id: 1, key: "admin", name: "Admin", permissions: ["users.manage", "pages.create", "pages.publish"], users: 2 },
  { id: 2, key: "editor", name: "Editor", permissions: ["pages.create"], users: 0 },
  { id: 3, name: "Reviewer", permissions: [], users: 0 },
];

const people = [
  { id: 7, email: "alex@site.test", name: "Alex Doe", roleId: 1, roleName: "Admin", isOwner: false, disabled: false, lastActiveAt: "2026-11-02T11:30:00Z" },
  { id: 9, email: "sam@example.com", name: "Sam Rivera", roleId: 2, roleName: "Editor", isOwner: false, disabled: false, lastActiveAt: null },
];

function signedIn(extra: Routes, owner = false) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json({ ...meOf(), isOwner: owner }),
    "GET /sites/1/manifest": () =>
      json({ ...manifestOf(1, true), permissions: ["users.manage", "pages.create", "pages.publish"] }),
    "GET /sites/1/people": () => json(people),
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
  return dialog;
}

function fillInvite(dialog: HTMLElement, email: string, roleId: string) {
  fireEvent.change(within(dialog).getByLabelText(/^Email/), { target: { value: email } });
  fireEvent.change(within(dialog).getByLabelText(/^Role/), { target: { value: roleId } });
  fireEvent.click(within(dialog).getByRole("button", { name: "Create invite link" }));
}

describe("people", () => {
  it("lists people with role and last activity", async () => {
    signedIn({});
    renderApp("/settings/people");
    const table = await screen.findByRole("table", { name: "People" });
    await within(table).findByText("Sam Rivera");
    expect(within(table).getByText("sam@example.com")).toBeTruthy();
    expect(within(table).getByText(formatDateTime("2026-11-02T11:30:00Z"))).toBeTruthy();
    expect(within(table).getByText("Editor")).toBeTruthy();
  });

  it("shows not found when the manifest has no people item", async () => {
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(manifestOf(1, false)),
    });
    renderApp("/settings/people");
    await screen.findByText("Page not found");
  });

  it("invite new email shows a copyable link", async () => {
    const writeText = vi.fn(async () => {});
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    const api = signedIn({
      "POST /sites/1/people": () => json({ inviteUrl: "https://admin.example.com/invite?token=abc" }),
    });
    renderApp("/settings/people");
    const dialog = await openInvite();
    fillInvite(dialog, "kate@studio.test", "2");

    const link = (await within(dialog).findByLabelText("Invite link")) as HTMLInputElement;
    expect(link.value).toBe("https://admin.example.com/invite?token=abc");
    expect(api.bodies["POST /sites/1/people"]).toEqual([{ email: "kate@studio.test", roleId: 2 }]);

    const until = formatDateTime(new Date(Date.now() + 7 * 24 * 3600 * 1000).toISOString());
    expect(within(dialog).getByText(new RegExp(`works once, until ${until}`))).toBeTruthy();

    fireEvent.click(within(dialog).getByRole("button", { name: "Copy link" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("https://admin.example.com/invite?token=abc"));
    await screen.findByText("Link copied.");
  });

  it("says the invite was mailed and still shows the link", async () => {
    signedIn({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true, mail: true }),
      "POST /sites/1/people": () => json({ inviteUrl: "https://admin.example.com/invite?token=abc", mailed: true }),
    });
    renderApp("/settings/people");
    const dialog = await openInvite();
    fillInvite(dialog, "kate@studio.test", "2");
    expect(((await within(dialog).findByLabelText("Invite link")) as HTMLInputElement).value).toBe("https://admin.example.com/invite?token=abc");
    expect(within(dialog).getByText("Sent to kate@studio.test.")).toBeTruthy();
    expect(within(dialog).queryByText(/Couldn’t send/)).toBeNull();
  });

  it("says the invite mail failed when mail is configured", async () => {
    signedIn({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true, mail: true }),
      "POST /sites/1/people": () => json({ inviteUrl: "https://admin.example.com/invite?token=abc", mailed: false }),
    });
    renderApp("/settings/people");
    const dialog = await openInvite();
    fillInvite(dialog, "kate@studio.test", "2");
    await within(dialog).findByLabelText("Invite link");
    expect(within(dialog).getByText("Couldn’t send the e-mail — copy the link below")).toBeTruthy();
    expect(within(dialog).queryByText(/^Sent to/)).toBeNull();
  });

  it("keeps the one-time invite link open on a scrim click and Escape", async () => {
    signedIn({ "POST /sites/1/people": () => json({ inviteUrl: "https://admin.example.com/invite?token=abc" }) });
    renderApp("/settings/people");
    const dialog = await openInvite();
    fillInvite(dialog, "kate@studio.test", "2");
    await within(dialog).findByLabelText("Invite link");

    fireEvent.mouseDown(dialog.parentElement!); // the scrim
    fireEvent.keyDown(dialog, { key: "Escape" });
    expect(screen.getByRole("dialog", { name: "Invite person" })).toBeTruthy();
    expect((within(dialog).getByLabelText("Invite link") as HTMLInputElement).value).toBe("https://admin.example.com/invite?token=abc");

    fireEvent.click(within(dialog).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Invite person" })).toBeNull());
  });

  it("adding an existing account shows a toast", async () => {
    const api = signedIn({ "POST /sites/1/people": () => json({ added: true }) });
    renderApp("/settings/people");
    const dialog = await openInvite();
    fillInvite(dialog, "sam@example.com", "2");

    await screen.findByText("Access added. They can open this site now.");
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Invite person" })).toBeNull());
    await waitFor(() => expect(api.count("GET /sites/1/people")).toBe(2));
  });

  it("role too strong error is shown inline", async () => {
    signedIn({ "POST /sites/1/people": () => problem(403, "role_too_strong") });
    renderApp("/settings/people");
    const dialog = await openInvite();
    fillInvite(dialog, "kate@studio.test", "2");

    const alert = await within(dialog).findByRole("alert");
    expect(alert.textContent).toMatch(/more than you have on this site/);
    // The dialog stays open so another role can be picked.
    expect(within(dialog).getByRole("button", { name: "Create invite link" })).toBeTruthy();
  });

  it("offers only roles within the manager's own permissions", async () => {
    signedIn({
      "GET /sites/1/manifest": () => json({ ...manifestOf(1, true), permissions: ["users.manage", "pages.create"] }),
    });
    renderApp("/settings/people");
    const dialog = await openInvite();
    expect((within(dialog).getByRole("option", { name: "Admin" }) as HTMLOptionElement).disabled).toBe(true);
    expect((within(dialog).getByRole("option", { name: "Editor" }) as HTMLOptionElement).disabled).toBe(false);
  });

  it("owner disables a user with confirmation", async () => {
    const api = signedIn({ "PUT /users/9/disabled": () => noContent() }, true);
    renderApp("/settings/people");
    fireEvent.click(await screen.findByRole("button", { name: "Sam Rivera" }));
    const drawer = await screen.findByRole("dialog", { name: "Sam Rivera" });

    // Cancelling the confirmation changes nothing.
    fireEvent.click(within(drawer).getByRole("button", { name: "Disable account" }));
    let confirm = await screen.findByRole("dialog", { name: "Disable this account?" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Disable this account?" })).toBeNull());
    expect(api.count("PUT /users/9/disabled")).toBe(0);

    fireEvent.click(within(drawer).getByRole("button", { name: "Disable account" }));
    confirm = await screen.findByRole("dialog", { name: "Disable this account?" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Disable account" }));
    await waitFor(() => expect(api.bodies["PUT /users/9/disabled"]).toEqual([{ disabled: true }]));
    await waitFor(() => expect(api.count("GET /sites/1/people")).toBe(2));
  });

  it("offers no Disable on the owner's own row", async () => {
    signedIn({}, true);
    renderApp("/settings/people");
    // meOf is user 7: Alex, who is also in the list.
    fireEvent.click(await screen.findByRole("button", { name: "Alex Doe" }));
    const drawer = await screen.findByRole("dialog", { name: "Alex Doe" });
    expect(within(drawer).getByRole("button", { name: "Create reset link" })).toBeTruthy();
    expect(within(drawer).queryByRole("button", { name: /^(Disable|Enable) account$/ })).toBeNull();
  });

  it("last owner error is explained", async () => {
    signedIn({ "PUT /users/9/disabled": () => problem(409, "last_owner") }, true);
    renderApp("/settings/people");
    fireEvent.click(await screen.findByRole("button", { name: "Sam Rivera" }));
    const drawer = await screen.findByRole("dialog", { name: "Sam Rivera" });
    fireEvent.click(within(drawer).getByRole("button", { name: "Disable account" }));
    const confirm = await screen.findByRole("dialog", { name: "Disable this account?" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Disable account" }));
    await within(drawer).findByText(/last enabled owner/);
  });

  it("changes a role and removes access", async () => {
    const api = signedIn({
      "PUT /sites/1/people/9": () => noContent(),
      "DELETE /sites/1/people/9": () => noContent(),
    });
    renderApp("/settings/people");
    fireEvent.click(await screen.findByRole("button", { name: "Sam Rivera" }));
    const drawer = await screen.findByRole("dialog", { name: "Sam Rivera" });
    // A manager has no account controls.
    expect(within(drawer).queryByRole("button", { name: "Disable account" })).toBeNull();

    fireEvent.change(within(drawer).getByLabelText("Role on this site"), { target: { value: "1" } });
    fireEvent.click(within(drawer).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.bodies["PUT /sites/1/people/9"]).toEqual([{ roleId: 1 }]));

    fireEvent.click(within(drawer).getByRole("button", { name: "Remove access" }));
    const confirm = await screen.findByRole("dialog", { name: "Remove access?" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Remove access" }));
    await waitFor(() => expect(api.count("DELETE /sites/1/people/9")).toBe(1));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Sam Rivera" })).toBeNull());
  });

  it("person drawer shows role_too_strong", async () => {
    signedIn({ "PUT /sites/1/people/9": () => problem(403, "role_too_strong") });
    renderApp("/settings/people");
    fireEvent.click(await screen.findByRole("button", { name: "Sam Rivera" }));
    const drawer = await screen.findByRole("dialog", { name: "Sam Rivera" });
    fireEvent.change(within(drawer).getByLabelText("Role on this site"), { target: { value: "1" } });
    fireEvent.click(within(drawer).getByRole("button", { name: "Save" }));
    const alert = await within(drawer).findByRole("alert");
    expect(alert.textContent).toMatch(/more than you have on this site/);
    // The drawer stays open so another role can be picked.
    expect(within(drawer).getByRole("button", { name: "Save" })).toBeTruthy();
  });

  it("owner creates a reset link", async () => {
    signedIn({ "POST /users/9/reset-link": () => json({ url: "https://admin.example.com/reset?token=zzz" }) }, true);
    renderApp("/settings/people");
    fireEvent.click(await screen.findByRole("button", { name: "Sam Rivera" }));
    const drawer = await screen.findByRole("dialog", { name: "Sam Rivera" });
    fireEvent.click(within(drawer).getByRole("button", { name: "Create reset link" }));
    const link = (await within(drawer).findByLabelText("Reset link")) as HTMLInputElement;
    expect(link.value).toBe("https://admin.example.com/reset?token=zzz");
    // No mail configured: no mail line at all.
    expect(within(drawer).queryByText(/Sent to|Couldn’t send/)).toBeNull();
  });

  it("owner reset: says the link was mailed, or that the mail failed", async () => {
    let mailed = true;
    signedIn(
      {
        "GET /auth/state": () => json({ hasUsers: true, signedIn: true, mail: true }),
        "POST /users/9/reset-link": () => json({ url: "https://admin.example.com/reset?token=zzz", mailed }),
      },
      true,
    );
    renderApp("/settings/people");
    fireEvent.click(await screen.findByRole("button", { name: "Sam Rivera" }));
    const drawer = await screen.findByRole("dialog", { name: "Sam Rivera" });
    fireEvent.click(within(drawer).getByRole("button", { name: "Create reset link" }));
    await within(drawer).findByLabelText("Reset link");
    expect(within(drawer).getByText("Sent to sam@example.com.")).toBeTruthy();

    mailed = false;
    fireEvent.click(within(drawer).getByRole("button", { name: "Create reset link" }));
    expect(await within(drawer).findByText("Couldn’t send the e-mail — copy the link below")).toBeTruthy();
    expect(within(drawer).queryByText(/^Sent to/)).toBeNull();
    expect(within(drawer).getByLabelText("Reset link")).toBeTruthy();
  });
});

describe("roles", () => {
  it("shows the matrix read-only to a non-owner who reaches it", async () => {
    signedIn({});
    renderApp("/settings/roles");
    const box = (await screen.findByRole("checkbox", { name: "Editor: Create pages" })) as HTMLInputElement;
    expect(box.checked).toBe(true);
    expect(box.disabled).toBe(true);
    expect(screen.queryByRole("button", { name: "New role" })).toBeNull();
  });

  it("non-owner cannot open /settings/roles", async () => {
    // The server leaves the roles item out of a non-owner's manifest, so the route is gated.
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => {
        const m = manifestOf(1, true);
        const workspace = m.sections.find((x) => x.id === "workspace");
        if (workspace) workspace.items = workspace.items.filter((i) => i.id !== "roles");
        return json(m);
      },
      "GET /roles": () => json(roles),
      "GET /permissions": () => json(permissions),
    });
    renderApp("/settings/roles");
    await screen.findByText("Page not found");
    expect(screen.queryByRole("table", { name: "Roles and permissions" })).toBeNull();
  });

  it("Roles keeps the leave dialog when a background reload fails", async () => {
    let failing = false;
    signedIn({ "GET /roles": () => (failing ? problem(403, "forbidden") : json(roles)) }, true);
    const client = createQueryClient();
    renderTree(<App />, "/settings/roles", client);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("checkbox", { name: "Editor: Publish pages" }));

    failing = true;
    await client.invalidateQueries({ queryKey: ["roles"] });
    // The unsaved matrix stays on screen with a retry, instead of being replaced by the error page.
    await screen.findByRole("alert");
    expect((screen.getByRole("checkbox", { name: "Editor: Publish pages" }) as HTMLInputElement).checked).toBe(true);

    await user.click(within(screen.getByRole("navigation", { name: "Settings" })).getByRole("link", { name: "Back" }));
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await user.click(within(dialog).getByRole("button", { name: "Stay" }));
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("roles matrix toggles a permission and saves", async () => {
    const api = signedIn({ "PUT /roles/2": () => json({ ...roles[1], permissions: ["pages.create", "pages.publish"] }) }, true);
    renderApp("/settings/roles");
    const user = userEvent.setup();
    const box = (await screen.findByRole("checkbox", { name: "Editor: Publish pages" })) as HTMLInputElement;
    expect(box.checked).toBe(false);
    await user.click(box);
    expect(box.checked).toBe(true);
    expect(api.count("PUT /roles/2")).toBe(0);

    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() =>
      expect(api.bodies["PUT /roles/2"]).toEqual([{ name: "Editor", permissions: ["pages.create", "pages.publish"] }]),
    );
    await waitFor(() => expect(api.count("GET /roles")).toBe(2));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull());
  });

  it("asks before leaving the roles matrix with unsaved changes", async () => {
    signedIn({}, true);
    renderApp("/settings/roles");
    const user = userEvent.setup();
    const box = (await screen.findByRole("checkbox", { name: "Editor: Publish pages" })) as HTMLInputElement;
    await user.click(box);
    expect(box.checked).toBe(true);

    // The browser's own prompt for a reload or a closed tab.
    const unload = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(unload);
    expect(unload.defaultPrevented).toBe(true);

    await user.click(within(screen.getByRole("navigation", { name: "Settings" })).getByRole("link", { name: "Back" }));
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await user.click(within(dialog).getByRole("button", { name: "Stay" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect((screen.getByRole("checkbox", { name: "Editor: Publish pages" }) as HTMLInputElement).checked).toBe(true);
    expect(screen.getByRole("button", { name: "Save changes" })).toBeTruthy();
  });

  it("does not ask to leave the roles matrix when nothing changed", async () => {
    signedIn({}, true);
    renderApp("/settings/roles");
    const user = userEvent.setup();
    await screen.findByRole("table", { name: "Roles and permissions" });
    const unload = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(unload);
    expect(unload.defaultPrevented).toBe(false);
    await user.click(within(screen.getByRole("navigation", { name: "Settings" })).getByRole("link", { name: "Back" }));
    await waitFor(() => expect(screen.queryByRole("table", { name: "Roles and permissions" })).toBeNull());
    expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();
  });

  it("locks the matrix while the changes are being saved", async () => {
    let finish: (r: Response) => void = () => {};
    const api = signedIn({ "PUT /roles/2": () => new Promise<Response>((resolve) => (finish = resolve)) }, true);
    renderApp("/settings/roles");
    const user = userEvent.setup();
    const box = (await screen.findByRole("checkbox", { name: "Editor: Publish pages" })) as HTMLInputElement;
    await user.click(box);
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(api.count("PUT /roles/2")).toBe(1));

    for (const b of screen.getAllByRole("checkbox")) expect((b as HTMLInputElement).disabled).toBe(true);

    finish(json({ ...roles[1], permissions: ["pages.create", "pages.publish"] }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull());
    for (const b of screen.getAllByRole("checkbox")) expect((b as HTMLInputElement).disabled).toBe(false);
  });

  it("delete role disabled when in use", async () => {
    const api = signedIn({ "DELETE /roles/3": () => noContent() }, true);
    renderApp("/settings/roles");
    const user = userEvent.setup();
    await screen.findByRole("table", { name: "Roles and permissions" });

    await user.click(screen.getByRole("button", { name: "Actions for Admin" }));
    const used = screen.getByRole("menuitem", { name: /Used by 2 people/ }) as HTMLButtonElement;
    expect(used.disabled).toBe(true);
    await user.keyboard("{Escape}");

    // A role nobody uses can go, after a confirmation.
    await user.click(screen.getByRole("button", { name: "Actions for Reviewer" }));
    await user.click(screen.getByRole("menuitem", { name: "Delete role" }));
    const confirm = await screen.findByRole("dialog", { name: "Delete this role?" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Delete role" }));
    await waitFor(() => expect(api.count("DELETE /roles/3")).toBe(1));
  });

  it("creates a role", async () => {
    const api = signedIn({ "POST /roles": () => json({ id: 4, name: "Proofreader", permissions: [], users: 0 }, 201) }, true);
    renderApp("/settings/roles");
    fireEvent.click(await screen.findByRole("button", { name: "New role" }));
    const dialog = await screen.findByRole("dialog", { name: "New role" });
    fireEvent.change(within(dialog).getByLabelText(/^Name/), { target: { value: "Proofreader" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create role" }));
    await waitFor(() => expect(api.bodies["POST /roles"]).toEqual([{ name: "Proofreader", permissions: [] }]));
  });

  it("explains a taken role name", async () => {
    signedIn({ "POST /roles": () => problem(409, "role_name_taken", { errors: [{ location: "/name", message: "already taken" }] }) }, true);
    renderApp("/settings/roles");
    fireEvent.click(await screen.findByRole("button", { name: "New role" }));
    const dialog = await screen.findByRole("dialog", { name: "New role" });
    fireEvent.change(within(dialog).getByLabelText(/^Name/), { target: { value: "Editor" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create role" }));
    await within(dialog).findByText("A role with this name already exists.");
  });
});
