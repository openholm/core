import { useEffect, useState } from "react";
import type { Extension } from "../sdk/types";
import { SDK_LINE, SDK_VERSION } from "../sdk/version";

// A module's admin bundle as the manifest lists it.
export interface ExtensionFiles {
  entry: string;
  css: string[];
}

type Importer = (url: string) => Promise<{ default?: unknown }>;

// A dynamic import the bundler leaves alone: the URL is a module's file, served by the core.
const browserImport: Importer = (url) => import(/* @vite-ignore */ url);
let importer: Importer = browserImport;

// One load per module and entry for the page's life: every screen and widget of the module shares it.
const loads = new Map<string, Promise<Extension>>();
// How the loads ended, so a screen or widget mounted later renders at once.
const settled = new Map<string, LoadState>();

export interface LoadState {
  def?: Extension;
  error?: Error;
}

// Tests put a fake importer in place; null puts the browser's back.
export function setImporter(fn: Importer | null) {
  importer = fn ?? browserImport;
  resetExtensions();
}

// Forgets the loads (tests).
export function resetExtensions() {
  loads.clear();
  settled.clear();
}

function addStyles(hrefs: string[]) {
  for (const href of hrefs) {
    if (document.head.querySelector(`link[data-openholm-ext][href="${CSS.escape(href)}"]`)) continue;
    const link = document.createElement("link");
    link.rel = "stylesheet";
    link.href = href;
    link.dataset.openholmExt = "";
    document.head.append(link);
  }
}

function isExtension(v: unknown): v is Extension {
  return typeof v === "object" && v !== null && typeof (v as { sdk?: unknown }).sdk === "string";
}

// Loads module's admin extension once: its style sheets, then its entry, whose default export is defineExtension's.
// An entry of another SDK line is refused: a stale build that the start check could not see.
export function loadExtension(module: string, files: ExtensionFiles): Promise<Extension> {
  const key = `${module} ${files.entry}`;
  let load = loads.get(key);
  if (!load) {
    addStyles(files.css);
    load = importer(files.entry).then((mod) => {
      const def = mod.default;
      if (!isExtension(def)) throw new Error(`module "${module}": the admin extension's entry does not export defineExtension(…)`);
      if (def.sdk !== SDK_LINE) {
        throw new Error(`module "${module}": the admin extension was built for admin SDK ${def.sdk}, the admin serves ${SDK_VERSION}`);
      }
      return def;
    });
    load.then(
      (def) => settled.set(key, { def }),
      (err: unknown) => settled.set(key, { error: err instanceof Error ? err : new Error(String(err)) }),
    );
    loads.set(key, load);
  }
  return load;
}

// The extension of module as it loads: {} while it loads, then its definition or the error.
export function useExtension(module: string, files: ExtensionFiles): LoadState {
  const key = `${module} ${files.entry}`;
  const [state, setState] = useState<LoadState & { key: string }>(() => ({ key, ...settled.get(key) }));
  const current = state.key === key ? state : { key, ...settled.get(key) };
  const done = current.def !== undefined || current.error !== undefined;
  useEffect(() => {
    if (done) return;
    let live = true;
    loadExtension(module, files).then(
      (def) => live && setState({ key, def }),
      (err: unknown) => live && setState({ key, error: err instanceof Error ? err : new Error(String(err)) }),
    );
    return () => {
      live = false;
    };
    // files is the manifest's object for module; its entry is in the key.
  }, [key, done]);
  return current;
}
