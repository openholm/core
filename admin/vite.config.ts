import { fileURLToPath } from "node:url";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";
import { openholmImportMap, sharedInputs } from "./vite/importmap";

const root = fileURLToPath(new URL(".", import.meta.url));

// The Go core serves the build from admin/dist (embedded); in dev the core stays on openholm-dev:8080.
export default defineConfig({
  plugins: [react(), openholmImportMap()],
  build: {
    outDir: "dist",
    emptyOutDir: true,
    // The CSP allows font-src 'self' only, so no asset may become a data: URI.
    assetsInlineLimit: 0,
    rollupOptions: {
      // The shared libraries of module extensions are entries of their own, so the import map can name their chunks;
      // their exports must survive.
      input: { index: fileURLToPath(new URL("index.html", import.meta.url)), ...sharedInputs(root) },
      preserveEntrySignatures: "exports-only",
    },
  },
  server: {
    port: 5173,
    strictPort: true,
    allowedHosts: ["admin.localhost"],
    proxy: {
      // changeOrigin stays false: the Host header (admin.localhost:5173) reaches the core unchanged.
      "/api": { target: "http://openholm-dev:8080", changeOrigin: false },
      // The module admin extensions, which the core serves from the modules' builds.
      "/assets/ext": { target: "http://openholm-dev:8080", changeOrigin: false },
    },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
  },
});
