import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { formatDate, formatDateTime } from "../content/format";
import { manifestOf, meOf, sectionIn, siteA, siteB } from "../test/fixtures";
import { json, mockApi, noContent, problem } from "../test/mockApi";
import { setPhone } from "../test/phone";
import { renderApp } from "../test/renderApp";

const SECRET = "openholm_pat_ABCDEFGHIJKLMNOPQRSTUVWXYZ234567ABCDEFGHIJKLMNOPQRST";

function token(id: number, over: Record<string, unknown> = {}) {
  return {
    id,
    name: `Token ${id}`,
    prefix: "openholm_pat_AB12",
    allSites: true,
    sites: [],
    mayPublish: false,
    mayChangeSettings: false,
    expiresAt: null,
    lastUsedAt: null,
    revokedAt: null,
    createdAt: "2026-11-01T10:00:00Z",
    user: { id: 7, name: "Alex Doe" },
    ...over,
  };
}

const rows = [
  token(1, { name: "Claude laptop", lastUsedAt: "2026-11-20T10:05:00Z" }),
  token(2, { name: "Build bot", mayPublish: true, allSites: false, sites: [{ id: 1, name: "site.test" }, { id: 2, name: "studio" }], expiresAt: "2026-12-31T12:00:00Z" }),
  token(3, { name: "Old agent", revokedAt: "2026-11-10T09:00:00Z" }),
];

// A signed-in user whose manifest lists API tokens, over a server that keeps the token list in `list`.
function signedIn(opts: { owner?: boolean; list?: unknown[]; extra?: Parameters<typeof mockApi>[0] } = {}) {
  const m = manifestOf(1, true);
  sectionIn(m, "workspace").items.push({ id: "tokens", label: "API tokens", route: "/settings/tokens" });
  let list = opts.list ?? rows;
  const api = mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json({ ...meOf([siteA, siteB]), isOwner: !!opts.owner }),
    "GET /sites/1/manifest": () => json(m),
    "GET /tokens": () => json(list),
    "DELETE /tokens/1": () => {
      list = list.filter((k) => (k as { id: number }).id !== 1);
      return noContent();
    },
    ...opts.extra,
  });
  return api;
}

const lastQuery = () => new URL((vi.mocked(fetch).mock.calls.filter(([r]) => (r as Request).url.includes("/tokens")).at(-1)![0] as Request).url).search;

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("API tokens", () => {
  test("on a phone each token is a row with all its values", async () => {
    setPhone(true);
    signedIn({ owner: true });
    renderApp("/settings/tokens");
    const list = await screen.findByRole("list", { name: "API tokens" });
    await within(list).findByText("Build bot");
    expect(screen.queryByRole("table")).toBeNull();
    const row = (name: string) => within(list).getByText(name).closest("li")!;
    const text = (name: string) => row(name).textContent;
    expect(text("Claude laptop")).toContain("openholm_pat_AB12…");
    expect(text("Claude laptop")).toContain("Drafts only");
    expect(text("Claude laptop")).toContain("All sites");
    expect(text("Claude laptop")).toContain("Expires: Never");
    expect(text("Claude laptop")).toContain(`Last used: ${formatDateTime("2026-11-20T10:05:00Z")}`);
    expect(text("Build bot")).toContain("Drafts and publishing");
    expect(text("Build bot")).toContain("site.test, studio");
    expect(text("Build bot")).toContain(`Expires: ${formatDate("2026-12-31T12:00:00Z")}`);
    expect(text("Claude laptop")).not.toContain("Alex Doe");
    expect(within(row("Claude laptop")).getByRole("button", { name: "Revoke Claude laptop…" })).toBeTruthy();
    expect(text("Old agent")).toContain(`Revoked ${formatDate("2026-11-10T09:00:00Z")}`);
    expect(within(row("Old agent")).queryByRole("button")).toBeNull();

    fireEvent.click(screen.getByRole("radio", { name: "Everyone" }));
    await waitFor(() => expect(text("Claude laptop")).toContain("Alex Doe"));
  });

  test("empty state", async () => {
    signedIn({ list: [] });
    renderApp("/settings/tokens");
    expect(await screen.findByRole("heading", { level: 1, name: "API tokens" })).toBeTruthy();
    expect(await screen.findByText("No API tokens")).toBeTruthy();
    expect(screen.getByText("Create a token to connect an AI agent such as Claude Code, Codex or OpenCode.")).toBeTruthy();
  });

  test("rows show access, expiry and last use", async () => {
    signedIn();
    renderApp("/settings/tokens");
    const table = await screen.findByRole("table", { name: "API tokens" });
    const headers = within(table).getAllByRole("columnheader").map((h) => h.textContent);
    expect(headers.slice(0, 4)).toEqual(["Name", "Access", "Expires", "Last used"]);
    expect(within(table).queryByRole("columnheader", { name: "User" })).toBeNull();

    const mine = (await within(table).findByText("Claude laptop")).closest("tr")!;
    expect(within(mine).getByText("Drafts only")).toBeTruthy();
    expect(within(mine).getByText("All sites")).toBeTruthy();
    expect(within(mine).getByText(formatDateTime("2026-11-20T10:05:00Z"))).toBeTruthy();
    expect(formatDateTime("2026-11-20T10:05:00Z")).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/);
    // Never expires, so Expires says Never; it has been used, so Last used is a time.
    expect(within(mine).getAllByText("Never")).toHaveLength(1);

    const bot = within(table).getByText("Build bot").closest("tr")!;
    expect(within(bot).getByText("Drafts and publishing")).toBeTruthy();
    // The sites line is cut short when long, so its full text is the tooltip.
    expect(within(bot).getByText("site.test, studio").getAttribute("title")).toBe("site.test, studio");
    expect(within(bot).getByText(formatDate("2026-12-31T12:00:00Z"))).toBeTruthy();
    expect(formatDate("2026-12-31T12:00:00Z")).toMatch(/^\d{4}-\d{2}-\d{2}$/);
    expect(within(bot).getByText("Never")).toBeTruthy(); // not used yet

    // A revoked token stays listed, says when, and cannot be revoked again.
    const old = within(table).getByText("Old agent").closest("tr")!;
    expect(within(old).getByText(`Revoked ${formatDate("2026-11-10T09:00:00Z")}`)).toBeTruthy();
    expect(within(old).queryByRole("button", { name: /Revoke/ })).toBeNull();
  });

  test("the settings grant shows in the Access cell", async () => {
    signedIn({
      list: [
        token(1, { name: "Site editor", mayPublish: true, mayChangeSettings: true }),
        token(2, { name: "Draft helper", mayChangeSettings: true }),
        token(3, { name: "Plain" }),
      ],
    });
    renderApp("/settings/tokens");
    const table = await screen.findByRole("table", { name: "API tokens" });
    await within(table).findByText("Plain");
    const row = (name: string) => within(table).getByText(name).closest("tr")!;
    expect(within(row("Site editor")).getByText("Drafts and publishing · Settings")).toBeTruthy();
    expect(within(row("Draft helper")).getByText("Drafts only · Settings")).toBeTruthy();
    expect(within(row("Plain")).getByText("Drafts only")).toBeTruthy();
  });

  test("the dialog sends the settings grant only when ticked", async () => {
    const api = signedIn({
      extra: { "POST /tokens": () => json({ token: token(9, { name: "Site bot" }), secret: SECRET }, 201) },
    });
    renderApp("/settings/tokens");
    await screen.findByText("Claude laptop");
    fireEvent.click(screen.getByRole("button", { name: "New token" }));
    const dialog = await screen.findByRole("dialog", { name: "New API token" });

    const box = within(dialog).getByLabelText("May change site settings") as HTMLInputElement;
    expect(box.checked).toBe(false);
    expect(within(dialog).getByText("Menus, settings, theme, modules, hosts, languages, redirects and forms. Never users or roles.")).toBeTruthy();
    fireEvent.change(within(dialog).getByLabelText(/^Name/), { target: { value: "Site bot" } });
    fireEvent.click(box);
    fireEvent.click(within(dialog).getByRole("button", { name: "Create token" }));

    await screen.findByRole("dialog", { name: "Token created" });
    expect(api.bodies["POST /tokens"]![0]).toMatchObject({ name: "Site bot", mayPublish: false, mayChangeSettings: true });
  });

  test("columns share the width", async () => {
    signedIn({ owner: true });
    renderApp("/settings/tokens");
    const table = await screen.findByRole("table", { name: "API tokens" });
    const widths = () => within(table).getAllByRole("columnheader").map((h) => [h.textContent, (h as HTMLElement).style.width]);
    expect(widths()).toEqual([
      ["Name", "30%"],
      ["Access", "26%"],
      ["Expires", "14%"],
      ["Last used", "18%"],
      ["", "90px"],
    ]);

    fireEvent.click(screen.getByRole("radio", { name: "Everyone" }));
    await screen.findByRole("columnheader", { name: "User" });
    expect(widths()).toEqual([
      ["Name", "22%"],
      ["User", "12%"],
      ["Access", "22%"],
      ["Expires", "14%"],
      ["Last used", "18%"],
      ["", "90px"],
    ]);
  });

  test("create shows the secret once and snippets without it", async () => {
    const api = signedIn({
      extra: {
        "POST /tokens": () => json({ token: token(9, { name: "Codex box" }), secret: SECRET }, 201),
      },
    });
    renderApp("/settings/tokens");
    await screen.findByText("Claude laptop");
    fireEvent.click(screen.getByRole("button", { name: "New token" }));
    const dialog = await screen.findByRole("dialog", { name: "New API token" });

    fireEvent.change(within(dialog).getByLabelText(/^Name/), { target: { value: " Codex box " } });
    fireEvent.click(within(dialog).getByRole("radio", { name: "Chosen sites" }));
    fireEvent.click(within(dialog).getByLabelText("studio"));
    fireEvent.click(within(dialog).getByLabelText("May publish"));
    expect(within(dialog).getByText("Without it the agent only creates and edits drafts.")).toBeTruthy();
    fireEvent.change(within(dialog).getByLabelText("Expires"), { target: { value: "30" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create token" }));

    const created = await screen.findByRole("dialog", { name: "Token created" });
    const body = api.bodies["POST /tokens"]![0] as { name: string; allSites: boolean; sites: number[]; mayPublish: boolean; expiresAt: string };
    expect(body).toMatchObject({ name: "Codex box", allSites: false, sites: [2], mayPublish: true });
    expect(body.expiresAt).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/);
    const days = (Date.parse(body.expiresAt) - Date.now()) / 86_400_000;
    expect(days).toBeGreaterThan(29.9);
    expect(days).toBeLessThan(30.1);

    // The secret appears once, in its own block with the export line, plus its warning.
    expect(within(created).getAllByText(new RegExp(SECRET))).toHaveLength(1);
    expect(within(created).getByText(`export OPENHOLM_TOKEN=${SECRET}`)).toBeTruthy();
    expect(within(created).getByText("Copy it now — it won't be shown again.")).toBeTruthy();
    // Three client snippets read OPENHOLM_TOKEN and never hold the secret.
    for (const title of ["Claude Code", "Codex", "OpenCode"]) expect(within(created).getByRole("heading", { name: title })).toBeTruthy();
    const url = `${window.location.origin}/mcp`;
    const snippetBlocks = [...created.querySelectorAll("code")].filter((c) => !c.textContent!.includes(SECRET));
    expect(snippetBlocks).toHaveLength(3);
    for (const c of snippetBlocks) {
      expect(c.textContent).toContain("OPENHOLM_TOKEN");
      expect(c.textContent).toContain(url);
    }
    // Escape does not close it: the secret is not shown again.
    fireEvent.keyDown(created, { key: "Escape" });
    expect(screen.queryByRole("dialog", { name: "Token created" })).toBeTruthy();

    // Done removes the secret from the page, and the list is read again.
    fireEvent.click(within(created).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.body.textContent).not.toContain(SECRET);
    await waitFor(() => expect(api.count("GET /tokens")).toBeGreaterThan(1));
  });

  test("the dialog says what is wrong", async () => {
    signedIn({
      extra: {
        "POST /tokens": () => problem(409, "name_taken"),
      },
    });
    renderApp("/settings/tokens");
    await screen.findByText("Claude laptop");
    fireEvent.click(screen.getByRole("button", { name: "New token" }));
    const dialog = await screen.findByRole("dialog", { name: "New API token" });

    fireEvent.click(within(dialog).getByRole("button", { name: "Create token" }));
    expect(await within(dialog).findByText("Enter a name.")).toBeTruthy();
    fireEvent.change(within(dialog).getByLabelText(/^Name/), { target: { value: "Claude laptop" } });
    fireEvent.click(within(dialog).getByRole("radio", { name: "Chosen sites" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Create token" }));
    expect(await within(dialog).findByText("Choose at least one site.")).toBeTruthy();
    fireEvent.click(within(dialog).getByLabelText("site.test"));
    fireEvent.change(within(dialog).getByLabelText("Expires"), { target: { value: "date" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create token" }));
    expect(await within(dialog).findByText("Pick a date.")).toBeTruthy();
    fireEvent.change(within(dialog).getByLabelText("Expires"), { target: { value: "never" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create token" }));
    expect(await within(dialog).findByText("You already have a token with this name.")).toBeTruthy();
  });

  test("an owner can list everyone's tokens, an editor cannot", async () => {
    signedIn({ owner: true });
    const { unmount } = renderApp("/settings/tokens");
    await screen.findByText("Claude laptop");
    expect(lastQuery()).toBe("?all=false");
    expect(screen.queryByRole("columnheader", { name: "User" })).toBeNull();
    fireEvent.click(screen.getByRole("radio", { name: "Everyone" }));
    const header = await screen.findByRole("columnheader", { name: "User" });
    expect(header).toBeTruthy();
    await waitFor(() => expect(lastQuery()).toBe("?all=true"));
    expect((await screen.findAllByText("Alex Doe")).length).toBeGreaterThan(0);
    unmount();
    vi.unstubAllGlobals();

    signedIn({ owner: false });
    renderApp("/settings/tokens");
    await screen.findByText("Claude laptop");
    expect(screen.queryByRole("radio", { name: "Everyone" })).toBeNull();
    expect(screen.queryByRole("columnheader", { name: "User" })).toBeNull();
  });

  test("revoke asks first, then reads the list again", async () => {
    const api = signedIn();
    renderApp("/settings/tokens");
    await screen.findByText("Claude laptop");

    fireEvent.click(screen.getByRole("button", { name: "Revoke Claude laptop…" }));
    let ask = await screen.findByRole("dialog", { name: "Revoke this token?" });
    fireEvent.click(within(ask).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(api.count("DELETE /tokens/1")).toBe(0);

    fireEvent.click(screen.getByRole("button", { name: "Revoke Claude laptop…" }));
    ask = await screen.findByRole("dialog", { name: "Revoke this token?" });
    expect(within(ask).getByText(/Claude laptop stops working at once/)).toBeTruthy();
    fireEvent.click(within(ask).getByRole("button", { name: "Revoke token" }));
    await waitFor(() => expect(api.count("DELETE /tokens/1")).toBe(1));
    expect(await screen.findByText("Token revoked")).toBeTruthy();
    await waitFor(() => expect(screen.queryByText("Claude laptop")).toBeNull());
    expect(api.count("GET /tokens")).toBe(2);
  });

  test("is not found without the API tokens item", async () => {
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(manifestOf(1, true)),
    });
    renderApp("/settings/tokens");
    await screen.findByText("Page not found");
  });
});
