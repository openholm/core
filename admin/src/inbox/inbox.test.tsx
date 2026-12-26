import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { manifestOf, meOf, sectionIn } from "../test/fixtures";
import { json, mockApi, noContent, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";
import type { Delivery, Folder, Folders, Message, MessageRow } from "./api";
import { NOTE_SAVE_DELAY } from "./useNote";

// An Inbox over a small in-memory server: two forms, a few messages, the unread badge of the manifest.
function row(over: Partial<MessageRow>): MessageRow {
  return {
    id: 1,
    formId: 1,
    formName: "Contact",
    sender: "Mary Koval",
    email: "mary@example.com",
    snippet: "We want a shop on Shopify with a cart",
    createdAt: "2026-11-02T10:42:00Z",
    read: false,
    spamReason: "",
    ...over,
  };
}

function full(r: MessageRow, over: Partial<Message> = {}): Message {
  return {
    id: r.id,
    formId: r.formId,
    formName: r.formName,
    folder: "inbox",
    spamReason: r.spamReason,
    read: true,
    sender: r.sender,
    email: r.email,
    createdAt: r.createdAt,
    locale: "en",
    pagePath: "/contact",
    pageUrl: "https://site.test/contact",
    fields: [
      { key: "name", label: "Name", type: "text", value: r.sender },
      { key: "message", label: "Message", type: "textarea", value: "We want a shop\non Shopify" },
    ],
    deliveries: [],
    note: "",
    noteUpdatedAt: "",
    noteUpdatedBy: "",
    ...over,
  };
}

interface State {
  inbox: MessageRow[];
  archive: MessageRow[];
  spam: MessageRow[];
  details: Record<number, Message>;
  blocked: number;
  // Pages of the list are cut at this size, to try "Load N older messages".
  pageSize: number;
}

function startState(): State {
  const a = row({ id: 1, sender: "Mary Koval" });
  const b = row({ id: 2, sender: "John Peters", email: "john@example.com", formId: 2, formName: "Quote", snippet: "Quick Cart license question", createdAt: "2026-11-02T09:15:00Z" });
  const c = row({ id: 3, sender: "Olha Melnyk", email: "", read: true, createdAt: "2026-11-01T09:00:00Z", snippet: "" });
  const s1 = row({ id: 11, sender: "Best SEO Agency", email: "seo@example.com", spamReason: "Mostly links — 6 links in 40 words", snippet: "", createdAt: "2026-11-01T07:00:00Z" });
  const s2 = row({ id: 12, sender: "Crypto Team", email: "", spamReason: "A hidden field was filled — robots fill every field", createdAt: "2026-11-01T06:00:00Z" });
  const state: State = { inbox: [a, b, c], archive: [], spam: [s1, s2], details: {}, blocked: 0, pageSize: 50 };
  for (const r of [a, b, c]) state.details[r.id] = full(r, { read: r.read });
  for (const r of [s1, s2]) state.details[r.id] = full(r, { folder: "spam", spamReason: r.spamReason });
  return state;
}

function foldersOf(s: State): Folders {
  const of = (form: number) => {
    const pick = (l: MessageRow[]) => l.filter((r) => form === 0 || r.formId === form);
    return { inbox: pick(s.inbox).length, unread: pick(s.inbox).filter((r) => !r.read).length, archive: pick(s.archive).length, spam: pick(s.spam).length };
  };
  return {
    all: of(0),
    forms: [
      { id: 1, name: "Contact", ...of(1) },
      { id: 2, name: "Quote", ...of(2) },
    ],
    blocked: s.blocked,
  };
}

function setup(s: State = startState(), items: string[] = ["inbox"]) {
  const manifest = () => {
    const m = manifestOf(1, true);
    const unread = s.inbox.filter((r) => !r.read).length;
    if (items.includes("inbox")) {
      sectionIn(m, "messages").items.push({
        id: "inbox",
        label: "Inbox",
        route: "/inbox",
        ...(unread > 0 ? { badge: { count: unread, label: "forms.badge.inbox", route: "/inbox" } } : {}),
      } as never);
    }
    return { ...m, strings: { ...m.strings, "forms.badge.inbox": "Unread messages" } };
  };
  const find = (id: number) => {
    for (const list of [s.inbox, s.archive, s.spam]) {
      const r = list.find((x) => x.id === id);
      if (r) return { r, list };
    }
    return undefined;
  };
  const api = mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(manifest()),
    "GET /modules/forms/1/folders": () => json(foldersOf(s)),
    "GET /sites/1/counts": () => json({ inboxUnread: s.inbox.filter((r) => !r.read).length, scheduledFailed: 0 }),
    "GET /modules/forms/1/messages": (req) => {
      const q = new URL(req.url).searchParams;
      const all = s[(q.get("folder") ?? "inbox") as Folder].filter((r) => !q.get("form") || r.formId === Number(q.get("form")));
      const from = q.get("cursor") ? Number(q.get("cursor")) : 0;
      const page = all.slice(from, from + s.pageSize);
      return json({ messages: page, next: from + s.pageSize < all.length ? String(from + s.pageSize) : "" });
    },
    "POST /modules/forms/1/spam/empty": async (req) => {
      const { form } = (await req.json()) as { form: number };
      const gone = s.spam.filter((r) => form === 0 || r.formId === form);
      s.spam = s.spam.filter((r) => !gone.includes(r));
      return json({ deleted: gone.length });
    },
  });
  // The detail routes depend on the id; the mock table is keyed by path, so fill it for every message.
  return { api, s, find, manifest };
}

// mockApi is keyed by exact path; a server for message ids is wired by wrapping fetch.
function withMessages(s: State, extra: Record<string, (req: Request) => Response | Promise<Response>> = {}) {
  const { api, find, manifest } = setup(s);
  const inner = globalThis.fetch as unknown as (r: Request) => Promise<Response>;
  const calls = api.calls;
  const bodies = api.bodies;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (req: Request) => {
      const url = new URL(req.url);
      const path = url.pathname.replace(/^\/api\/v1/, "");
      const m = /^\/modules\/forms\/1\/messages\/(\d+)(?:\/deliveries\/(\w+)\/retry)?$/.exec(path);
      if (!m) return inner(req);
      const key = `${req.method} ${path.replace(/\/messages\/\d+/, "/messages/:id").replace(/\/(email|telegram)\//, "/:channel/")}`;
      calls.push(key);
      if (req.method !== "GET") {
        const text = await req.clone().text();
        (bodies[key] ??= []).push(text ? JSON.parse(text) : undefined);
      }
      const id = Number(m[1]);
      const hit = find(id);
      const detail = s.details[id];
      if (!hit || !detail) return problem(404, "not_found");
      const custom = extra[key];
      if (custom) return custom(req);
      if (req.method === "GET") {
        hit.r.read = true;
        detail.read = true;
        return json(detail);
      }
      if (req.method === "DELETE") {
        hit.list.splice(hit.list.indexOf(hit.r), 1);
        return noContent();
      }
      if (req.method === "PATCH") {
        const body = (await req.json()) as { read?: boolean; folder?: Folder; note?: string };
        if (body.read !== undefined) hit.r.read = detail.read = body.read;
        if (body.note !== undefined) {
          detail.note = body.note;
          detail.noteUpdatedAt = "2026-11-02T12:14:00Z";
        }
        if (body.folder && body.folder !== detail.folder) {
          hit.list.splice(hit.list.indexOf(hit.r), 1);
          s[body.folder].unshift(hit.r);
          detail.folder = body.folder;
        }
        return json(detail);
      }
      return problem(404, "not_found");
    }),
  );
  return { api, manifest };
}

beforeEach(() => localStorage.clear());
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("inbox", () => {
  test("statuses and forms in the panel; no Trash", async () => {
    withMessages(startState());
    renderApp("/inbox");
    expect(await screen.findByRole("heading", { level: 1, name: "Inbox" })).toBeTruthy();
    const panel = await screen.findByRole("complementary", { name: "Inbox navigation" });
    const nav = within(panel).getByRole("navigation", { name: "Folders" });
    const statuses = within(within(nav).getByRole("heading", { name: "Statuses" }).closest("section")!);
    const forms = within(within(nav).getByRole("heading", { name: "Forms" }).closest("section")!);
    // Inbox shows unread, Spam shows all (of every form while All forms is picked); each form shows its new ones.
    await waitFor(() => expect(statuses.getAllByRole("button").map((b) => b.textContent)).toEqual(["Inbox2", "Spam2", "Archive"]));
    expect(forms.getAllByRole("button").map((b) => b.textContent)).toEqual(["All forms", "Contact1", "Quote1"]);
    expect(forms.getByRole("button", { name: "All forms" }).getAttribute("aria-current")).toBe("page");
    expect(nav.textContent).not.toMatch(/Trash/);
    expect(within(nav).getByText("Messages from the forms on site.test. Notifications by e-mail and Telegram are set per form.")).toBeTruthy();
  });

  test("a screen the manifest does not list is not found", async () => {
    const s = startState();
    const { api } = setup(s, []);
    renderApp("/inbox");
    expect(await screen.findByText("Page not found")).toBeTruthy();
    expect(api.count("GET /modules/forms/1/messages")).toBe(0);
  });

  test("rows show the sender, the form chip, the snippet, the unread dot", async () => {
    withMessages(startState());
    renderApp("/inbox");
    const list = await screen.findByRole("listbox", { name: "Inbox" });
    const rows = within(list).getAllByRole("option");
    expect(rows).toHaveLength(3);
    expect(within(rows[0]!).getByText("Mary Koval")).toBeTruthy();
    expect(within(rows[0]!).getByText("Contact")).toBeTruthy();
    expect(within(rows[0]!).getByText("We want a shop on Shopify with a cart")).toBeTruthy();
    expect(within(rows[0]!).getByRole("img", { name: "Unread" })).toBeTruthy();
    expect(within(rows[1]!).getByText("Quote")).toBeTruthy();
    expect(within(rows[2]!).queryByRole("img", { name: "Unread" })).toBeNull();
    expect(screen.getByText("2 unread")).toBeTruthy();
    expect(screen.getByText("Newest first")).toBeTruthy();
  });

  test("a form's own folder leaves the form chip out of its rows", async () => {
    withMessages(startState());
    renderApp("/inbox?form=1");
    const list = await screen.findByRole("listbox", { name: "Inbox" });
    const rows = within(list).getAllByRole("option");
    expect(rows.length).toBeGreaterThan(0);
    for (const row of rows) {
      expect(within(row).queryByText("Contact")).toBeNull();
      expect(within(row).queryByText("Quote")).toBeNull();
    }
  });

  test("the Spam folder shows the reasons and today's blocked", async () => {
    const s = startState();
    s.blocked = 4;
    withMessages(s);
    renderApp("/inbox?folder=spam");
    const list = await screen.findByRole("listbox", { name: "Spam" });
    expect(within(list).getByText("Mostly links — 6 links in 40 words")).toBeTruthy();
    expect(within(list).getByText("A hidden field was filled — robots fill every field")).toBeTruthy();
    expect(screen.getByText("2 · 2 shown, newest first")).toBeTruthy();
    expect(screen.getByText("4 more blocked today")).toBeTruthy();
  });

  test("older messages load a page at a time", async () => {
    const s = startState();
    s.pageSize = 2;
    withMessages(s);
    renderApp("/inbox");
    const list = await screen.findByRole("listbox", { name: "Inbox" });
    expect(within(list).getAllByRole("option")).toHaveLength(2);
    fireEvent.click(await screen.findByRole("button", { name: "Load 1 older message" }));
    await waitFor(() => expect(within(screen.getByRole("listbox", { name: "Inbox" })).getAllByRole("option")).toHaveLength(3));
    expect(screen.queryByRole("button", { name: /older message/ })).toBeNull();
  });

  test("opening a message marks it read and the sidebar badge follows", async () => {
    const { api } = withMessages(startState());
    renderApp("/inbox");
    // The rail's Inbox count comes from the counts endpoint and follows the reading.
    const count = await screen.findByLabelText("2 unread");
    expect(screen.getByRole("navigation", { name: "Sections" }).contains(count)).toBe(true);
    expect(screen.queryByText("forms.badge.inbox")).toBeNull();
    const manifestReads = api.count("GET /sites/1/manifest");

    fireEvent.click(await screen.findByRole("option", { name: /Mary Koval/ }));
    expect(await screen.findByRole("toolbar")).toBeTruthy();
    expect(screen.getByRole("link", { name: "site.test/contact" })).toBeTruthy();
    expect(api.count("GET /modules/forms/1/messages/:id")).toBe(1);
    await waitFor(() => expect(screen.getByLabelText("1 unread")).toBeTruthy());
    expect(api.count("GET /sites/1/manifest")).toBeGreaterThan(manifestReads);
    await waitFor(() => expect(within(screen.getByRole("listbox", { name: "Inbox" })).queryAllByRole("img", { name: "Unread" })).toHaveLength(1));
  });

  test("the message shows who, when, the form and the page, then every field", async () => {
    withMessages(startState());
    renderApp("/inbox?m=1");
    expect(await screen.findByText("mary@example.com")).toBeTruthy();
    expect(screen.getByText(/2026-11-02 \d\d:\d\d · form “Contact”/)).toBeTruthy();
    const link = screen.getByRole("link", { name: "site.test/contact" });
    expect(link.getAttribute("href")).toBe("https://site.test/contact");
    const dl = screen.getByText("Message").closest("div")!;
    expect(dl.textContent).toContain("We want a shop\non Shopify");
  });

  test("Mark unread keeps the message open and shows the dot again", async () => {
    const { api } = withMessages(startState());
    renderApp("/inbox?m=3");
    await screen.findByRole("toolbar");
    fireEvent.click(screen.getByRole("button", { name: "Mark unread" }));
    await waitFor(() => expect(api.bodies["PATCH /modules/forms/1/messages/:id"]).toEqual([{ read: false }]));
    await waitFor(() => expect(within(screen.getByRole("option", { name: /Olha Melnyk/ })).getByRole("img", { name: "Unread" })).toBeTruthy());
    await waitFor(() => expect(screen.getByLabelText("3 unread")).toBeTruthy());
    // Still one read: the open message was not read again.
    expect(api.count("GET /modules/forms/1/messages/:id")).toBe(1);
    // The button now shows the closed envelope and marks the message read again.
    fireEvent.click(await screen.findByRole("button", { name: "Mark read" }));
    await waitFor(() => expect(api.bodies["PATCH /modules/forms/1/messages/:id"]).toEqual([{ read: false }, { read: true }]));
    expect(await screen.findByRole("button", { name: "Mark unread" })).toBeTruthy();
  });

  test("Archive moves the message; the Archive gives it back to the Inbox, and Undo returns it", async () => {
    const s = startState();
    const { api } = withMessages(s);
    renderApp("/inbox?m=1");
    fireEvent.click(within(await screen.findByRole("toolbar")).getByRole("button", { name: "Archive" }));
    expect(await screen.findByText("Archived · Mary Koval")).toBeTruthy();
    expect(s.archive.map((r) => r.id)).toEqual([1]);
    await waitFor(() => expect(screen.queryByRole("option", { name: /Mary Koval/ })).toBeNull());

    const nav = screen.getByRole("navigation", { name: "Folders" });
    fireEvent.click(within(nav).getByRole("button", { name: "Archive" }));
    const list = await screen.findByRole("listbox", { name: "Archive" });
    expect(await screen.findByText("1 · 1 shown, newest first")).toBeTruthy();
    fireEvent.click(within(list).getByRole("option", { name: /Mary Koval/ }));
    const bar = await screen.findByRole("toolbar");
    expect(within(bar).queryByRole("button", { name: "Archive" })).toBeNull();
    expect(within(bar).getByRole("button", { name: "Reply" })).toBeTruthy();
    fireEvent.click(within(bar).getByRole("button", { name: "Move to Inbox" }));
    const toast = await screen.findByText("Moved to Inbox · Mary Koval");
    expect(await screen.findByText("Nothing archived")).toBeTruthy();

    fireEvent.click(within(toast.closest("[role=status]") as HTMLElement).getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(api.bodies["PATCH /modules/forms/1/messages/:id"]).toEqual([{ folder: "archive" }, { folder: "inbox" }, { folder: "archive" }]));
    expect(s.archive.map((r) => r.id)).toEqual([1]);
  });

  test("Undo of Spam from the Archive returns the message to the Archive", async () => {
    const s = startState();
    s.archive = [s.inbox.shift()!];
    s.details[1]!.folder = "archive";
    withMessages(s);
    renderApp("/inbox?folder=archive&m=1");
    fireEvent.click(within(await screen.findByRole("toolbar")).getByRole("button", { name: "Spam" }));
    const toast = await screen.findByText("Moved to Spam · Mary Koval");
    fireEvent.click(within(toast.closest("[role=status]") as HTMLElement).getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(s.archive.map((r) => r.id)).toEqual([1]));
    expect(s.inbox.map((r) => r.id)).not.toContain(1);
  });

  test("Spam moves the message and Undo brings it back", async () => {
    const s = startState();
    const { api } = withMessages(s);
    renderApp("/inbox?m=1");
    await screen.findByRole("toolbar");
    fireEvent.click(within(screen.getByRole("toolbar")).getByRole("button", { name: "Spam" }));
    const toast = await screen.findByText("Moved to Spam · Mary Koval");
    expect(api.bodies["PATCH /modules/forms/1/messages/:id"]).toEqual([{ folder: "spam" }]);
    expect(s.spam.map((r) => r.id)).toContain(1);
    await waitFor(() => expect(screen.queryByRole("option", { name: /Mary Koval/ })).toBeNull());
    // The list and the closing of the message are two updates; the navigation may come a render later.
    expect(await screen.findByText("Choose a message")).toBeTruthy();

    fireEvent.click(within(toast.closest("[role=status]") as HTMLElement).getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(api.bodies["PATCH /modules/forms/1/messages/:id"]).toEqual([{ folder: "spam" }, { folder: "inbox" }]));
    expect(s.inbox.map((r) => r.id)).toContain(1);
    expect(await screen.findByRole("option", { name: /Mary Koval/ })).toBeTruthy();
  });

  test("a message in Spam says why, and Not spam moves it to the inbox", async () => {
    const s = startState();
    const { api } = withMessages(s);
    renderApp("/inbox?folder=spam&m=11");
    expect(
      await screen.findByText("Moved to Spam automatically. Mostly links — 6 links in 40 words. If it’s a real person, choose Not spam — it goes back to the inbox."),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Reply" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Not spam" }));
    expect(await screen.findByText("Moved to Inbox · Best SEO Agency")).toBeTruthy();
    expect(api.bodies["PATCH /modules/forms/1/messages/:id"]).toEqual([{ folder: "inbox" }]);
  });

  test("Reply opens the mail app with Re: <form> and the message quoted", async () => {
    withMessages(startState());
    const open = vi.spyOn(window, "open").mockImplementation(() => null);
    renderApp("/inbox?m=1");
    const reply = await screen.findByRole("button", { name: "Reply" });
    expect(reply.getAttribute("title")).toBe("Opens your e-mail with this message quoted. Openholm itself sends nothing.");
    fireEvent.click(reply);
    expect(open).toHaveBeenCalledTimes(1);
    const url = new URL(String(open.mock.calls[0]![0]));
    expect(url.protocol).toBe("mailto:");
    expect(decodeURIComponent(url.pathname)).toBe("mary@example.com");
    expect(url.searchParams.get("subject")).toBe("Re: Contact");
    const body = url.searchParams.get("body")!;
    expect(body).toMatch(/Mary Koval wrote on 2026-11-02 \d\d:\d\d:/);
    expect(body).toContain("> Name: Mary Koval");
    expect(body).toContain("> Message: We want a shop\n> on Shopify");
    open.mockRestore();
  });

  test("coming back from the mail app offers to note the reply", async () => {
    const s = startState();
    const { api } = withMessages(s);
    vi.spyOn(window, "open").mockImplementation(() => null);
    renderApp("/inbox?m=1");
    fireEvent.click(await screen.findByRole("button", { name: "Reply" }));
    expect(screen.queryByText("Back from your mail app.")).toBeNull();
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    expect(await screen.findByText("Back from your mail app.")).toBeTruthy();

    // Not yet closes it.
    fireEvent.click(screen.getByRole("button", { name: "Not yet" }));
    expect(screen.queryByText("Back from your mail app.")).toBeNull();

    // A second round: add the line to a note that has text.
    fireEvent.change(screen.getByRole("textbox", { name: "Private note" }), { target: { value: "Call on Monday" } });
    fireEvent.click(screen.getByRole("button", { name: "Reply" }));
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    fireEvent.click(await screen.findByRole("button", { name: "Add “Replied by e-mail”" }));
    await waitFor(() => expect(api.bodies["PATCH /modules/forms/1/messages/:id"]).toContainEqual({ note: "Call on Monday\nReplied by e-mail" }));
    expect((screen.getByRole("textbox", { name: "Private note" }) as HTMLTextAreaElement).value).toBe("Call on Monday\nReplied by e-mail");
    expect(screen.queryByText("Back from your mail app.")).toBeNull();
  });

  test("the note saves by itself and counts its characters", async () => {
    const s = startState();
    s.details[1]!.note = "Call back";
    s.details[1]!.noteUpdatedAt = "2026-11-02T09:00:00Z";
    const { api } = withMessages(s);
    renderApp("/inbox?m=1");
    const note = (await screen.findByRole("textbox", { name: "Private note" })) as HTMLTextAreaElement;
    expect(note.value).toBe("Call back");
    expect(screen.getByText("9 / 1000")).toBeTruthy();
    expect(screen.getByText("Only people with access to site.test see it")).toBeTruthy();
    expect(note.getAttribute("placeholder")).toBe("Add a note for the team — not sent to Mary Koval");

    // The clock moves only when the test moves it: the pause is measured exactly, whatever the machine's load.
    vi.useFakeTimers();
    fireEvent.change(note, { target: { value: "Call back on Monday" } });
    expect(screen.getByText("19 / 1000")).toBeTruthy();
    // No save while typing goes on; the pause saves it.
    await act(() => vi.advanceTimersByTimeAsync(NOTE_SAVE_DELAY - 1));
    expect(api.bodies["PATCH /modules/forms/1/messages/:id"]).toBeUndefined();
    await act(() => vi.advanceTimersByTimeAsync(1));
    vi.useRealTimers();
    await waitFor(() => expect(api.bodies["PATCH /modules/forms/1/messages/:id"]).toEqual([{ note: "Call back on Monday" }]));
    expect((await screen.findByText(/^Saved \d\d:\d\d$/)).textContent).toMatch(/^Saved \d\d:\d\d$/);

    // Leaving the field saves at once.
    fireEvent.change(note, { target: { value: "Call back on Tuesday" } });
    fireEvent.blur(note);
    await waitFor(() => expect(api.bodies["PATCH /modules/forms/1/messages/:id"]).toHaveLength(2));
  });

  test("a note over 1000 characters is refused before sending", async () => {
    const { api } = withMessages(startState());
    renderApp("/inbox?m=1");
    const note = await screen.findByRole("textbox", { name: "Private note" });
    fireEvent.change(note, { target: { value: "x".repeat(1001) } });
    fireEvent.blur(note);
    expect(screen.getByText("1001 / 1000")).toBeTruthy();
    expect(screen.getByText("Up to 1000 characters")).toBeTruthy();
    expect(api.count("PATCH /modules/forms/1/messages/:id")).toBe(0);
  });

  test("a note typed just before leaving the message is saved", async () => {
    const { api } = withMessages(startState());
    renderApp("/inbox?m=1");
    const note = await screen.findByRole("textbox", { name: "Private note" });
    fireEvent.change(note, { target: { value: "Quick thought" } });
    fireEvent.click(screen.getByRole("option", { name: /John Peters/ }));
    await waitFor(() => expect(api.bodies["PATCH /modules/forms/1/messages/:id"]).toEqual([{ note: "Quick thought" }]));
  });

  test("one line per channel; a failed one has Retry", async () => {
    const s = startState();
    const deliveries: Delivery[] = [
      { channel: "email", status: "failed", attempts: 5, lastError: "dial tcp: connection refused", updatedAt: "2026-11-02T10:42:00Z", retryable: true },
      { channel: "telegram", status: "skipped", attempts: 0, lastError: "No chat id on this form", updatedAt: "2026-11-02T10:42:00Z", retryable: false },
    ];
    s.details[1]!.deliveries = deliveries;
    s.details[2]!.deliveries = [{ channel: "email", status: "sent", attempts: 1, lastError: "", updatedAt: "2026-11-02T09:16:00Z", retryable: false }];
    const { api } = withMessages(s, {
      "POST /modules/forms/1/messages/:id/deliveries/:channel/retry": () => {
        s.details[1]!.deliveries = [{ ...deliveries[0]!, status: "queued", lastError: "", updatedAt: new Date().toISOString(), retryable: false }, deliveries[1]!];
        return json({ status: "queued" });
      },
    });
    renderApp("/inbox?m=1");
    const lines = await screen.findByRole("list", { name: "Notifications" });
    expect(within(lines).getByText("E-mail not delivered: dial tcp: connection refused")).toBeTruthy();
    expect(within(lines).getByText("Telegram skipped — No chat id on this form")).toBeTruthy();
    fireEvent.click(within(lines).getByRole("button", { name: "Retry" }));
    expect(await within(lines).findByText("E-mail waiting to be sent")).toBeTruthy();
    expect(api.count("POST /modules/forms/1/messages/:id/deliveries/:channel/retry")).toBe(1);
    expect(within(lines).queryByRole("button", { name: "Retry" })).toBeNull();
    // The message is read again after the Retry, so the line follows the job.
    await waitFor(() => expect(api.count("GET /modules/forms/1/messages/:id")).toBe(2));
    expect(within(lines).getByText("E-mail waiting to be sent")).toBeTruthy();

    fireEvent.click(screen.getByRole("option", { name: /John Peters/ }));
    expect(await screen.findByText(/^E-mail sent \d\d:\d\d$/)).toBeTruthy();
  });

  test("a stuck queued line has Retry; one waiting for its next try says the last error and has none", async () => {
    const s = startState();
    // Both untouched for an hour: only the server knows which one still has a job behind it.
    const old = new Date(Date.now() - 60 * 60 * 1000).toISOString();
    s.details[1]!.deliveries = [
      { channel: "email", status: "queued", attempts: 0, lastError: "", updatedAt: old, retryable: true },
      { channel: "telegram", status: "queued", attempts: 4, lastError: "telegram down", updatedAt: old, retryable: false },
    ];
    const { api } = withMessages(s, {
      "POST /modules/forms/1/messages/:id/deliveries/:channel/retry": () => {
        s.details[1]!.deliveries = [{ ...s.details[1]!.deliveries[0]!, updatedAt: new Date().toISOString(), retryable: false }, s.details[1]!.deliveries[1]!];
        return json({ status: "queued" });
      },
    });
    renderApp("/inbox?m=1");
    const lines = await screen.findByRole("list", { name: "Notifications" });
    expect(within(lines).getByText("E-mail waiting to be sent")).toBeTruthy();
    expect(within(lines).getByText("Telegram waiting to be sent · last try: telegram down")).toBeTruthy();
    // Only the stuck one: the other waits for its next try.
    expect(within(lines).getAllByRole("button", { name: "Retry" })).toHaveLength(1);
    fireEvent.click(within(lines).getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(api.count("POST /modules/forms/1/messages/:id/deliveries/:channel/retry")).toBe(1));
    await waitFor(() => expect(within(lines).queryByRole("button", { name: "Retry" })).toBeNull());
  });

  test("a skipped line says the server's reason as it is", async () => {
    const s = startState();
    s.details[3]!.deliveries = [
      { channel: "email", status: "skipped", attempts: 0, lastError: "SMTP is not configured", updatedAt: "2026-11-02T10:42:00Z", retryable: false },
      { channel: "telegram", status: "skipped", attempts: 0, lastError: "Telegram is not configured", updatedAt: "2026-11-02T10:42:00Z", retryable: false },
    ];
    withMessages(s);
    renderApp("/inbox?m=3");
    const lines = await screen.findByRole("list", { name: "Notifications" });
    expect(within(lines).getByText("E-mail skipped — SMTP is not configured")).toBeTruthy();
    expect(within(lines).getByText("Telegram skipped — Telegram is not configured")).toBeTruthy();
  });

  test("Reply is off for a message without an e-mail address", async () => {
    withMessages(startState());
    renderApp("/inbox?m=3");
    const reply = (await screen.findByRole("button", { name: "Reply" })) as HTMLButtonElement;
    expect(reply.disabled).toBe(true);
    expect(reply.getAttribute("title")).toBe("This message has no e-mail address to reply to");
  });

  test("a long message is cut in the reply so the address stays short", async () => {
    const s = startState();
    s.details[1]!.fields = [{ key: "message", label: "Message", type: "textarea", value: "Привіт, це довге повідомлення. ".repeat(320) }];
    withMessages(s);
    const open = vi.spyOn(window, "open").mockImplementation(() => null);
    renderApp("/inbox?m=1");
    fireEvent.click(await screen.findByRole("button", { name: "Reply" }));
    const href = String(open.mock.calls[0]![0]);
    expect(href.length).toBeLessThanOrEqual(2000);
    const body = new URL(href).searchParams.get("body")!;
    expect(body).toMatch(/…$/);
    expect(body).toContain("> Message: Привіт, це довге повідомлення.");
    expect(new URL(href).searchParams.get("subject")).toBe("Re: Contact");
    open.mockRestore();
  });

  test("a short message is quoted whole", async () => {
    withMessages(startState());
    const open = vi.spyOn(window, "open").mockImplementation(() => null);
    renderApp("/inbox?m=1");
    fireEvent.click(await screen.findByRole("button", { name: "Reply" }));
    expect(new URL(String(open.mock.calls[0]![0])).searchParams.get("body")).not.toMatch(/…/);
    open.mockRestore();
  });

  test("a note grown over the limit during a save does not stay Saving…; trimmed back, it saves", async () => {
    const s = startState();
    let first!: () => void;
    const answers: string[] = [];
    const { api } = withMessages(s, {
      "PATCH /modules/forms/1/messages/:id": async (req) => {
        const { note } = (await req.json()) as { note: string };
        answers.push(note);
        if (answers.length === 1) await new Promise<void>((resolve) => (first = resolve));
        s.details[1]!.note = note;
        s.details[1]!.noteUpdatedAt = "2026-11-02T12:14:00Z";
        return json(s.details[1]);
      },
    });
    renderApp("/inbox?m=1");
    const note = await screen.findByRole("textbox", { name: "Private note" });
    fireEvent.change(note, { target: { value: "one" } });
    fireEvent.blur(note);
    await waitFor(() => expect(answers).toEqual(["one"]));
    fireEvent.change(note, { target: { value: "x".repeat(1001) } });
    fireEvent.blur(note);
    first();
    await waitFor(() => expect(screen.queryByText("Saving…")).toBeNull());
    expect(screen.queryByText(/^Saved \d\d:\d\d$/)).toBeNull();
    expect(screen.getByText("1001 / 1000")).toBeTruthy();
    expect(answers).toEqual(["one"]);
    fireEvent.change(note, { target: { value: "x".repeat(1000) } });
    fireEvent.blur(note);
    await waitFor(() => expect(answers).toEqual(["one", "x".repeat(1000)]));
    expect(await screen.findByText(/^Saved \d\d:\d\d$/)).toBeTruthy();
    expect(api.count("PATCH /modules/forms/1/messages/:id")).toBe(2);
  });

  test("a ?site= without access says so, opens the user's site and no message", async () => {
    const { api } = withMessages(startState());
    renderApp("/inbox?site=99&m=1");
    expect(await screen.findByText("You have no access to that site — site.test is open instead.")).toBeTruthy();
    expect(await screen.findByText("Choose a message")).toBeTruthy();
    expect(api.count("GET /modules/forms/1/messages/:id")).toBe(0);
    expect(screen.getAllByText("You have no access to that site — site.test is open instead.")).toHaveLength(1);
      // Messages of the site that did open still open.
    fireEvent.click(await screen.findByRole("option", { name: /John Peters/ }));
    expect(await screen.findByRole("toolbar")).toBeTruthy();
    await waitFor(() => expect(api.count("GET /modules/forms/1/messages/:id")).toBe(1));
  });

  test("note saves go one at a time and the newest text wins", async () => {
    const s = startState();
    let first!: (r: Response) => void;
    const answers: string[] = [];
    const reply = (note: string) => {
      s.details[1]!.note = note;
      s.details[1]!.noteUpdatedAt = "2026-11-02T12:14:00Z";
      return json(s.details[1]);
    };
    const { api } = withMessages(s, {
      "PATCH /modules/forms/1/messages/:id": async (req) => {
        const { note } = (await req.json()) as { note: string };
        answers.push(note);
        // The first request is held back; the next one answers at once.
        if (answers.length === 1) return new Promise<Response>((resolve) => (first = (r) => resolve(r))).then(() => reply(note));
        return reply(note);
      },
    });
    renderApp("/inbox?m=1");
    const note = await screen.findByRole("textbox", { name: "Private note" });
    fireEvent.change(note, { target: { value: "one" } });
    fireEvent.blur(note);
    await waitFor(() => expect(answers).toEqual(["one"]));
    // Newer texts while the first request is out: nothing more is sent yet.
    fireEvent.change(note, { target: { value: "one two" } });
    fireEvent.blur(note);
    fireEvent.change(note, { target: { value: "one two three" } });
    fireEvent.blur(note);
    // Blur clears the pause timer, so nothing waits on time: settle promises and the render, then look.
    await act(async () => {});
    expect(answers).toEqual(["one"]);
    expect(screen.getByText("Saving…")).toBeTruthy();
    first(new Response());
    await waitFor(() => expect(answers).toEqual(["one", "one two three"]));
    expect(await screen.findByText(/^Saved \d\d:\d\d$/)).toBeTruthy();
    expect(api.count("PATCH /modules/forms/1/messages/:id")).toBe(2);
    expect((note as HTMLTextAreaElement).value).toBe("one two three");
    // The cache holds the newest note: opening the message again shows it.
    fireEvent.click(screen.getByRole("option", { name: /John Peters/ }));
    await screen.findByRole("textbox", { name: "Private note" });
    fireEvent.click(screen.getByRole("option", { name: /Mary Koval/ }));
    expect(((await screen.findByRole("textbox", { name: "Private note" })) as HTMLTextAreaElement).value).toBe("one two three");
  });

  test("a colleague's newer note shows when the message is opened again", async () => {
    const s = startState();
    s.details[1]!.note = "Mine";
    s.details[1]!.noteUpdatedAt = "2026-11-02T09:00:00Z";
    withMessages(s);
    renderApp("/inbox?m=1");
    expect(((await screen.findByRole("textbox", { name: "Private note" })) as HTMLTextAreaElement).value).toBe("Mine");
    fireEvent.click(screen.getByRole("option", { name: /John Peters/ }));
    await screen.findByRole("link", { name: "site.test/contact" });
    // Meanwhile a colleague wrote a note on the first message.
    s.details[1]!.note = "Theirs";
    s.details[1]!.noteUpdatedAt = "2026-11-02T12:30:00Z";
    fireEvent.click(screen.getByRole("option", { name: /Mary Koval/ }));
    await waitFor(() => expect((screen.getByRole("textbox", { name: "Private note" }) as HTMLTextAreaElement).value).toBe("Theirs"));
  });

  test("a note whose save fails on leaving is not shown as saved, and a toast says so", async () => {
    const s = startState();
    s.details[1]!.note = "Old";
    s.details[1]!.noteUpdatedAt = "2026-11-02T09:00:00Z";
    withMessages(s, { "PATCH /modules/forms/1/messages/:id": () => problem(500, "internal") });
    renderApp("/inbox?m=1");
    const note = await screen.findByRole("textbox", { name: "Private note" });
    fireEvent.change(note, { target: { value: "Lost words" } });
    fireEvent.click(screen.getByRole("option", { name: /John Peters/ }));
    expect(await screen.findByText("Your note on Mary Koval’s message was not saved. Open the message and try again.")).toBeTruthy();
    fireEvent.click(screen.getByRole("option", { name: /Mary Koval/ }));
    await waitFor(() => expect((screen.getByRole("textbox", { name: "Private note" }) as HTMLTextAreaElement).value).toBe("Old"));
  });

  test("Undo is one press and leaves the message the reader has open", async () => {
    const s = startState();
    const { api } = withMessages(s);
    renderApp("/inbox?m=1");
    await screen.findByRole("toolbar");
    fireEvent.click(within(screen.getByRole("toolbar")).getByRole("button", { name: "Spam" }));
    const toast = (await screen.findByText("Moved to Spam · Mary Koval")).closest("[role=status]") as HTMLElement;
    // The reader moves on to another message before pressing Undo.
    fireEvent.click(await screen.findByRole("option", { name: /John Peters/ }));
    await waitFor(() => expect(screen.getByRole("link", { name: "site.test/contact" })).toBeTruthy());
    const undo = within(toast).getByRole("button", { name: "Undo" });
    fireEvent.click(undo);
    fireEvent.click(undo);
    await waitFor(() => expect(api.bodies["PATCH /modules/forms/1/messages/:id"]).toEqual([{ folder: "spam" }, { folder: "inbox" }]));
    await waitFor(() => expect(screen.queryByText("Moved to Spam · Mary Koval")).toBeNull());
    expect(await screen.findByRole("option", { name: /Mary Koval/ })).toBeTruthy();
    // John Peters is still the open message.
    expect(screen.getByRole("toolbar")).toBeTruthy();
    expect(screen.getByRole("option", { name: /John Peters/ }).getAttribute("aria-selected")).toBe("true");
  });

  test("a refused Retry reads the message again", async () => {
    const s = startState();
    s.details[1]!.deliveries = [{ channel: "email", status: "failed", attempts: 5, lastError: "boom", updatedAt: "2026-11-02T10:42:00Z", retryable: true }];
    const { api } = withMessages(s, {
      "POST /modules/forms/1/messages/:id/deliveries/:channel/retry": () => {
        // Meanwhile the delivery was sent.
        s.details[1]!.deliveries = [{ channel: "email", status: "sent", attempts: 6, lastError: "", updatedAt: "2026-11-02T10:50:00Z", retryable: false }];
        return problem(409, "not_failed");
      },
    });
    renderApp("/inbox?m=1");
    const lines = await screen.findByRole("list", { name: "Notifications" });
    fireEvent.click(within(lines).getByRole("button", { name: "Retry" }));
    expect(await screen.findByText(/^E-mail sent \d\d:\d\d$/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
    expect(api.count("GET /modules/forms/1/messages/:id")).toBe(2);
    // Not a connection problem: the delivery is on its way by itself.
    expect(screen.getByText("Nothing to retry: this notification was sent or is still on its way.")).toBeTruthy();
    expect(screen.queryByText("That did not work. Check your connection and try again.")).toBeNull();
  });

  test("Delete asks first, then removes the message", async () => {
    const s = startState();
    const { api } = withMessages(s);
    renderApp("/inbox?m=1");
    await screen.findByRole("toolbar");
    fireEvent.click(screen.getByRole("button", { name: "Delete…" }));
    const dialog = await screen.findByRole("dialog", { name: "Delete this message forever?" });
    expect(within(dialog).getByText("Mary Koval · Contact, with its private note. There is no trash for messages, so it can’t be brought back.")).toBeTruthy();
    // Visible outside: focus starts on Cancel.
    await waitFor(() => expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Cancel" })));
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(api.count("DELETE /modules/forms/1/messages/:id")).toBe(0);

    fireEvent.click(screen.getByRole("button", { name: "Delete…" }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete message" }));
    await waitFor(() => expect(api.count("DELETE /modules/forms/1/messages/:id")).toBe(1));
    await waitFor(() => expect(screen.queryByRole("option", { name: /Mary Koval/ })).toBeNull());
    // As after Spam: the closing of the message may come a render after the list.
    expect(await screen.findByText("Choose a message")).toBeTruthy();
    expect(s.inbox.map((r) => r.id)).toEqual([2, 3]);
  });

  test("the keys: arrows move, Enter opens, U marks unread", async () => {
    const { api } = withMessages(startState());
    renderApp("/inbox");
    const list = await screen.findByRole("listbox", { name: "Inbox" });
    await screen.findByRole("option", { name: /Olha Melnyk/ });
    expect(list.getAttribute("aria-activedescendant")).toBe("inbox-row-1");
    fireEvent.keyDown(list, { key: "ArrowDown" });
    fireEvent.keyDown(list, { key: "ArrowDown" });
    expect(list.getAttribute("aria-activedescendant")).toBe("inbox-row-3");
    fireEvent.keyDown(list, { key: "ArrowDown" });
    expect(list.getAttribute("aria-activedescendant")).toBe("inbox-row-3");
    fireEvent.keyDown(list, { key: "ArrowUp" });
    expect(list.getAttribute("aria-activedescendant")).toBe("inbox-row-2");
    // Moving opens nothing.
    expect(api.count("GET /modules/forms/1/messages/:id")).toBe(0);
    fireEvent.keyDown(list, { key: "Enter" });
    expect(await screen.findByRole("toolbar")).toBeTruthy();
    expect(api.count("GET /modules/forms/1/messages/:id")).toBe(1);

    fireEvent.keyDown(list, { key: "u" });
    await waitFor(() => expect(api.bodies["PATCH /modules/forms/1/messages/:id"]).toEqual([{ read: false }]));
    await waitFor(() => expect(within(screen.getByRole("option", { name: /John Peters/ })).getByRole("img", { name: "Unread" })).toBeTruthy());
  });

  test("a form's folders list only its messages", async () => {
    withMessages(startState());
    renderApp("/inbox");
    const nav = await screen.findByRole("navigation", { name: "Folders" });
    await screen.findByRole("option", { name: /Olha Melnyk/ });
    fireEvent.click(within(nav).getByRole("button", { name: /^Quote/ }));
    await waitFor(() => expect(within(screen.getByRole("listbox", { name: "Inbox" })).getAllByRole("option")).toHaveLength(1));
    expect(screen.getByRole("option", { name: /John Peters/ })).toBeTruthy();
  });

  test("a form filters the picked status", async () => {
    withMessages(startState());
    const { router } = renderApp("/inbox");
    const nav = await screen.findByRole("navigation", { name: "Folders" });
    fireEvent.click(within(nav).getByRole("button", { name: /^Spam/ }));
    await waitFor(() => expect(router.state.location.search).toBe("?folder=spam"));
    fireEvent.click(within(nav).getByRole("button", { name: /^Contact/ }));
    await waitFor(() => expect(router.state.location.search).toBe("?folder=spam&form=1"));
    expect(within(nav).getByRole("button", { name: /^Spam/ }).textContent).toBe("Spam2");
    await waitFor(() => expect(within(screen.getByRole("listbox", { name: "Spam" })).getAllByRole("option")).toHaveLength(2));
    // Quote has no spam: picking it keeps Spam and empties the list.
    fireEvent.click(within(nav).getByRole("button", { name: /^Quote/ }));
    await waitFor(() => expect(router.state.location.search).toBe("?folder=spam&form=2"));
    await waitFor(() => expect(screen.queryAllByRole("option", { name: /Best SEO Agency/ })).toHaveLength(0));
  });

  test("Empty spam asks with the count, then empties the folder", async () => {
    const s = startState();
    const { api } = withMessages(s);
    renderApp("/inbox?folder=spam");
    expect(await screen.findByRole("listbox", { name: "Spam" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Empty spam" }));
    const dialog = await screen.findByRole("dialog", { name: "Empty spam?" });
    expect(within(dialog).getByText("Delete 2 spam messages of all forms for good? They can’t be brought back.")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(api.bodies["POST /modules/forms/1/spam/empty"]).toEqual([{ form: 0 }]));
    expect(await screen.findByText("Deleted 2 spam messages")).toBeTruthy();
    expect(await screen.findByText("No spam")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Empty spam" })).toBeNull();
  });

  test("Empty spam of a form names the form and sends its id", async () => {
    const s = startState();
    s.spam.push(row({ id: 13, formId: 2, formName: "Quote", sender: "Spammer", spamReason: "Too fast" }));
    const { api } = withMessages(s);
    renderApp("/inbox?folder=spam&form=1");
    expect(await screen.findByRole("listbox", { name: "Spam" })).toBeTruthy();
    fireEvent.click(await screen.findByRole("button", { name: "Empty spam" }));
    const dialog = await screen.findByRole("dialog", { name: "Empty spam?" });
    expect(within(dialog).getByText("Delete 2 spam messages of Contact for good? They can’t be brought back.")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(api.bodies["POST /modules/forms/1/spam/empty"]).toEqual([{ form: 1 }]));
    expect(s.spam.map((r) => r.id)).toEqual([13]);
  });

  test("Empty spam of one message says so in the singular, and Cancel deletes nothing", async () => {
    const s = startState();
    s.spam = s.spam.slice(0, 1);
    const { api } = withMessages(s);
    renderApp("/inbox?folder=spam");
    fireEvent.click(await screen.findByRole("button", { name: "Empty spam" }));
    const dialog = await screen.findByRole("dialog", { name: "Empty spam?" });
    expect(within(dialog).getByText("Delete 1 spam message of all forms for good? It can’t be brought back.")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(api.count("POST /modules/forms/1/spam/empty")).toBe(0);
  });

  test("Empty spam is not in the Inbox", async () => {
    withMessages(startState());
    renderApp("/inbox");
    expect(await screen.findByRole("listbox", { name: "Inbox" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Empty spam" })).toBeNull();
  });

  test("Export offers two CSVs of the folder and form", async () => {
    withMessages(startState());
    const clicked: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      clicked.push(this.getAttribute("href") ?? "");
    });
    renderApp("/inbox?form=1");
    expect(await screen.findByRole("listbox", { name: "Inbox" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Export" }));
    expect(screen.getByRole("menuitem", { name: "CSV" })).toBeTruthy();
    fireEvent.click(screen.getByRole("menuitem", { name: "CSV for Excel (semicolon)" }));
    expect(clicked).toEqual(["/api/v1/modules/forms/1/messages.csv?folder=inbox&form=1&sep=semicolon"]);
    vi.restoreAllMocks();
  });

  test("Export of all spam uses the folder and no form", async () => {
    withMessages(startState());
    const clicked: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      clicked.push(this.getAttribute("href") ?? "");
    });
    renderApp("/inbox?folder=spam");
    expect(await screen.findByRole("listbox", { name: "Spam" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Export" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "CSV" }));
    expect(clicked).toEqual(["/api/v1/modules/forms/1/messages.csv?folder=spam&sep=comma"]);
    vi.restoreAllMocks();
  });

  test("Export is off while the folder is empty", async () => {
    const s = startState();
    s.inbox = [];
    withMessages(s);
    renderApp("/inbox");
    expect(await screen.findByText("No messages")).toBeTruthy();
    expect((screen.getByRole("button", { name: "Export" }) as HTMLButtonElement).disabled).toBe(true);
  });

  test("an empty inbox points at Spam", async () => {
    const s = startState();
    s.inbox = [];
    withMessages(s);
    renderApp("/inbox");
    expect(await screen.findByText("No messages")).toBeTruthy();
    expect(
      screen.getByText("When someone sends a form on site.test, the message lands here. Spam is sorted out on its own — check the Spam folder now and then."),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Open Spam · 2" }));
    expect(await screen.findByRole("listbox", { name: "Spam" })).toBeTruthy();
  });

  test("loading and failed lists", async () => {
    const s = startState();
    setup(s);
    let fail = true;
    const inner = globalThis.fetch as unknown as (r: Request) => Promise<Response>;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (req: Request) => {
        const path = new URL(req.url).pathname;
        if (path.endsWith("/messages") && fail) return problem(503, "unavailable");
        return inner(req);
      }),
    );
    renderApp("/inbox");
    expect(await screen.findByText("Loading messages…")).toBeTruthy();
    expect(await screen.findByText("Couldn’t load the inbox", {}, { timeout: 5000 })).toBeTruthy();
    expect(screen.getByText("The server didn’t answer. Messages are kept on the server — nothing is lost.")).toBeTruthy();
    fail = false;
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("option", { name: /Mary Koval/ })).toBeTruthy();
  });

  test("nothing opened says what to do", async () => {
    withMessages(startState());
    renderApp("/inbox");
    expect(await screen.findByText("Choose a message")).toBeTruthy();
    expect(screen.getByText("Opening a message marks it read.")).toBeTruthy();
  });
});
