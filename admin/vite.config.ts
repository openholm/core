import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// The Go core serves the build from admin/dist (embedded); in dev the core stays on openholm-dev:8080.
export default defineConfig({
  plugins: [react()],
  build: {
    outDir: "dist",
    emptyOutDir: true,
    // The CSP allows font-src 'self' only, so no asset may become a data: URI.
    assetsInlineLimit: 0,
  },
  server: {
    port: 5173,
    strictPort: true,
    allowedHosts: ["admin.localhost"],
    proxy: {
      // changeOrigin stays false: the Host header (admin.localhost:5173) reaches the core unchanged.
      "/api": { target: "http://openholm-dev:8080", changeOrigin: false },
    },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
  },
});
