import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { Route, Routes } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { addMessages } from "../i18n/t";
import { defineExtension } from "../sdk/define";
import type { ScreenProps, WidgetProps } from "../sdk/types";
import type { ShellValue } from "../shell/context";
import { ShellContext } from "../shell/context";
import { manifestOf, meOf, siteA } from "../test/fixtures";
import { renderForm } from "../test/renderForm";
import { renderTree } from "../test/renderApp";
import { ExtensionScreen } from "./ExtensionScreen";
import { resetExtensions, setImporter } from "./loader";

const seoExt = { entry: "/assets/ext/seo/assets/index-1.js", css: ["/assets/ext/seo/assets/index-1.css"] };
const orgExt = { entry: "/assets/ext/organization/assets/index-2.js", css: [] };

// A fake importer: entry URL → the module's default export (or a throw at import).
function useModules(mods: Record<string, () => unknown>) {
  const seen: string[] = [];
  setImporter(async (url) => {
    seen.push(url);
    const make = mods[url];
    if (!make) throw new Error(`no module at ${url}`);
    return { default: make() };
  });
  return seen;
}

afterEach(() => {
  setImporter(null);
  resetExtensions();
  document.head.querySelectorAll("link[data-openholm-ext]").forEach((l) => l.remove());
});

function shellWith(items: { id: string; route: string; screen?: string }[], extensions: Record<string, { entry: string; css: string[] }>): ShellValue {
  const manifest = manifestOf(1) as unknown as ShellValue["manifest"];
  manifest.sections.push({ id: "site.general", label: "General", area: "site", items: items.map((i) => ({ label: i.id, ...i })) } as never);
  (manifest as { extensions: unknown }).extensions = extensions;
  return { me: meOf(), site: siteA, manifest, setSite: () => {}, lang: "en", setLang: () => {} } as unknown as ShellValue;
}

function renderScreen(shell: ShellValue, path: string) {
  return renderTree(
    <ShellContext value={shell}>
      <p>The shell</p>
      <Routes>
        <Route path="/x/:module/*" element={<ExtensionScreen />} />
      </Routes>
    </ShellContext>,
    path,
  );
}

function Shown({ path }: ScreenProps) {
  return <p>redirects screen at "{path}"</p>;
}

describe("extension screens", () => {
  const items = [
    { id: "seo", route: "/x/seo", screen: "home" },
    { id: "redirects", route: "/x/seo/redirects", screen: "redirects" },
  ];
  const seo = () => defineExtension({ screens: { redirects: Shown, home: () => <p>seo home</p> } });

  it("renders the screen of the longest matching item with the rest of the path, and its CSS once", async () => {
    const seen = useModules({ [seoExt.entry]: seo });
    renderScreen(shellWith(items, { seo: seoExt }), "/x/seo/redirects/42");
    expect(await screen.findByText('redirects screen at "/42"')).toBeTruthy();
    expect(seen).toEqual([seoExt.entry]);
    expect(document.head.querySelectorAll(`link[rel="stylesheet"][href="${seoExt.css[0]}"]`)).toHaveLength(1);
  });

  it("matches the shorter item for its own path", async () => {
    useModules({ [seoExt.entry]: seo });
    renderScreen(shellWith(items, { seo: seoExt }), "/x/seo");
    expect(await screen.findByText("seo home")).toBeTruthy();
  });

  it("is Not found for an item the manifest does not list, a module that is off and an unknown path", async () => {
    useModules({ [seoExt.entry]: seo });
    const cases: [ShellValue, string][] = [
      [shellWith([], { seo: seoExt }), "/x/seo/redirects"], // no permission: the manifest has no item
      [shellWith([items[1]!], {}), "/x/seo/redirects"], // module off: no extension
      [shellWith(items, { seo: seoExt }), "/x/shop/orders"],
    ];
    for (const [shell, path] of cases) {
      const view = renderScreen(shell, path);
      expect(await within(view.container).findByText(/not found/i), path).toBeTruthy();
      view.unmount();
    }
  });

  it("keeps the shell when the screen throws, naming the module, with a Reload button", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    useModules({
      [seoExt.entry]: () =>
        defineExtension({
          screens: {
            redirects: () => {
              throw new Error("boom");
            },
          },
        }),
    });
    renderScreen(shellWith(items, { seo: seoExt }), "/x/seo/redirects");
    expect(await screen.findByText("This part of the admin failed")).toBeTruthy();
    expect(screen.getByText(/seo/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "Reload" })).toBeTruthy();
    expect(screen.getByText("The shell")).toBeTruthy();
  });

  it("refuses an entry built for another SDK line", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    useModules({ [seoExt.entry]: () => ({ ...seo(), sdk: "0.2" }) });
    renderScreen(shellWith(items, { seo: seoExt }), "/x/seo/redirects");
    expect(await screen.findByText("This part of the admin failed")).toBeTruthy();
  });
});

// The hours of organization: a list of rows; the extension widget shows them its own way.
const hoursSchema = {
  type: "object",
  properties: {
    name: { type: "string", title: "Name" },
    hours: {
      type: "array",
      title: "Opening hours",
      "x-openholm-widget": "organization.hours",
      items: {
        type: "object",
        properties: { opens: { type: "string", title: "Opens" }, closes: { type: "string", title: "Closes" } },
      },
    },
  },
};

function HoursWidget({ value, onChange, errors, id, label, readOnly }: WidgetProps<{ opens: string; closes: string }[]>) {
  const rows = value ?? [];
  return (
    <div>
      <p id={id}>
        {label} widget: {rows.map((r) => `${r.opens}-${r.closes}`).join(",") || "none"} {readOnly ? "(read only)" : ""}
      </p>
      <p>errors: {JSON.stringify(errors)}</p>
      <button type="button" onClick={() => onChange([...rows, { opens: "09:00", closes: "18:00" }])}>
        Add a range
      </button>
    </div>
  );
}

function manifestWith(extensions: Record<string, { entry: string; css: string[] }>) {
  const m = manifestOf(1) as unknown as { extensions: unknown };
  m.extensions = extensions;
  return m;
}

describe("extension widgets", () => {
  addMessages({});

  it("renders the module widget with the value, a working onChange and the errors under the field", async () => {
    useModules({ [orgExt.entry]: () => defineExtension({ widgets: { hours: HoursWidget } }) });
    const { onValue } = renderForm({
      schema: hoursSchema,
      manifest: manifestWith({ organization: orgExt }),
      initial: { hours: [{ opens: "08:00", closes: "12:00" }] },
      errors: { "/hours": "Too many rows", "/hours/0/closes": "Before it opens", "/name": "Other field" },
    });
    expect(await screen.findByText(/Opening hours widget: 08:00-12:00/)).toBeTruthy();
    expect(screen.getByText(`errors: ${JSON.stringify({ "": "Too many rows", "/0/closes": "Before it opens" })}`)).toBeTruthy();
    // The form draws the field's own error in its row.
    expect(screen.getByText("Too many rows")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Add a range" }));
    expect(onValue).toHaveBeenLastCalledWith({ hours: [{ opens: "08:00", closes: "12:00" }, { opens: "09:00", closes: "18:00" }] });
  });

  it("shows a skeleton of the field while the module loads", async () => {
    let resolve: (v: unknown) => void = () => {};
    setImporter(() => new Promise((r) => (resolve = r as (v: unknown) => void)));
    renderForm({ schema: hoursSchema, manifest: manifestWith({ organization: orgExt }), initial: {} });
    expect(await screen.findByRole("status", { name: /loading/i })).toBeTruthy();
    await act(async () => resolve({ default: defineExtension({ widgets: { hours: HoursWidget } }) }));
    expect(await screen.findByText(/Opening hours widget: none/)).toBeTruthy();
  });

  it("falls back to the generic control when the module is off, and keeps the value", async () => {
    const seen = useModules({});
    const initial = { name: "Bakery", hours: [{ opens: "08:00", closes: "12:00" }] };
    const { onValue } = renderForm({ schema: hoursSchema, manifest: manifestWith({}), initial });
    expect(await screen.findByText("Widget organization.hours is not available")).toBeTruthy();
    // The generic repeater with the row's own fields.
    expect((screen.getByRole("textbox", { name: "Opens" }) as HTMLInputElement).value).toBe("08:00");
    expect(seen).toEqual([]);
    // Editing another field leaves the hours as they were.
    fireEvent.change(screen.getByRole("textbox", { name: "Name" }), { target: { value: "Bakery 2" } });
    expect(onValue).toHaveBeenLastCalledWith({ name: "Bakery 2", hours: [{ opens: "08:00", closes: "12:00" }] });
  });

  it("falls back when the bundle has no such widget, fails at import or is of another SDK line", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    const variants: (() => unknown)[] = [
      () => defineExtension({ widgets: {} }),
      () => {
        throw new Error("broken bundle");
      },
      () => ({ ...defineExtension({ widgets: { hours: HoursWidget } }), sdk: "0.2" }),
    ];
    for (const make of variants) {
      resetExtensions();
      useModules({ [orgExt.entry]: make });
      const view = renderForm({ schema: hoursSchema, manifest: manifestWith({ organization: orgExt }), initial: { hours: [] } });
      expect(await screen.findByText("Widget organization.hours is not available")).toBeTruthy();
      view.unmount();
    }
  });

  it("degrades only the field whose widget throws inside a repeater item", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    function Boom(): never {
      throw new Error("render failed");
    }
    useModules({ [orgExt.entry]: () => defineExtension({ widgets: { boom: Boom } }) });
    const schema = {
      type: "object",
      properties: {
        places: {
          type: "array",
          title: "Places",
          items: {
            type: "object",
            properties: {
              title: { type: "string", title: "Title" },
              pin: { type: "string", title: "Pin", "x-openholm-widget": "organization.boom" },
            },
          },
        },
      },
    };
    const initial = { places: [{ title: "Shop", pin: "50.4,30.5" }] };
    const { onValue } = renderForm({ schema, manifest: manifestWith({ organization: orgExt }), initial });
    expect(await screen.findByText("Widget organization.boom is not available")).toBeTruthy();
    // The pin's generic text box keeps the value; the sibling still edits.
    expect((screen.getByRole("textbox", { name: "Pin" }) as HTMLInputElement).value).toBe("50.4,30.5");
    fireEvent.change(screen.getByRole("textbox", { name: "Title" }), { target: { value: "Shop 2" } });
    await waitFor(() => expect(onValue).toHaveBeenLastCalledWith({ places: [{ title: "Shop 2", pin: "50.4,30.5" }] }));
  });

  it("lets a widget show the core's own control for a value it cannot show", async () => {
    function Cautious({ generic }: WidgetProps) {
      return (
        <div>
          <p>cannot show these</p>
          {generic()}
        </div>
      );
    }
    useModules({ [orgExt.entry]: () => defineExtension({ widgets: { hours: Cautious } }) });
    renderForm({ schema: hoursSchema, manifest: manifestWith({ organization: orgExt }), initial: { hours: [{ opens: "08:00", closes: "12:00" }] } });
    expect(await screen.findByText("cannot show these")).toBeTruthy();
    expect((screen.getByRole("textbox", { name: "Opens" }) as HTMLInputElement).value).toBe("08:00");
    expect(screen.queryByText("Widget organization.hours is not available")).toBeNull();
    // The control brings the field's label: the row around the widget leaves its own out.
    expect(screen.getAllByText("Opening hours")).toHaveLength(1);
  });

  it("draws a widget on a schema without a type", async () => {
    function Either({ value }: WidgetProps) {
      return <p>either: {String(value)}</p>;
    }
    useModules({ [orgExt.entry]: () => defineExtension({ widgets: { either: Either } }) });
    const schema = {
      type: "object",
      properties: { size: { title: "Size", oneOf: [{ type: "string" }, { type: "integer" }], "x-openholm-widget": "organization.either" } },
    };
    renderForm({ schema, manifest: manifestWith({ organization: orgExt }), initial: { size: 4 } });
    expect(await screen.findByText("either: 4")).toBeTruthy();
  });

  it("loads a module once for all its widgets on the page", async () => {
    const seen = useModules({ [orgExt.entry]: () => defineExtension({ widgets: { hours: HoursWidget } }) });
    renderForm({ schema: hoursSchema, manifest: manifestWith({ organization: orgExt }), initial: {} });
    renderForm({ schema: hoursSchema, manifest: manifestWith({ organization: orgExt }), initial: {} });
    await waitFor(() => expect(screen.getAllByText(/Opening hours widget/)).toHaveLength(2));
    expect(seen).toEqual([orgExt.entry]);
  });
});
