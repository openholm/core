import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { manifestOf, meOf, sectionIn } from "../test/fixtures";
import { json, mockApi, noContent } from "../test/mockApi";
import { setPhone } from "../test/phone";
import { renderApp } from "../test/renderApp";

type Field = { key: string; label: string; type: string; value: string };

// Two messages in the Inbox and one in Spam.
const senders: Record<number, { sender: string; email: string; folder: "inbox" | "spam"; fields: Field[] }> = {
  1: {
    sender: "Mary Koval",
    email: "mary@example.com",
    folder: "inbox",
    fields: [
      { key: "phone", label: "Phone", type: "phone", value: "+380 (00) 000-00-00" },
      { key: "mail", label: "E-mail", type: "email", value: "mary@example.com" },
      { key: "text", label: "Message", type: "textarea", value: "Call 050" },
    ],
  },
  7: { sender: "Olha Melnyk", email: "", folder: "inbox", fields: [{ key: "text", label: "Message", type: "textarea", value: "Hello" }] },
  8: { sender: "Ivan Bondar", email: "", folder: "inbox", fields: [{ key: "phone", label: "Phone", type: "phone", value: "050 111 22 33" }] },
  11: { sender: "Best SEO", email: "seo@example.com", folder: "spam", fields: [] },
};

function serve() {
  const ids = Object.keys(senders).map(Number);
  const row = (id: number) => ({ id, formId: 1, formName: "Contact", sender: senders[id]!.sender, email: senders[id]!.email, snippet: "", createdAt: "2026-11-02T10:42:00Z", read: false, spamReason: "" });
  const detail = (id: number) => ({ ...row(id), read: true, folder: senders[id]!.folder, locale: "en", pagePath: "", pageUrl: "", fields: senders[id]!.fields, deliveries: [], note: "", noteUpdatedAt: "", noteUpdatedBy: "" });
  const m = manifestOf(1);
  sectionIn(m, "messages").items.push({ id: "inbox", label: "Inbox", route: "/inbox" });
  const routes: Parameters<typeof mockApi>[0] = {
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(m),
    "GET /sites/1/counts": () => json({ inboxUnread: 2, scheduledFailed: 0 }),
    "GET /modules/forms/1/folders": () => json({ all: { inbox: 3, unread: 2, archive: 0, spam: 1 }, forms: [{ id: 1, name: "Contact", inbox: 3, unread: 2, archive: 0, spam: 1 }], blocked: 0 }),
    "GET /modules/forms/1/messages": (req) => {
      const folder = new URL(req.url).searchParams.get("folder") === "spam" ? "spam" : "inbox";
      return json({ messages: ids.filter((id) => senders[id]!.folder === folder).map(row), next: "" });
    },
  };
  for (const id of ids) {
    routes[`GET /modules/forms/1/messages/${id}`] = () => json(detail(id));
    routes[`PATCH /modules/forms/1/messages/${id}`] = async (req) => json({ ...detail(id), ...((await req.clone().json()) as object) });
    routes[`DELETE /modules/forms/1/messages/${id}`] = () => noContent();
  }
  return mockApi(routes);
}

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  setPhone(true);
  window.scrollTo = vi.fn() as typeof window.scrollTo;
});
afterEach(() => vi.unstubAllGlobals());

const listbox = () => screen.queryByRole("listbox", { name: "Inbox" });
const openMary = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.click(await screen.findByRole("option", { name: /Mary Koval/ }));
  await screen.findByRole("heading", { name: "Contact" });
};

describe("inbox on a phone", () => {
  it("opening a message shows it alone; Back returns to the list where it was", async () => {
    serve();
    const { router } = renderApp("/inbox");
    const user = userEvent.setup();
    await screen.findByRole("option", { name: /Mary Koval/ });
    expect(screen.queryByText("Choose a message")).toBeNull();
    Object.defineProperty(window, "scrollY", { value: 640, configurable: true });
    await openMary(user);
    expect(router.state.location.search).toBe("?m=1");
    expect(listbox()).toBeNull();
    expect(screen.queryByRole("navigation", { name: "Sections" })).toBeNull();
    await act(() => router.navigate(-1));
    await waitFor(() => expect(listbox()).toBeTruthy());
    expect(router.state.location.search).toBe("");
    expect(window.scrollTo).toHaveBeenLastCalledWith(0, 640);
    Object.defineProperty(window, "scrollY", { value: 0, configurable: true });
  });

  it("the arrow does the same, and one Back leaves the Inbox afterwards", async () => {
    serve();
    const { router } = renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: /Inbox/ }));
    await openMary(user);
    await user.click(screen.getByRole("button", { name: "Back" }));
    await waitFor(() => expect(listbox()).toBeTruthy());
    await act(() => router.navigate(-1));
    expect(router.state.location.pathname).toBe("/c/pages");
  });

  it("a message opened from the e-mail's address: the arrow goes to the list", async () => {
    serve();
    const { router } = renderApp("/inbox?m=7");
    const user = userEvent.setup();
    await screen.findByRole("heading", { name: "Contact" });
    await user.click(screen.getByRole("button", { name: "Back" }));
    await waitFor(() => expect(listbox()).toBeTruthy());
    expect(router.state.location.pathname + router.state.location.search).toBe("/inbox");
  });

  it("Reply and Call: both, one, or no bar, by what the message has", async () => {
    serve();
    const first = renderApp("/inbox?m=1");
    expect((await screen.findByRole("link", { name: "Call" })).getAttribute("href")).toBe("tel:+380000000000");
    expect(screen.getByRole("button", { name: "Reply" })).toBeTruthy();
    first.unmount();
    const second = renderApp("/inbox?m=8");
    expect(await screen.findByRole("link", { name: "Call" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Reply" })).toBeNull();
    second.unmount();
    renderApp("/inbox?m=7");
    await screen.findByRole("heading", { name: "Contact" });
    expect(screen.queryByRole("button", { name: "Reply" })).toBeNull();
    expect(screen.queryByRole("link", { name: "Call" })).toBeNull();
  });

  it("⋯ holds Mark unread, Archive, Spam and Delete; Spam goes back to the list once", async () => {
    const api = serve();
    const { router } = renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: /Inbox/ }));
    await openMary(user);
    await user.click(screen.getByRole("button", { name: "More actions" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Mark unread", "Archive", "Spam", "Delete…"]);
    await user.click(screen.getByRole("menuitem", { name: "Spam" }));
    await waitFor(() => expect(listbox()).toBeTruthy());
    expect(api.bodies["PATCH /modules/forms/1/messages/1"]).toEqual([{ folder: "spam" }]);
    expect(router.state.location.pathname).toBe("/inbox");
  });

  it("in Spam the bottom button is Not spam", async () => {
    serve();
    renderApp("/inbox?folder=spam&m=11");
    const user = userEvent.setup();
    expect(await screen.findByRole("button", { name: "Not spam" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Reply" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "More actions" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Delete…"]);
  });

  it("Export and Empty spam are in the list's ⋯", async () => {
    serve();
    renderApp("/inbox?folder=spam");
    const user = userEvent.setup();
    await screen.findByRole("option", { name: /Best SEO/ });
    expect(screen.queryByRole("button", { name: "Export" })).toBeNull();
    await user.click(await screen.findByRole("button", { name: "More actions" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Export · CSV", "Export · CSV for Excel (semicolon)", "Empty spam"]);
  });
});

describe("messages on every width", () => {
  it("phone and e-mail values are links, other text is not", async () => {
    setPhone(false);
    serve();
    renderApp("/inbox?m=1");
    expect((await screen.findByRole("link", { name: "+380 (00) 000-00-00" })).getAttribute("href")).toBe("tel:+380000000000");
    expect(screen.getByRole("link", { name: "mary@example.com" }).getAttribute("href")).toBe("mailto:mary@example.com");
    expect(within(screen.getByText("Call 050").closest("dd")!).queryByRole("link")).toBeNull();
  });

  it("above 720 px opening a message replaces the address", async () => {
    setPhone(false);
    serve();
    const { router } = renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Inbox" }));
    await openMary(user);
    expect(listbox()).toBeTruthy();
    await act(() => router.navigate(-1));
    expect(router.state.location.pathname).toBe("/c/pages");
  });
});
