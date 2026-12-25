/// <reference types="node" />
import fs from "node:fs";
import path from "node:path";
import type { Plugin, ViteDevServer } from "vite";
import shared from "../sdk/shared.json" with { type: "json" };

// The shared libraries module extensions import by bare name (sdk/shared.json): bare name → file in src/sdk/shared.
export const sharedNames: Record<string, string> = shared;

// The entry name of a shared module in the build's input ("shared-react-dom-client").
export function sharedEntryName(file: string): string {
  return "shared-" + file.replace(/\.js$/, "");
}

// The build's input entries of the shared modules, by entry name.
export function sharedInputs(root: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const file of Object.values(sharedNames)) out[sharedEntryName(file)] = path.join(root, "src/sdk/shared", file);
  return out;
}

// The import map's imports in dev: the shared modules' source, which Vite serves from the deps it prebundled for the
// admin itself, so the page keeps one copy of each.
export function devImports(): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [name, file] of Object.entries(sharedNames)) out[name] = `/src/sdk/shared/${file}`;
  return out;
}

interface BundleChunk {
  type: string;
  isEntry?: boolean;
  facadeModuleId?: string | null;
  fileName: string;
}

// The import map's imports of a build: the hashed entry chunk of each shared module. A shared module without its
// chunk is an error: an extension importing it would fail at load.
export function buildImports(bundle: Record<string, BundleChunk>, root: string, base = "/"): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [name, file] of Object.entries(sharedNames)) {
    const src = path.join(root, "src/sdk/shared", file);
    const chunk = Object.values(bundle).find((c) => c.type === "chunk" && c.isEntry && c.facadeModuleId === src);
    if (!chunk) throw new Error(`import map: no entry chunk for ${name} (${src})`);
    out[name] = base + chunk.fileName;
  }
  return out;
}

// Puts the import map first in <head>: it must come before every module script, Vite's own dev client included.
export function injectImportMap(html: string, imports: Record<string, string>): string {
  const map = `<script type="importmap">${JSON.stringify({ imports })}</script>`;
  const at = html.search(/<head[^>]*>/i);
  if (at < 0) throw new Error("import map: index.html has no <head>");
  const end = html.indexOf(">", at) + 1;
  return html.slice(0, end) + map + html.slice(end);
}

// The dirs OPENHOLM_EXT_WATCH names: colon-separated paths, "*" allowed in a segment
// ("/w/openholm/modules/*/admin/dist").
export function watchDirs(spec: string | undefined): string[] {
  if (!spec) return [];
  const out: string[] = [];
  for (const pattern of spec.split(":").filter(Boolean)) {
    out.push(...(pattern.includes("*") ? fs.globSync(pattern) : [pattern]).filter((d) => fs.existsSync(d)));
  }
  return out;
}

// Reloads the page when a module's admin build changes (dev): pnpm build --watch writes several files, so a burst
// makes one reload.
function watchExtensions(server: ViteDevServer, dirs: string[]) {
  if (dirs.length === 0) return;
  server.watcher.add(dirs);
  let timer: ReturnType<typeof setTimeout> | undefined;
  const changed = (file: string) => {
    if (!dirs.some((d) => file === d || file.startsWith(d + path.sep))) return;
    clearTimeout(timer);
    timer = setTimeout(() => server.ws.send({ type: "full-reload" }), 300);
  };
  server.watcher.on("add", changed);
  server.watcher.on("change", changed);
  server.watcher.on("unlink", changed);
}

// openholmImportMap writes the import map of the shared libraries into index.html: in a build the hashed entry chunks
// (the Go core allows that inline script by its hash), in dev the source modules. In dev it also reloads the page
// when an extension's build changes.
export function openholmImportMap(): Plugin {
  let root = "";
  let base = "/";
  return {
    name: "openholm-import-map",
    configResolved(config) {
      root = config.root;
      base = config.base;
    },
    configureServer(server) {
      watchExtensions(server, watchDirs(process.env.OPENHOLM_EXT_WATCH));
    },
    transformIndexHtml: {
      order: "post",
      handler(html, ctx) {
        const imports = ctx.bundle ? buildImports(ctx.bundle as Record<string, BundleChunk>, root, base) : devImports();
        return injectImportMap(html, imports);
      },
    },
  };
}
