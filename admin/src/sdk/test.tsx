// @openholm/admin-sdk/test: mounts a screen or widget of an extension inside the admin's providers, with a fake API,
// for a module's Vitest (jsdom). Dev only, never part of the runtime; it may change in any patch.
import { QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactElement } from "react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { vi } from "vitest";
import { createQueryClient } from "../app/queryClient";
import { addMessages } from "../i18n/t";
import type { Manifest, ShellValue } from "../shell/context";
import { ShellContext } from "../shell/context";
import { ToastProvider } from "../ui";

export { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
export { userEvent };

// A route of the fake API: the answer as JSON, or a function of the request body that returns it. A thrown
// FakeProblem answers as a problem; undefined answers 204.
export type FakeRoute = unknown | ((body: unknown) => unknown);

// An error answer of the fake API: status, code and the problem's field errors.
export class FakeProblem {
  constructor(
    readonly status: number,
    readonly code: string,
    readonly errors: { location: string; message: string }[] = [],
  ) {}
}

export interface RenderExtensionOptions {
  // Merged over a manifest of site 1 ("site.test", languages en and uk, every permission the test names).
  manifest?: Partial<Manifest>;
  // Routes keyed "METHOD /path" (no /api/v1, no query string).
  api?: Record<string, FakeRoute>;
  // The site's languages and the working one.
  locales?: string[];
  lang?: string;
  // The path the memory router starts at.
  path?: string;
}

export interface FakeApi {
  // Every request seen, as "METHOD /path".
  calls: string[];
  // The JSON bodies of the writes, by "METHOD /path".
  bodies: Record<string, unknown[]>;
}

const baseManifest = {
  site: {
    id: 1, name: "site.test", hosts: ["site.test"], defaultLocale: "en", urlMode: "unprefixed", timeZone: "UTC",
    editLocales: [], editorListItems: [], readyNotice: false, themes: [{ id: "default", name: "Default" }],
  },
  menuSlots: [],
  orphanedMenus: [],
  permissions: [],
  sections: [],
  collections: {},
  strings: {},
  extensions: {},
} as unknown as Manifest;

function stubFetch(routes: Record<string, FakeRoute>): FakeApi {
  const seen: FakeApi = { calls: [], bodies: {} };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: Request | URL | string) => {
      const req = input as Request;
      const path = new URL(req.url).pathname.replace(/^\/api\/v1/, "");
      const key = `${req.method} ${path}`;
      seen.calls.push(key);
      let body: unknown;
      if (req.method !== "GET") {
        const text = await req.clone().text();
        body = text ? JSON.parse(text) : undefined;
        (seen.bodies[key] ??= []).push(body);
      }
      const problem = (p: FakeProblem) =>
        new Response(JSON.stringify({ status: p.status, code: p.code, title: p.code, errors: p.errors }), {
          status: p.status,
          headers: { "Content-Type": "application/problem+json" },
        });
      if (!Object.hasOwn(routes, key)) return problem(new FakeProblem(404, "not_found"));
      const route = routes[key];
      let answer: unknown;
      try {
        answer = typeof route === "function" ? (route as (b: unknown) => unknown)(body) : route;
      } catch (err) {
        if (err instanceof FakeProblem) return problem(err);
        throw err;
      }
      if (answer instanceof FakeProblem) return problem(answer);
      if (answer === undefined) return new Response(null, { status: 204 });
      return new Response(JSON.stringify(answer), { status: 200, headers: { "Content-Type": "application/json" } });
    }),
  );
  return seen;
}

// Renders ui as the admin would around an extension: query client, data router, toasts, the shell's site, person and
// manifest. Returns the fake API's record and a user-event instance besides Testing Library's result.
export function renderExtension(ui: ReactElement, opts: RenderExtensionOptions = {}) {
  const manifest = { ...baseManifest, ...opts.manifest, site: { ...baseManifest.site, ...opts.manifest?.site } } as Manifest;
  addMessages(manifest.strings ?? {});
  const shell: ShellValue = {
    me: { id: 7, email: "alex@site.test", name: "Alex Doe", isOwner: false, sites: [] } as unknown as ShellValue["me"],
    site: { id: manifest.site.id, name: manifest.site.name, host: "site.test", roleName: "Admin" } as unknown as ShellValue["site"],
    manifest,
    setSite: () => {},
    lang: opts.lang ?? manifest.site.defaultLocale,
    setLang: () => {},
    locales: opts.locales ?? ["en", "uk"],
  };
  const api = stubFetch(opts.api ?? {});
  const router = createMemoryRouter(
    [{ path: "*", element: <ToastProvider><ShellContext value={shell}>{ui}</ShellContext></ToastProvider> }],
    { initialEntries: [opts.path ?? "/"] },
  );
  const user = userEvent.setup();
  const view = render(
    <QueryClientProvider client={createQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { ...view, api, user, router };
}
