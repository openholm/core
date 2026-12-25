import path from "node:path";
import { describe, expect, it } from "vitest";
import { buildImports, devImports, injectImportMap, openholmImportMap, sharedInputs } from "./importmap";

const names = ["react", "react/jsx-runtime", "react-dom", "react-dom/client", "react-router", "@tanstack/react-query", "@openholm/admin-sdk"];
const root = "/w/admin";
const html = `<!doctype html><html lang="en"><head><meta charset="utf-8" /><title>Openholm admin</title><script type="module" crossorigin src="/assets/index-1.js"></script></head><body><div id="root"></div></body></html>`;

// A bundle as Rollup hands it to transformIndexHtml: the app's entry, one entry chunk per shared module, a plain chunk.
function fakeBundle() {
  const bundle: Record<string, { type: string; isEntry?: boolean; facadeModuleId?: string | null; fileName: string }> = {
    "assets/index-1.js": { type: "chunk", isEntry: true, facadeModuleId: path.join(root, "index.html"), fileName: "assets/index-1.js" },
    "assets/react-9.js": { type: "chunk", isEntry: false, facadeModuleId: null, fileName: "assets/react-9.js" },
    "assets/index.css": { type: "asset", fileName: "assets/index.css" },
  };
  for (const [entry, src] of Object.entries(sharedInputs(root))) {
    bundle[`assets/${entry}-h.js`] = { type: "chunk", isEntry: true, facadeModuleId: src, fileName: `assets/${entry}-h.js` };
  }
  return bundle;
}

function mapOf(out: string): Record<string, string> {
  const m = /<script type="importmap">(.*?)<\/script>/s.exec(out);
  expect(m).not.toBeNull();
  return (JSON.parse(m![1]!) as { imports: Record<string, string> }).imports;
}

describe("import map", () => {
  it("maps exactly the shared names to their hashed entry chunks, before the module script", async () => {
    const plugin = openholmImportMap();
    (plugin.configResolved as (c: unknown) => void)({ root, base: "/" });
    const hook = plugin.transformIndexHtml as { handler: (html: string, ctx: unknown) => string };
    const out = hook.handler(html, { bundle: fakeBundle() });
    expect(out.match(/type="importmap"/g)).toHaveLength(1);
    expect(out.indexOf("importmap")).toBeLessThan(out.indexOf('<script type="module"'));
    const imports = mapOf(out);
    expect(Object.keys(imports).sort()).toEqual([...names].sort());
    expect(imports["react"]).toBe("/assets/shared-react-h.js");
    expect(imports["react-dom/client"]).toBe("/assets/shared-react-dom-client-h.js");
    expect(imports["@openholm/admin-sdk"]).toBe("/assets/shared-sdk-h.js");
  });

  it("maps to the source modules in dev", () => {
    const plugin = openholmImportMap();
    (plugin.configResolved as (c: unknown) => void)({ root, base: "/" });
    const hook = plugin.transformIndexHtml as { handler: (html: string, ctx: unknown) => string };
    const dev = `<html><head><script type="module" src="/@vite/client"></script></head><body></body></html>`;
    const out = hook.handler(dev, { server: {} });
    expect(out.indexOf("importmap")).toBeLessThan(out.indexOf("/@vite/client"));
    expect(mapOf(out)).toEqual(devImports());
    expect(devImports()["react/jsx-runtime"]).toBe("/src/sdk/shared/jsx-runtime.js");
  });

  it("fails a build that lacks a shared entry chunk", () => {
    const bundle = fakeBundle();
    delete bundle["assets/shared-react-query-h.js"];
    expect(() => buildImports(bundle, root)).toThrow(/@tanstack\/react-query/);
  });

  it("needs a head", () => {
    expect(() => injectImportMap("<p>x</p>", {})).toThrow(/head/);
  });
});
