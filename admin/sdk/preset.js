// The Vite config of a module's admin extension (docs/admin-extensions.md):
//
//   // <module>/admin/vite.config.ts
//   import { openholmExtension } from "@openholm/admin-sdk/preset";
//   export default openholmExtension({ entry: "src/index.tsx" });
//
// A build writes dist/ with .vite/manifest.json and hashed files under dist/assets/; the shared libraries
// (shared.json) stay imports, which the admin's import map resolves to its own copies. Under Vitest the same names
// resolve to the core checkout's copies (this package lives in core/admin/sdk), the SDK to its source, so a test
// mounts the extension in the real admin providers with one React.
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const sdkDir = path.dirname(fileURLToPath(import.meta.url));
const adminDir = path.dirname(sdkDir);
const nodeModules = path.join(adminDir, "node_modules");

// The bare names the admin shares (react, react/jsx-runtime, react-dom, react-dom/client, react-router,
// @tanstack/react-query, @openholm/admin-sdk).
export const sharedNames = Object.keys(JSON.parse(fs.readFileSync(path.join(sdkDir, "shared.json"), "utf8")));

const escape = (s) => s.replace(/[.*+?^${}()|[\]\\/]/g, "\\$&");

// Packages a module's code and its tests take from the core checkout: the shared ones and the test libraries.
const fromCore = ["react", "react-dom", "react-router", "@tanstack/react-query", "@testing-library/react", "@testing-library/user-event"];

function testAliases() {
  return [
    { find: /^@openholm\/admin-sdk$/, replacement: path.join(adminDir, "src/sdk/index.ts") },
    { find: /^@openholm\/admin-sdk\/test$/, replacement: path.join(adminDir, "src/sdk/test.tsx") },
    ...fromCore.map((name) => ({
      find: new RegExp(`^${escape(name)}(/.*)?$`),
      replacement: `${path.join(nodeModules, name)}$1`,
    })),
  ];
}

export function openholmExtension({ entry = "src/index.tsx" } = {}) {
  const testing = Boolean(process.env.VITEST);
  return {
    base: "./",
    resolve: testing ? { alias: testAliases() } : {},
    // Automatic JSX: the bundle imports react/jsx-runtime, which the import map shares.
    oxc: { jsx: { runtime: "automatic", importSource: "react" } },
    build: {
      outDir: "dist",
      emptyOutDir: true,
      manifest: true,
      assetsDir: "assets",
      // The CSP allows font-src 'self' only, so no asset may become a data: URI.
      assetsInlineLimit: 0,
      rollupOptions: {
        input: entry,
        external: (id) => sharedNames.includes(id),
        preserveEntrySignatures: "exports-only",
        output: {
          entryFileNames: "assets/[name]-[hash].js",
          chunkFileNames: "assets/[name]-[hash].js",
          assetFileNames: "assets/[name]-[hash][extname]",
        },
      },
    },
    test: {
      environment: "jsdom",
      setupFiles: [path.join(adminDir, "src/sdk/testSetup.ts")],
      server: { deps: { inline: [/admin\/src\/sdk/] } },
    },
  };
}
