import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { manifestOf, meOf } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { setPhone } from "../test/phone";
import { renderApp } from "../test/renderApp";
import type { FormDetail, FormList } from "./api";
import { keyFrom } from "./draft";

// The forms module over a small in-memory server: one form "Order" with a locked key, two site languages.
function detailOf(over: Partial<FormDetail> = {}): FormDetail {
  return {
    id: 1,
    name: "Order",
    version: "v1",
    fields: [
      { key: "name", type: "text", required: true, texts: { en: { label: "Name" }, uk: { label: "Ім’я" } } },
      {
        key: "budget",
        type: "select",
        required: false,
        options: [
          { id: "small", labels: { en: "Small", uk: "Малий" } },
          { id: "large", labels: { en: "Large" } },
        ],
        // "de" is not a language of the site any more.
        texts: { en: { label: "Budget" }, de: { label: "Budget (de)" } },
      },
      { key: "deadline", type: "date", required: false, texts: { en: { label: "Deadline" }, uk: { label: "Терміни" } } },
      { key: "project", type: "textarea", required: true, texts: { en: { label: "Project" } } },
    ],
    texts: { en: { button: "Send request", success: "Thanks" }, uk: { button: "Надіслати" } },
    notifyEmails: ["me@site.test"],
    telegramChatId: "123456789",
    lockedKeys: ["name", "budget"],
    usedOn: [{ id: "e1", type: "pages.page", locale: "en", slug: "hire", title: "Hire me" }],
    mail: true,
    telegram: true,
    locales: ["en", "uk"],
    ...over,
  };
}

function listOf(over: Partial<FormList> = {}): FormList {
  return {
    mail: false,
    telegram: true,
    forms: [
      { id: 1, name: "Order", fields: 4, fieldLabels: ["Name", "Budget", "Deadline", "Project"], messages: 12, unread: 1, notifyEmails: ["me@site.test"], telegramChatId: "123", usedOn: [{ id: "e1", type: "pages.page", locale: "en", slug: "hire", title: "Hire me" }] },
      { id: 2, name: "Newsletter", fields: 1, fieldLabels: ["E-mail"], messages: 0, unread: 0, notifyEmails: [], telegramChatId: "", usedOn: [] },
    ],
    ...over,
  };
}

interface Server {
  form: FormDetail;
  list: FormList;
  put?: (body: Record<string, unknown>) => Response;
  del?: () => Response;
  test?: () => Response;
  create?: (body: Record<string, unknown>) => Response;
}

function setup(over: Partial<Server> = {}, items = ["forms"]) {
  const s: Server = { form: detailOf(), list: listOf(), ...over };
  const manifest = () => {
    const m = manifestOf(1, true);
    for (const id of items) m.sections[0]!.items.push({ id, label: "Forms", route: "/forms" } as never);
    return m;
  };
  const api = mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(manifest()),
    // No "GET /sites/1/locales": the editor of a user with only forms.manage must not need it.
    "GET /modules/forms/1/forms": () => json(s.list),
    "POST /modules/forms/1/forms": async (req) => (s.create ? s.create((await req.clone().json()) as Record<string, unknown>) : json(detailOf({ id: 7, name: "New" }), 201)),
    "GET /modules/forms/1/forms/1": () => json(s.form),
    "PUT /modules/forms/1/forms/1": async (req) => {
      const body = (await req.clone().json()) as Record<string, unknown>;
      if (s.put) return s.put(body);
      s.form = { ...s.form, ...(body as object), notifyEmails: (body.notifyEmails as string[]) ?? [], version: "v2" } as FormDetail;
      return json(s.form);
    },
    "DELETE /modules/forms/1/forms/1": () => (s.del ? s.del() : json({ usedOn: [] })),
    "POST /modules/forms/1/forms/1/test": () => (s.test ? s.test() : json({ email: "sent", telegram: "sent" })),
    "GET /modules/forms/1/forms/7": () => json(detailOf({ id: 7, name: "New" })),
  });
  return { api, s };
}

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

const field = (name: RegExp | string) => screen.getByRole("button", { name });

describe("forms list", () => {
  test("columns, counts and the orange chips", async () => {
    setup();
    renderApp("/forms");
    await screen.findByRole("link", { name: "Order" });
    const table = screen.getByRole("table", { name: "Forms" });
    expect(within(table).getAllByRole("columnheader").map((h) => h.textContent)).toEqual(["Name", "Fields", "Messages", "Notify", "Used on"]);
    const rows = within(table).getAllByRole("row");
    const order = within(rows[1]!);
    expect(order.getByRole("link", { name: "Order" }).getAttribute("href")).toBe("/forms/1");
    expect(order.getByText("Name, Budget, Deadline, Project")).toBeTruthy();
    expect(rows[1]!.textContent).toContain("12 · 1 unread");
    // The installation has no SMTP: the e-mail chip says so; Telegram is fine.
    expect(order.getByText("E-mail · SMTP not configured")).toBeTruthy();
    expect(order.getByText("Telegram")).toBeTruthy();
    expect(order.getByText("/hire")).toBeTruthy();
    const news = within(rows[2]!);
    expect(news.getByText("E-mail")).toBeTruthy();
    expect(news.getByText("Not on any page")).toBeTruthy();
    expect(rows[2]!.textContent).toContain("—");
  });

  test("a screen the manifest does not list is not found", async () => {
    setup({}, []);
    renderApp("/forms");
    expect(await screen.findByText("Page not found")).toBeTruthy();
  });

  test("New form… asks a name and a preset, then opens the editor", async () => {
    const { api } = setup();
    renderApp("/forms");
    fireEvent.click(await screen.findByRole("button", { name: "New form…" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getAllByRole("radio").map((r) => r.textContent)).toEqual(["Contact", "Order", "Blank"]);
    expect(within(dialog).getByText("Name, E-mail, Message.")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("radio", { name: "Order" }));
    expect(within(dialog).getByText("Name, E-mail, Budget, Deadline, Project.")).toBeTruthy();
    fireEvent.change(within(dialog).getByLabelText("Name"), { target: { value: "Hire" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create form" }));
    await waitFor(() => expect(api.bodies["POST /modules/forms/1/forms"]).toEqual([{ name: "Hire", preset: "order" }]));
    expect(await screen.findByRole("heading", { name: "Fields" })).toBeTruthy();
    expect(api.count("GET /modules/forms/1/forms/7")).toBe(1);
  });

  test("a name that is taken is said at the name", async () => {
    setup({ create: () => problem(422, "invalid_form", { errors: [{ location: "/name", message: "A form with this name already exists" }] }) });
    renderApp("/forms");
    fireEvent.click(await screen.findByRole("button", { name: "New form…" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("Name"), { target: { value: "Order" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create form" }));
    expect(await within(dialog).findByText("A form with this name already exists")).toBeTruthy();
  });
});

describe("form editor", () => {
  test("rows show label, type, required and the limit; the switcher counts missing texts of site languages only", async () => {
    const { api } = setup();
    renderApp("/forms/1");
    expect(await screen.findByRole("heading", { name: "Fields" })).toBeTruthy();
    expect(field(/^Name · short text · required$/)).toBeTruthy();
    expect(field(/^Budget · one of a set$/)).toBeTruthy();
    expect(field(/^Deadline · date$/)).toBeTruthy();
    expect(field(/^Project · long text · required · ≤ 3000$/)).toBeTruthy();
    // uk lacks: the Budget label, the "Large" option, the Project label and the success text. "de" is not counted.
    const switcher = screen.getByRole("radiogroup", { name: "Language of the texts" });
    expect(within(switcher).getAllByRole("radio").map((r) => r.textContent)).toEqual(["EN", "UK · 4 missing"]);
    // The languages come with the form: nothing asks the language settings.
    expect(api.calls.some((c) => c.includes("/locales"))).toBe(false);
  });

  test("switching the language changes only the texts", async () => {
    setup();
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("radio", { name: "UK · 4 missing" }));
    expect(field(/^Ім’я · short text · required$/)).toBeTruthy();
    // A missing label falls back to the main language.
    expect(field(/^Budget · one of a set$/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Field" })).toBeNull();
    expect(screen.queryByTestId("handle-0")).toBeNull();
    fireEvent.click(field(/^Budget/));
    expect(screen.getByLabelText("Label (UK)")).toBeTruthy();
    expect(screen.getByLabelText("Option 1 (UK)")).toBeTruthy();
    expect(screen.queryByLabelText("Type")).toBeNull();
    expect(screen.queryByLabelText("Key")).toBeNull();
    expect(screen.queryByRole("button", { name: "Remove field" })).toBeNull();
    fireEvent.change(screen.getByLabelText("Label (UK)"), { target: { value: "Бюджет" } });
    await waitFor(() => expect(screen.getByRole("radio", { name: "UK · 3 missing" })).toBeTruthy());
    expect(screen.getByLabelText("Button text (UK)")).toHaveProperty("value", "Надіслати");
  });

  test("a row opens to edit label, type, options, help, placeholder, required, limits and key", async () => {
    setup();
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("button", { name: /^Project/ }));
    expect(screen.getByLabelText("Label (EN)")).toHaveProperty("value", "Project");
    expect((screen.getByLabelText("Type") as HTMLSelectElement).value).toBe("textarea");
    expect(screen.getByLabelText("Longest answer")).toBeTruthy();
    expect(screen.getByLabelText("Help text (EN)")).toBeTruthy();
    expect(screen.getByLabelText("Placeholder (EN)")).toBeTruthy();
    expect(screen.getByRole("checkbox", { name: "required" })).toHaveProperty("checked", true);
    // "project" is in no message yet.
    expect(screen.getByLabelText("Key")).toHaveProperty("disabled", false);
    fireEvent.change(screen.getByLabelText("Longest answer"), { target: { value: "500" } });
    expect(field(/^Project · long text · required · ≤ 500$/)).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Type"), { target: { value: "number" } });
    expect(screen.getByLabelText("Smallest")).toBeTruthy();
    expect(screen.getByLabelText("Step")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Type"), { target: { value: "radio" } });
    expect(screen.getByText("No options yet.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Option" }));
    fireEvent.change(screen.getByLabelText("Option 1 (EN)"), { target: { value: "Yes" } });
    expect(screen.getByLabelText("Option 1 (EN)")).toHaveProperty("value", "Yes");
  });

  test("the key is disabled with its help when a message holds it", async () => {
    setup();
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("button", { name: /^Name/ }));
    const key = screen.getByLabelText("Key");
    expect(key).toHaveProperty("disabled", true);
    expect(key).toHaveProperty("value", "name");
    expect(screen.getByText("Fixed after the first message")).toBeTruthy();
  });

  test("a new field's key follows its label until the key is typed", async () => {
    setup();
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("button", { name: "Field" }));
    fireEvent.change(screen.getByLabelText("Label (EN)"), { target: { value: "Phone number" } });
    expect(screen.getByLabelText("Key")).toHaveProperty("value", "phone_number");
    fireEvent.change(screen.getByLabelText("Key"), { target: { value: "tel" } });
    fireEvent.change(screen.getByLabelText("Label (EN)"), { target: { value: "Phone" } });
    expect(screen.getByLabelText("Key")).toHaveProperty("value", "tel");
  });

  test("a phone has no drag handles, only the arrows", async () => {
    setPhone(true);
    setup();
    renderApp("/forms/1");
    await screen.findByRole("heading", { name: "Fields" });
    expect(screen.queryAllByTestId(/^handle-/)).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", { name: "Move Name down" }));
    expect(field(/^Budget/).compareDocumentPosition(field(/^Name/)) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  test("dragging a row, or its arrows, reorders; the save carries the order", async () => {
    const { api } = setup();
    renderApp("/forms/1");
    await screen.findByRole("heading", { name: "Fields" });
    const rows = () => screen.getAllByRole("listitem").filter((li) => li.querySelector("[data-testid^=handle-]"));
    const names = () => rows().map((r) => within(r).getAllByRole("button")[0]!.querySelector("b")?.textContent);
    expect(names()).toEqual(["Name", "Budget", "Deadline", "Project"]);
    // Project is dragged above Budget.
    fireEvent.dragStart(screen.getByTestId("handle-3"));
    fireEvent.dragOver(rows()[1]!);
    fireEvent.drop(rows()[1]!);
    expect(names()).toEqual(["Name", "Project", "Budget", "Deadline"]);
    fireEvent.click(screen.getByRole("button", { name: "Move Name down" }));
    expect(names()).toEqual(["Project", "Name", "Budget", "Deadline"]);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.bodies["PUT /modules/forms/1/forms/1"]).toHaveLength(1));
    const body = api.bodies["PUT /modules/forms/1/forms/1"]![0] as { fields: { key: string }[] };
    expect(body.fields.map((f) => f.key)).toEqual(["project", "name", "budget", "deadline"]);
  });

  test("the save sends prevKey for loaded fields only, required and option ids, and no texts of languages the site lost", async () => {
    const { api } = setup();
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("button", { name: "Field" }));
    fireEvent.change(screen.getByLabelText("Label (EN)"), { target: { value: "Phone" } });
    fireEvent.change(screen.getByLabelText("Type"), { target: { value: "phone" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.bodies["PUT /modules/forms/1/forms/1"]).toHaveLength(1));
    const body = api.bodies["PUT /modules/forms/1/forms/1"]![0] as {
      version: string;
      fields: { key: string; prevKey?: string; required: boolean; options?: { id: string; labels: Record<string, string> }[]; texts: Record<string, unknown> }[];
    };
    expect(body.version).toBe("v1");
    expect(body.fields.map((f) => [f.key, f.prevKey, f.required])).toEqual([
      ["name", "name", true],
      ["budget", "budget", false],
      ["deadline", "deadline", false],
      ["project", "project", true],
      ["phone", undefined, false],
    ]);
    const budget = body.fields[1]!;
    expect(budget.options).toEqual([
      { id: "small", labels: { en: "Small", uk: "Малий" } },
      { id: "large", labels: { en: "Large" } },
    ]);
    expect(Object.keys(budget.texts)).toEqual(["en"]);
    // Not sent for a type that has none.
    expect(body.fields[0]).not.toHaveProperty("options");
    expect(body.fields[0]).not.toHaveProperty("maxLength");
    expect(await screen.findByText("Form saved")).toBeTruthy();
    // The saved fields are the loaded ones now.
    // Its row stayed open; its key is still free to change.
    expect(await screen.findByLabelText("Key")).toHaveProperty("disabled", false);
  });

  test("the notify card: e-mail chips (at most 5), the SMTP line, the chat id", async () => {
    setup({ form: detailOf({ mail: false, notifyEmails: ["a@x.dev", "b@x.dev", "c@x.dev", "d@x.dev"] }) });
    renderApp("/forms/1");
    const card = within(await screen.findByRole("region", { name: "Notify" }));
    expect(card.getAllByRole("listitem").map((li) => li.textContent)).toEqual(["a@x.dev", "b@x.dev", "c@x.dev", "d@x.dev"]);
    expect(card.getByText("SMTP is not configured on this installation — messages still land in Inbox.")).toBeTruthy();
    expect(card.getByLabelText("Telegram chat id")).toHaveProperty("value", "123456789");
    const add = card.getByLabelText("Add an address");
    fireEvent.change(add, { target: { value: "nope" } });
    fireEvent.keyDown(add, { key: "Enter" });
    expect(card.getByText("Enter a valid e-mail address")).toBeTruthy();
    fireEvent.change(add, { target: { value: "e@x.dev" } });
    fireEvent.keyDown(add, { key: "Enter" });
    expect(card.getAllByRole("listitem")).toHaveLength(5);
    expect(card.getByLabelText("Add an address")).toHaveProperty("disabled", true);
    expect(card.getByText("At most 5 addresses.")).toBeTruthy();
    fireEvent.click(card.getByRole("button", { name: "Remove a@x.dev" }));
    expect(card.getAllByRole("listitem")).toHaveLength(4);
  });

  test("Send a test shows each channel; it is offered on what is saved", async () => {
    setup({ test: () => json({ email: "skipped: SMTP is not configured", telegram: "error: chat not found" }) });
    renderApp("/forms/1");
    const card = within(await screen.findByRole("region", { name: "Notify" }));
    fireEvent.click(card.getByRole("button", { name: "Send a test" }));
    expect(await card.findByText("E-mail skipped — SMTP is not configured")).toBeTruthy();
    expect(card.getByText("Telegram not delivered: chat not found")).toBeTruthy();
    fireEvent.change(card.getByLabelText("Telegram chat id"), { target: { value: "5" } });
    expect(card.getByRole("button", { name: "Send a test" })).toHaveProperty("disabled", true);
    expect(card.getByText("Save first — the test goes to the saved recipients.")).toBeTruthy();
  });

  test("the spam card lists the four checks and has nothing to switch; used on lists the pages", async () => {
    setup();
    renderApp("/forms/1");
    const spam = within(await screen.findByRole("region", { name: "Spam protection" }));
    expect(spam.getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      "Hidden field — robots fill every field",
      "Too fast — sent under 3 s after the page opened",
      "Too many from one address — over 3 in 10 min",
      "Mostly links — more than 2 links",
    ]);
    expect(spam.queryByRole("switch")).toBeNull();
    expect(spam.queryByRole("checkbox")).toBeNull();
    const used = within(screen.getByRole("region", { name: "Used on" }));
    expect(used.getByRole("link", { name: "Hire me" }).getAttribute("href")).toBe("/c/pages.page/e1");
  });

  test("a form on no page says so", async () => {
    setup({ form: detailOf({ usedOn: [] }) });
    renderApp("/forms/1");
    expect(within(await screen.findByRole("region", { name: "Used on" })).getByText("Not on any page")).toBeTruthy();
  });

  test("a refused save marks the field and opens its row", async () => {
    setup({ put: () => problem(422, "invalid_form", { errors: [{ location: "/fields/3/texts/en/label", message: "Give the field a label in the site's main language" }, { location: "/notifyEmails/0", message: "Enter a valid e-mail address" }] }) });
    renderApp("/forms/1");
    fireEvent.change(await screen.findByLabelText("Name"), { target: { value: "Order 2" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("2 problems.")).toBeTruthy();
    expect(screen.getByText("Give the field a label in the site's main language")).toBeTruthy();
    expect(screen.getByText("Needs a fix")).toBeTruthy();
    expect(screen.getAllByText("Enter a valid e-mail address").length).toBeGreaterThan(0);
  });

  test("a stale save shows the conflict banner: Keep mine saves on the new version, Reload drops the edits", async () => {
    let n = 0;
    const { s, api } = setup({
      put: () => {
        n++;
        return n === 1 ? problem(409, "conflict") : json({ ...detailOf(), version: "v3" });
      },
    });
    renderApp("/forms/1");
    fireEvent.change(await screen.findByLabelText("Name"), { target: { value: "Order 2" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Someone changed this form")).toBeTruthy();
    // They renamed the "project" field meanwhile: mine no longer names the key it was loaded with.
    s.form = { ...s.form, version: "v2", name: "Order by them", fields: s.form.fields.map((f) => (f.key === "project" ? { ...f, key: "brief" } : f)) };
    fireEvent.click(screen.getByRole("button", { name: "Keep mine" }));
    // Keep mine saves at once, over the new version.
    await waitFor(() => expect(screen.getByText("Form saved")).toBeTruthy());
    expect(screen.queryByText("Someone changed this form")).toBeNull();
    expect(api.count("PUT /modules/forms/1/forms/1")).toBe(2);
    const body = api.bodies["PUT /modules/forms/1/forms/1"]![1] as { name: string; version: string; fields: { key: string; prevKey?: string }[] };
    expect(body.name).toBe("Order 2");
    expect(body.version).toBe("v2");
    expect(body.fields.map((f) => [f.key, f.prevKey])).toEqual([
      ["name", "name"],
      ["budget", "budget"],
      ["deadline", "deadline"],
      ["project", undefined],
    ]);

    // Reload: the edits go, the server's form shows.
    n = 0;
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Mine again" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByText("Someone changed this form");
    s.form = { ...s.form, version: "v9", name: "Order by them" };
    fireEvent.click(screen.getByRole("button", { name: "Reload" }));
    await waitFor(() => expect(screen.getByLabelText("Name")).toHaveProperty("value", "Order by them"));
    expect(screen.queryByText("Someone changed this form")).toBeNull();
  });

  test("Delete… with messages says how many, and keeps the form", async () => {
    setup({ del: () => problem(409, "has_messages", { messages: 3 }) }, ["forms", "inbox"]);
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("button", { name: "Delete…" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/It is on 1 published page: its form block will show nothing/)).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete form" }));
    expect(await screen.findByText("3 messages in Inbox and Archive — delete them first")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Open Inbox" }).getAttribute("href")).toBe("/inbox?form=1");
    expect(screen.getByRole("heading", { name: "Fields" })).toBeTruthy();
  });

  test("Delete… with messages offers no Inbox link to someone without the Inbox", async () => {
    setup({ del: () => problem(409, "has_messages", { messages: 3 }), form: detailOf({ usedOn: [] }) });
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("button", { name: "Delete…" }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete form" }));
    expect(await screen.findByText("3 messages in Inbox and Archive — delete them first")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "Open Inbox" })).toBeNull();
  });

  test("the toast counts pages: 2 pages", async () => {
    const page = (id: string) => ({ id, type: "pages.page", locale: "en", slug: id, title: id });
    setup({ form: detailOf({ usedOn: [page("a"), page("b")] }), del: () => json({ usedOn: [page("a"), page("b")] }) });
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("button", { name: "Delete…" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/It is on 2 published pages: their form block/)).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete form" }));
    expect(await screen.findByText("“Order” deleted. Its form block on 2 pages now shows nothing.")).toBeTruthy();
  });

  test("Delete… without messages returns to the list and says where the form was", async () => {
    setup({ del: () => json({ usedOn: [{ id: "e1", type: "pages.page", locale: "en", slug: "hire", title: "Hire me" }] }) });
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("button", { name: "Delete…" }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete form" }));
    expect(await screen.findByRole("table", { name: "Forms" })).toBeTruthy();
    expect(screen.getByText("“Order” deleted. Its form block on 1 page now shows nothing.")).toBeTruthy();
  });

  test("leaving with unsaved changes asks first", async () => {
    setup();
    renderApp("/forms/1");
    fireEvent.change(await screen.findByLabelText("Name"), { target: { value: "Order 2" } });
    fireEvent.click(within(screen.getByRole("navigation", { name: "Breadcrumbs" })).getByRole("link", { name: "Forms" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Leave without saving?")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Stay" }));
    expect(screen.getByLabelText("Name")).toHaveProperty("value", "Order 2");
  });

  test("the editor has a level 1 heading: the form's name", async () => {
    setup();
    renderApp("/forms/1");
    expect(await screen.findByRole("heading", { level: 1, name: "Order" })).toBeTruthy();
  });

  test("a missing text says so in words, tied to its field", async () => {
    setup();
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("radio", { name: "UK · 4 missing" }));
    fireEvent.click(field(/^Budget/));
    const described = (label: string) => {
      const ids = screen.getByLabelText(label).getAttribute("aria-describedby") ?? "";
      return ids.split(" ").map((i) => document.getElementById(i)?.textContent).join(" ");
    };
    expect(described("Label (UK)")).toBe("Missing in UK");
    expect(described("Option 2 (UK)")).toBe("Missing in UK");
    expect(described("Option 1 (UK)")).toBe("");
    expect(described("Success text (UK)")).toBe("Missing in UK");
    expect(described("Button text (UK)")).toBe("");
    fireEvent.change(screen.getByLabelText("Label (UK)"), { target: { value: "Бюджет" } });
    expect(described("Label (UK)")).toBe("");
  });

  test("edits typed while a save is out are kept, and the next save is on the new version", async () => {
    let release!: () => void;
    let n = 0;
    const { api, s } = setup({
      put: (body) => {
        n++;
        const answer = () => {
          s.form = { ...s.form, ...(body as object), version: `v${n + 1}` } as FormDetail;
          return json(s.form);
        };
        if (n > 1) return answer();
        return new Promise<void>((r) => (release = r)).then(answer) as unknown as Response;
      },
    });
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("button", { name: "Field" }));
    fireEvent.change(screen.getByLabelText("Label (EN)"), { target: { value: "Phone" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.count("PUT /modules/forms/1/forms/1")).toBe(1));
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Order 3" } });
    release();
    expect(await screen.findByText("Form saved")).toBeTruthy();
    expect(screen.getByLabelText("Name")).toHaveProperty("value", "Order 3");
    expect(screen.getByRole("button", { name: "Save" })).toHaveProperty("disabled", false);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.count("PUT /modules/forms/1/forms/1")).toBe(2));
    const body = api.bodies["PUT /modules/forms/1/forms/1"]![1] as { name: string; version: string; fields: { key: string; prevKey?: string }[] };
    expect(body.name).toBe("Order 3");
    expect(body.version).toBe("v2");
    // The field added before the first save went out new; now it is a saved one.
    expect(body.fields.at(-1)).toMatchObject({ key: "phone", prevKey: "phone" });
  });

  test("typing after a refused save clears only the refusal it fixes", async () => {
    setup({ put: () => problem(422, "invalid_form", { errors: [{ location: "/name", message: "A form with this name already exists" }, { location: "/notifyEmails/0", message: "This address is refused" }] }) });
    renderApp("/forms/1");
    fireEvent.change(await screen.findByLabelText("Name"), { target: { value: "Order 2" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("2 problems.")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Telegram chat id"), { target: { value: "42" } });
    expect(screen.getByText("A form with this name already exists")).toBeTruthy();
    expect(screen.getByText("This address is refused")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Order 3" } });
    expect(screen.queryByText("A form with this name already exists")).toBeNull();
    expect(screen.getByText("This address is refused")).toBeTruthy();
    expect(screen.getByText("1 problem.")).toBeTruthy();
  });

  test("a form without changes says so next to the disabled Save", async () => {
    setup();
    renderApp("/forms/1");
    await screen.findByRole("region", { name: "Notify" });
    expect(screen.getByRole("button", { name: "Save" })).toHaveProperty("disabled", true);
    expect(screen.getByText("All changes saved")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Order 2" } });
    expect(screen.queryByText("All changes saved")).toBeNull();
    expect(screen.getByRole("button", { name: "Save" })).toHaveProperty("disabled", false);
  });

  test("an address typed but not added counts as a change, and Save adds it", async () => {
    const { api } = setup();
    renderApp("/forms/1");
    const card = within(await screen.findByRole("region", { name: "Notify" }));
    expect(screen.getByRole("button", { name: "Save" })).toHaveProperty("disabled", true);
    fireEvent.change(card.getByLabelText("Add an address"), { target: { value: "new@site.test" } });
    expect(screen.getByRole("button", { name: "Save" })).toHaveProperty("disabled", false);
    expect(card.getByRole("button", { name: "Send a test" })).toHaveProperty("disabled", true);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.bodies["PUT /modules/forms/1/forms/1"]).toHaveLength(1));
    expect((api.bodies["PUT /modules/forms/1/forms/1"]![0] as { notifyEmails: string[] }).notifyEmails).toEqual(["me@site.test", "new@site.test"]);
    expect(await screen.findByText("Form saved")).toBeTruthy();
    expect(card.getAllByRole("listitem").map((li) => li.textContent)).toEqual(["me@site.test", "new@site.test"]);
    expect(card.getByLabelText("Add an address")).toHaveProperty("value", "");
  });

  test("a typed address that is not one stops the save at the card", async () => {
    const { api } = setup();
    renderApp("/forms/1");
    const card = within(await screen.findByRole("region", { name: "Notify" }));
    fireEvent.change(card.getByLabelText("Add an address"), { target: { value: "nope" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await card.findByText("Enter a valid e-mail address")).toBeTruthy();
    expect(api.count("PUT /modules/forms/1/forms/1")).toBe(0);
  });

  test("the longest answer takes a whole number only, before anything is sent", async () => {
    const { api } = setup();
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("button", { name: /^Project/ }));
    const input = screen.getByLabelText("Longest answer");
    expect(input.getAttribute("step")).toBe("1");
    fireEvent.change(input, { target: { value: "2.5" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("A whole number from 1 to 10000")).toBeTruthy();
    expect(api.count("PUT /modules/forms/1/forms/1")).toBe(0);
    expect(screen.queryByText("Check your connection and try again.")).toBeNull();
    fireEvent.change(screen.getByLabelText("Longest answer"), { target: { value: "2" } });
    expect(screen.queryByText("A whole number from 1 to 10000")).toBeNull();
  });

  test("a key from a label keeps the letters of accented words", () => {
    expect(keyFrom("Résumé", [])).toBe("resume");
    expect(keyFrom("Ціна", [])).toBe("field");
    expect(keyFrom("Café menu", [])).toBe("cafe_menu");
  });

  test("an unknown form is not found", async () => {
    setup();
    renderApp("/forms/99");
    expect(await screen.findByText("Page not found")).toBeTruthy();
  });

  test("a form address that is not a number is not found, and nothing is asked of the server", async () => {
    const { api } = setup();
    renderApp("/forms/abc");
    expect(await screen.findByText("Page not found")).toBeTruthy();
    expect(screen.queryByText("Couldn’t load the form.")).toBeNull();
    expect(api.calls.filter((c) => c.startsWith("GET /modules/forms/1/forms/"))).toEqual([]);
  });

  test("a language the site dropped falls back to the main one after a save", async () => {
    setup({ put: () => json(detailOf({ locales: ["en"], version: "v2", texts: { en: { button: "Send request", success: "Thanks" } } })) });
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("radio", { name: "UK · 4 missing" }));
    fireEvent.change(screen.getByLabelText("Button text (UK)"), { target: { value: "Надіслати запит" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Form saved")).toBeTruthy();
    expect(screen.queryByRole("radio", { name: /^UK/ })).toBeNull();
    expect(screen.getByLabelText("Button text (EN)")).toHaveProperty("value", "Send request");
    expect(screen.queryByLabelText("Button text (UK)")).toBeNull();
  });

  test("renaming a key no message holds sends the old key as prevKey", async () => {
    const { api } = setup();
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("button", { name: /^Deadline/ }));
    const key = screen.getByLabelText("Key");
    expect(key).toHaveProperty("disabled", false);
    fireEvent.change(key, { target: { value: "due_date" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.bodies["PUT /modules/forms/1/forms/1"]).toHaveLength(1));
    const body = api.bodies["PUT /modules/forms/1/forms/1"]![0] as { fields: { key: string; prevKey?: string }[] };
    expect(body.fields.map((f) => [f.key, f.prevKey])).toEqual([
      ["name", "name"],
      ["budget", "budget"],
      ["due_date", "deadline"],
      ["project", "project"],
    ]);
  });

  test("a removed field is left out of the save", async () => {
    const { api } = setup();
    renderApp("/forms/1");
    fireEvent.click(await screen.findByRole("button", { name: /^Project/ }));
    fireEvent.click(screen.getByRole("button", { name: "Remove field" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.bodies["PUT /modules/forms/1/forms/1"]).toHaveLength(1));
    const body = api.bodies["PUT /modules/forms/1/forms/1"]![0] as { fields: { key: string; prevKey?: string }[] };
    expect(body.fields.map((f) => [f.key, f.prevKey])).toEqual([
      ["name", "name"],
      ["budget", "budget"],
      ["deadline", "deadline"],
    ]);
  });
});

describe("forms on a phone", () => {
  test("a row opens the form", async () => {
    setPhone(true);
    setup();
    renderApp("/forms");
    const row = await within(await screen.findByRole("list", { name: "Forms" })).findByRole("link", { name: /Order.*1 unread/ });
    expect(row.getAttribute("href")).toBe("/forms/1");
  });
});
