import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, test } from "vitest";
import { manifestOf, meOf, sectionIn } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

const table = () => ({
  theme: "Console",
  locales: ["en", "uk"],
  keys: [
    { key: "hero.cta", source: "theme", plural: false, langs: { en: { default: "Get in touch", missing: false }, uk: { default: "Get in touch", from: "en", missing: true } } },
    {
      key: "forms.send",
      source: "module",
      module: "forms",
      plural: false,
      langs: { en: { default: "Send", missing: false }, uk: { default: "Надіслати", missing: false, override: "Відправити", updatedAt: "2026-12-23T10:00:00Z" } },
    },
    {
      key: "releases.downloads",
      source: "module",
      module: "releases",
      plural: true,
      langs: {
        en: { default: { one: "{{.Count}} download", other: "{{.Count}} downloads" }, missing: false },
        uk: { default: { one: "{{.Count}} завантаження", few: "{{.Count}} завантаження", many: "{{.Count}} завантажень", other: "{{.Count}} завантаження" }, missing: false },
      },
    },
    { key: "old.key", source: "unused", plural: false, langs: { en: { missing: false, override: "Hello" }, uk: { missing: false } } },
  ],
});

function signedIn(opts: { item?: boolean; put?: (body: unknown) => Response } = {}) {
  const m = manifestOf(1, true);
  m.permissions = [...m.permissions, "themes.manage"];
  if (opts.item !== false) sectionIn(m, "site.look").items.unshift({ id: "texts", label: "Theme texts", route: "/settings/texts" });
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(m),
    "GET /sites/1/strings": () => json(table()),
    "PUT /sites/1/strings": async (req) => (opts.put ? opts.put(await req.json()) : json(table())),
  });
}

const group = (key: string) => screen.getByRole("group", { name: new RegExp(`^${key.replace(".", "\\.")} `) });

async function open() {
  renderApp("/settings/texts");
  expect(await screen.findByRole("heading", { level: 1, name: "Theme texts" })).toBeTruthy();
  await screen.findByRole("group", { name: /^hero\.cta / });
}

async function saveAndBody(api: ReturnType<typeof signedIn>) {
  fireEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
  await waitFor(() => expect(api.count("PUT /sites/1/strings")).toBe(1));
  return api.bodies["PUT /sites/1/strings"]![0];
}

beforeEach(() => localStorage.clear());

describe("theme texts", () => {
  test("groups, sources and marks", async () => {
    signedIn();
    await open();
    expect(within(group("hero.cta")).getByText("hero.cta · Theme")).toBeTruthy();
    expect(within(group("forms.send")).getByText("forms.send · Forms module")).toBeTruthy();
    expect(within(group("releases.downloads")).getByText("releases.downloads · Releases module · plural")).toBeTruthy();
    expect(within(group("old.key")).getByText("old.key · Unused")).toBeTruthy();
    expect(within(group("hero.cta")).getByText("Missing · from en")).toBeTruthy();
    expect(within(group("forms.send")).getByText("Changed")).toBeTruthy();
    const uk = within(group("hero.cta")).getByRole("textbox", { name: "hero.cta · uk" }) as HTMLInputElement;
    expect(uk.value).toBe("");
    expect(uk.placeholder).toBe("Get in touch");
    expect((within(group("forms.send")).getByRole("textbox", { name: "forms.send · uk" }) as HTMLInputElement).value).toBe("Відправити");
  });

  test("filter counts, switching and search", async () => {
    signedIn();
    await open();
    const filter = screen.getByRole("radiogroup", { name: "Show" });
    expect(within(filter).getByRole("radio", { name: "All 4" })).toBeTruthy();
    expect(within(filter).getByRole("radio", { name: "Changed 2" })).toBeTruthy();
    expect(within(filter).getByRole("radio", { name: "Missing 1" })).toBeTruthy();
    fireEvent.click(within(filter).getByRole("radio", { name: "Missing 1" }));
    expect(screen.getAllByRole("group").map((g) => g.getAttribute("aria-label"))).toEqual(["hero.cta · Theme"]);
    fireEvent.click(within(filter).getByRole("radio", { name: "Unused 1" }));
    expect(screen.getAllByRole("group").map((g) => g.getAttribute("aria-label"))).toEqual(["old.key · Unused"]);
    fireEvent.click(within(filter).getByRole("radio", { name: "All 4" }));
    fireEvent.change(screen.getByRole("searchbox", { name: "Search keys and texts" }), { target: { value: "відправ" } });
    expect(screen.getAllByRole("group").map((g) => g.getAttribute("aria-label"))).toEqual(["forms.send · Forms module"]);
  });

  test("typing makes one change and Save sends only it", async () => {
    const api = signedIn();
    await open();
    fireEvent.change(within(group("hero.cta")).getByRole("textbox", { name: "hero.cta · uk" }), { target: { value: "Зв’язатися" } });
    expect(screen.getByText("1 change")).toBeTruthy();
    expect(await saveAndBody(api)).toEqual({ strings: [{ locale: "uk", key: "hero.cta", text: "Зв’язатися" }] });
  });

  test("Reset sends an empty text", async () => {
    const api = signedIn();
    await open();
    fireEvent.click(within(group("forms.send")).getByRole("button", { name: "Reset forms.send · uk" }));
    expect((within(group("forms.send")).getByRole("textbox", { name: "forms.send · uk" }) as HTMLInputElement).value).toBe("");
    expect(await saveAndBody(api)).toEqual({ strings: [{ locale: "uk", key: "forms.send", text: "" }] });
  });

  test("plural keys get one input per form of the language", async () => {
    const api = signedIn();
    await open();
    const g = within(group("releases.downloads"));
    const names = g.getAllByRole("textbox").map((i) => i.getAttribute("aria-label"));
    expect(names).toEqual([
      "releases.downloads · en · one",
      "releases.downloads · en · other",
      "releases.downloads · uk · one",
      "releases.downloads · uk · few",
      "releases.downloads · uk · many",
      "releases.downloads · uk · other",
    ]);
    expect((g.getByRole("textbox", { name: "releases.downloads · uk · many" }) as HTMLInputElement).placeholder).toBe("{{.Count}} завантажень");
    fireEvent.change(g.getByRole("textbox", { name: "releases.downloads · en · other" }), { target: { value: "{{.Count}} files" } });
    fireEvent.change(g.getByRole("textbox", { name: "releases.downloads · en · one" }), { target: { value: "{{.Count}} file" } });
    expect(screen.getByText("1 change")).toBeTruthy();
    expect(await saveAndBody(api)).toEqual({ strings: [{ locale: "en", key: "releases.downloads", text: { one: "{{.Count}} file", other: "{{.Count}} files" } }] });
  });

  test("typing one plural form fills the others from the default, so every form is sent", async () => {
    const api = signedIn();
    await open();
    const g = within(group("releases.downloads"));
    fireEvent.change(g.getByRole("textbox", { name: "releases.downloads · uk · other" }), { target: { value: "{{.Count}} файла" } });
    expect((g.getByRole("textbox", { name: "releases.downloads · uk · few" }) as HTMLInputElement).value).toBe("{{.Count}} завантаження");
    expect(await saveAndBody(api)).toEqual({
      strings: [
        {
          locale: "uk",
          key: "releases.downloads",
          text: { one: "{{.Count}} завантаження", few: "{{.Count}} завантаження", many: "{{.Count}} завантажень", other: "{{.Count}} файла" },
        },
      ],
    });
  });

  test("Remove on an unused key removes its overrides", async () => {
    const api = signedIn();
    await open();
    fireEvent.click(within(group("old.key")).getByRole("button", { name: "Remove old.key" }));
    expect(await saveAndBody(api)).toEqual({ strings: [{ locale: "en", key: "old.key", text: "" }] });
  });

  test("a refused save shows on the row", async () => {
    signedIn({ put: () => problem(422, "invalid_strings", { errors: [{ location: "/strings/0/text", message: "at most 1000 characters" }] }) });
    await open();
    fireEvent.change(within(group("hero.cta")).getByRole("textbox", { name: "hero.cta · en" }), { target: { value: "x" } });
    fireEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    expect(await within(group("hero.cta")).findByText("at most 1000 characters")).toBeTruthy();
    expect(within(group("hero.cta")).getByRole("textbox", { name: "hero.cta · en" }).getAttribute("aria-invalid")).toBe("true");
  });

  test("without the menu item the screen is not there", async () => {
    signedIn({ item: false });
    renderApp("/settings/texts");
    expect(await screen.findByText("Page not found")).toBeTruthy();
  });
});
