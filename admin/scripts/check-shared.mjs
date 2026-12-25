// Checks a build (dist/) after vite build: index.html has one import map naming exactly the shared libraries
// (sdk/shared.json), and each mapped chunk exports every name its package does, so an extension's imports resolve
// to the admin's own copies. A bundler's CommonJS interop can drop names (React is CommonJS); a missing one would
// fail an extension at load or at its first hook. Run scripts/gen-shared.mjs after a React upgrade.
import fs from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { JSDOM } from "jsdom";

const require = createRequire(import.meta.url);
const dist = path.resolve("dist");
const shared = JSON.parse(fs.readFileSync("sdk/shared.json", "utf8"));
const fail = (msg) => {
  console.error(`check-shared: ${msg}`);
  process.exit(1);
};

const html = fs.readFileSync(path.join(dist, "index.html"), "utf8");
const maps = [...html.matchAll(/<script type="importmap">(.*?)<\/script>/gs)];
if (maps.length !== 1) fail(`index.html has ${maps.length} import maps, want 1`);
if (html.indexOf("importmap") > html.indexOf('<script type="module"')) fail("the import map comes after a module script");
const imports = JSON.parse(maps[0][1]).imports;
const want = Object.keys(shared).sort();
if (JSON.stringify(Object.keys(imports).sort()) !== JSON.stringify(want)) {
  fail(`the import map names ${Object.keys(imports).sort().join(", ")}, want ${want.join(", ")}`);
}

// The admin's chunks touch the page when they load (the API client reads the location): give them one.
const dom = new JSDOM("<!doctype html><html><head></head><body></body></html>", { url: "http://admin.localhost/" });
for (const key of Object.getOwnPropertyNames(dom.window)) {
  if (!(key in globalThis)) {
    try {
      globalThis[key] = dom.window[key];
    } catch {
      // read-only globals of Node stay Node's
    }
  }
}
globalThis.window = dom.window;
globalThis.document = dom.window.document;

// What each name must export: a CommonJS package's names (internals "__…" aside), an ES package's, the SDK's own.
const sdkNames = ["SDK_VERSION", "defineExtension", "useAdmin", "useApi", "t", "Button", "useToast", "frame"];
async function wanted(name) {
  if (name === "@openholm/admin-sdk") return sdkNames;
  const cjs = require(name);
  const names = Object.keys(cjs).filter((n) => n !== "default" && !n.startsWith("__"));
  if (name === "react" || name === "react-dom") names.push("default");
  return names;
}

let bad = false;
for (const name of want) {
  const file = path.join(dist, imports[name].replace(/^\//, ""));
  if (!fs.existsSync(file)) fail(`${name}: ${imports[name]} is not in dist`);
  let mod;
  try {
    mod = await import(pathToFileURL(file).href);
  } catch (err) {
    fail(`${name}: ${imports[name]} does not load: ${err.message}`);
  }
  const missing = (await wanted(name)).filter((n) => !(n in mod));
  if (missing.length > 0) {
    bad = true;
    console.error(`check-shared: ${name} (${imports[name]}) lacks ${missing.join(", ")}`);
  }
}
if (bad) process.exit(1);
const sdk = await import(pathToFileURL(path.join(dist, imports["@openholm/admin-sdk"].replace(/^\//, ""))).href);
const version = /SDK_VERSION = "([^"]+)"/.exec(fs.readFileSync("src/sdk/version.ts", "utf8"))[1];
if (sdk.SDK_VERSION !== version) fail(`the SDK chunk says ${sdk.SDK_VERSION}, src/sdk/version.ts ${version}`);
console.log(`check-shared: OK (${want.length} shared modules, SDK ${version})`);
