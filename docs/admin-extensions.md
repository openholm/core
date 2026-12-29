# Admin extensions

A module can bring its own screens and field widgets to the admin, without a change to the admin's source. The
module's Go package embeds a prebuilt bundle; the admin loads it when a screen or a field needs it, with the admin's own
React, router, query client, UI kit and styles. Two modules of the modules repo show the whole flow: seo's Redirects
screen (a screen) and organization's opening hours (a widget).

## What a module declares

```go
//go:embed all:admin/dist
var adminDist embed.FS

func (m *Module) Info() module.Info {
	return module.Info{Name: "seo", Version: "0.1.15", Requires: map[string]string{"admin-sdk": "^0.1"}}
}

func (m *Module) Register(r module.Registrar) error {
	dist, err := fs.Sub(adminDist, "admin/dist")
	if err != nil {
		return err
	}
	r.AdminExtension(dist, "src/index.tsx")
	r.AdminMenu(module.MenuItem{Section: module.SectionSiteSearch, ID: "redirects", Label: "Redirects",
		Route: "/x/seo/redirects", Screen: "redirects", Perm: permRedirects, Order: 27})
	// ...
}
```

- `r.AdminExtension(fsys, entry)`: `fsys` is the Vite build (`admin/dist`, with `.vite/manifest.json`), `entry` the
  source path of its entry in that manifest. A second call, a nil FS, a missing or broken manifest or an entry not in it
  is a registration error.
- The module must require `"admin-sdk"` (`Info.Requires`), checked at start against the SDK the core's admin serves
  (`version.AdminSDK`): `module "seo" requires "admin-sdk" ^0.2, but the build has 0.1.2`. A module that serves an
  extension without the requirement does not start: `module "x" serves an admin extension but does not require
  "admin-sdk"`. No `"core"` requirement is needed for it.
- A screen is a menu item with `Screen` (a name the bundle exports). Its `Route` must be `/x/<module>` or start with
  `/x/<module>/`; the admin owns every other path. The item's `Perm` and `Owner` gate the screen as they gate the item:
  a person who does not see the item gets Not found at its address, and a module that is off for the site shows no item
  and loads no bundle there.
- A widget is named in a schema: `"x-openholm-widget": "<module>.<name>"` (a dot; the core's own widget names have
  none), on a field of any type, in a module's content type, block or settings group, or in a theme's block or
  settings (the theme must require the module). The start fails when a module schema names a widget of a module that
  serves no extension; theme check reports the same in a theme.

The operations of a screen are the module's admin API (`r.API`, `adminapi.Register` with `Access`): the server decides
who may do what, as for every operation. The bundle is public static code and grants nothing.

## Layout and build

```
seo/
  admin.go              //go:embed all:admin/dist
  strings/en.json       the admin strings, "seo.…" (r.Strings)
  admin/
    package.json        name, no dependencies
    tsconfig.json       {"extends": "../../../core/admin/sdk/tsconfig.base.json", "include": ["src"]}
    vite.config.ts      import { openholmExtension } from "../../../core/admin/sdk/preset.js"
    src/index.tsx       export default defineExtension({ screens: { … }, widgets: { … } })
    src/*.test.tsx      Vitest
    dist/               the build: committed, embedded
```

- A module builds next to a core checkout (`../core` from the modules repo; the workspace layout): the SDK, the Vite
  preset and the whole toolchain (Vite, TypeScript, Vitest, Testing Library) are the core's (`core/admin/sdk`,
  `core/admin/node_modules`). A module has no npm packages of its own; lucide icons come from the core's copy too and
  are bundled into the module's build.
- `make admin` (modules repo; a site repo with client modules has the same) writes every `<module>/admin/dist`. Commit
  it with the sources: a site build needs Go only.
- `make test` type-checks, runs Vitest and rebuilds each extension into a temp dir: a committed `dist` that the sources
  no longer build to fails with `<module>: admin/dist is stale, run make admin`.
- The build leaves the shared libraries as imports: `react`, `react/jsx-runtime`, `react-dom`, `react-dom/client`,
  `react-router`, `@tanstack/react-query`, `@openholm/admin-sdk`. The admin's page maps them to its own modules with an
  import map, so the page has one React. Everything else a module uses is in its bundle. The names are exact: another
  path or package of the same libraries (`react-dom/server`, `react-router/dom`, `@tanstack/query-core`) is not shared
  and would come as a second copy with its own state, so import only the names above.
- The core serves the build at `/assets/ext/<module>/assets/…` (only files under `assets/`, hashed, cached for good).
  The manifest of a site lists, for each module on there, its entry and style sheets (`extensions`).

## The SDK

`@openholm/admin-sdk` (source: `core/admin/src/sdk/index.ts`) is what an extension may use of the admin; nothing else
of the admin's source is public.

- `defineExtension({ screens, widgets })`: the entry's default export, stamped with the SDK line it was built against.
  The admin refuses an entry of another line (a stale build).
- `useAdmin()`: `{ site: {id, name, locales, timeZone}, me: {id, name}, lang, can(perm) }`. `lang` is the working content
  language; the admin itself is English only. `can` reads the manifest: a hint for the screen, the server decides.
- `useApi()`: `request<T>(method, path, body?)` under `/api/v1` with the admin's rules (X-Openholm on writes, a 401 ends
  the session, a failure throws `ApiError` with the problem detail, 204 answers `undefined`), and `downloadUrl(path)`.
  Module operations are not in the core's typed client: type them in the module.
- `t(key, vars)` over the admin dictionary, which holds the module's strings; `formatDateTime` (`YYYY-MM-DD HH:mm`).
  Of the core's own strings these are stable, as the exports are: `area.crumb` (`Settings · {site}`), `list.failed`
  (an action that did not work), `common.retry` and `ui.cancel`. Any other core key may change in a patch: bring your
  own string.
- `useToast()`, `useConfirm()` (`confirm(...)` resolves to a boolean; render `dialog`), `useLeaveGuard(dirty)`,
  `Link`, `useNavigate`, `adminUrl(path)`.
- The UI kit: Button, IconButton, TextField, TextArea, Select, Combobox, Checkbox, Switch, Segmented, Field, Table, Tabs,
  Modal, ConfirmDialog, Menu, InlineAlert, EmptyState, Skeleton, StatusPill, Repeater, Breadcrumbs; `PageHead`, the
  screen frame classes `frame` (page, intro, toolbar, search, mono, muted, nowrap, dialogBody, dialogText…) and the
  kit's control classes `control`.
- Styles: CSS modules in the module, on the public tokens (`--openholm-color-*`, `--openholm-space-*`,
  `--openholm-radius-*`, `--openholm-type-*`). Light and dark mode and a site's accent follow by themselves.

A screen gets `{ path }`: the rest of the address after its item's route (`""`, or `"/42"` at `/x/shop/orders/42`).

A widget gets `WidgetProps`:

```ts
interface WidgetProps<V> {
  value: V | undefined;            // undefined: no value yet
  onChange(next: V): void;         // the whole new value; the form owns dirty state, undo, save and validation
  schema: JSONSchema;              // the field's schema node
  id: string; label: string; help?: string;
  readOnly: boolean;               // a locked shared field, no edit permission
  errors: Record<string, string>;  // the errors at and under the field, by relative pointer ("" and "/2/closes")
  lang: string;                    // the language being edited
  generic(): ReactNode;            // the core's own control for this field, for a value the widget cannot show
}
```

The form draws the row around a widget (label, help, the error at the field itself); validation stays the core's JSON
Schema check and the module's `Check`, so a widget cannot save a value its schema refuses. organization's hours widget
shows the week and writes the same rows its schema has always stored; hours it cannot show (three ranges a day) go to
`generic()` with a note, untouched. The control `generic()` returns has its own label, help and error, so the row
leaves its own out while it shows.

## Failures

A screen or widget sits in an error boundary: a bundle that fails to load or throws breaks only that part of the page.
A screen shows "This part of the admin failed" with a Reload button. A widget that is missing (module off, no such
widget, a failing bundle) leaves its field to the core's control for the field's type, with a warning; the value is
kept as it is.

## Tests

`@openholm/admin-sdk/test` (dev only, may change in any patch) mounts a screen or widget in the admin's providers with
a fake API:

```tsx
import { FakeProblem, fireEvent, renderExtension, screen } from "@openholm/admin-sdk/test";
import strings from "../../strings/en.json";

const { api } = renderExtension(<Redirects />, {
  manifest: { strings, permissions: ["seo.redirects"] },
  api: {
    "GET /sites/1/redirects": [],
    "POST /sites/1/redirects": new FakeProblem(422, "invalid_redirect", [{ location: "/to", message: "Loop" }]),
  },
});
```

A route answers its JSON, a function of the request body, `undefined` (204) or a `FakeProblem`; `api.calls` and
`api.bodies` record what was sent. Use the test kit's `screen`, `fireEvent`, `within`, `waitFor` and `userEvent`.

## Phones

Up to 720 px wide the admin takes its phone form, and an extension's screen comes along. By themselves:

- a `Menu` opens as a sheet from the bottom;
- a `Modal` fills the screen, its footer above the keyboard; `phone="dialog"` keeps a short one a small centred dialog,
  as `ConfirmDialog` is;
- a `Repeater` draws no frames: an item starts with a band, its name (`getTitle`, else `getLabel`) and its buttons, then its
  fields at full width. It asks before it deletes one;
- a `Table` scrolls sideways inside its box, or draws rows when it says how one reads: `phoneRow={(r) => ({ title, status,
  line, to })}`, with `onSelect` in place of `to` for a row that opens something here. `line` is cut at the row's end;
  `lines`, a list, wraps, for values shown nowhere else;
- `frame.page` is white and has no cards: the bands, `frame` rows and `phoneRow` lists on it reach the edges of the screen.
  How far they reach is `--openholm-edge`: set it to `0px` on a box of your own with a frame or padding, or they stick out
  of it;
- controls are at least 44 px high and inputs use 16 px text.

The rest is the screen's own: one column, nothing wider than the screen, and nothing that only a hover or a drag can
do. Put such rules in `@media (max-width: 720px)`, and look at the screen at 390 px.

## Dev

In `make dev` (`OPENHOLM_DEV=1`) the core reads an extension's files and manifest from the module's source dir on
every request, so a rebuild shows without a restart. The admin's Vite dev server proxies `/assets/ext` to the core and
reloads the page when a file under a watched `admin/dist` changes (`OPENHOLM_EXT_WATCH`, colon-separated dirs, `*`
allowed in a segment). Rebuild with `make admin` in the module's repo.

## Versions

The SDK is versioned like the core: on 0.x a minor is breaking. An additive change (a new export, a new optional prop)
is a patch; a React major or a changed contract is a minor. `version.AdminSDK`, `core/admin/src/sdk/version.ts` and
`core/admin/sdk/package.json` hold the same version (a test compares them).

A module that uses something a patch added must require that patch: `"admin-sdk": "^0.1.1"`, not `^0.1`. The start then
refuses an older core. Without it the module starts there, and its bundle fails in the browser: a missing export breaks
the import, a missing prop is ignored. The patches so far: 0.1.1 added `phoneRow` of `Table` and `phone` of
`Modal`; 0.1.2 added `lines` of `phoneRow` and `getTitle` of `Repeater`.

After a React upgrade run `node scripts/gen-shared.mjs` in `core/admin`: `make dist` checks that every shared module
exports all its package's names.
