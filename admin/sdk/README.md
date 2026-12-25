# @openholm/admin-sdk

What a module's admin extension builds against: the Vite preset (`preset.js`), the TypeScript settings
(`tsconfig.base.json`) and the list of the libraries the admin shares (`shared.json`). The runtime and its types are
the admin's own source, `../src/sdk/`: the admin serves it to extensions as a shared module of the page, so it is never
bundled into a module. A module has no dependency on this directory: its `vite.config.ts` imports the preset and its
`tsconfig.json` extends the settings by path, from the core checkout beside it (`../../../core/admin/sdk/preset.js`);
there is no npm package.

The version equals `version.AdminSDK` of the core. See `docs/admin-extensions.md`.
