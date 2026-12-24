import type { components } from "../api/schema";
import { SITE_KEY } from "../shell/site";
import { readStored } from "../shell/storage";
import { setProductName } from "../i18n/t";

type BrandInfo = components["schemas"]["BrandInfo"];

// The site's override kept for the next load, so the first paint already has it.
export const SITE_BRAND_KEY = "openholm.siteBrand";

export type SiteBrandRecord = {
  site: number;
  css: string;
  logo?: string;
  logoDark?: string;
  logoHasName: boolean;
  // The Workspace routes of the last manifest; the site brand does not apply there.
  workspace: string[];
};

const STYLE_ID = "openholm-site-brand";
const ICON_ID = "openholm-brand-icon";

let defaultTitle: string | undefined;

// The installation's name, favicon and the product name of the texts. Nothing set leaves the page as the HTML has it.
export function applyInstallationBrand(b: BrandInfo): void {
  defaultTitle ??= document.title;
  setProductName(b.name);
  document.title = b.name !== "" ? b.name : defaultTitle;
  document.getElementById(ICON_ID)?.remove();
  if (b.favicon) {
    const link = document.createElement("link");
    link.id = ICON_ID;
    link.rel = "icon";
    link.href = b.favicon;
    document.head.appendChild(link);
  }
}

// Puts the site's token rules last in <head>, so they beat the installation's stylesheet by order; null removes them.
export function applySiteBrand(rec: SiteBrandRecord | null): void {
  let style = document.getElementById(STYLE_ID);
  // A site with only a logo has no tokens: nothing to put in <head>.
  if (rec === null || rec.css === "") {
    style?.remove();
    return;
  }
  style ??= document.createElement("style");
  style.id = STYLE_ID;
  style.textContent = rec.css;
  // Appending an element already in the document moves it, so a repeat call keeps one style and keeps it last.
  document.head.appendChild(style);
}

// The screens shown without a session: they always carry the installation's brand, never a site's.
const preSession = ["/sign-in", "/reset", "/invite"];

// Applies the stored record before React renders, when it belongs to the site the shell will open and the route is
// neither a Workspace one nor a pre-session one. The manifest replaces or removes it afterwards.
export function applyStoredSiteBrand(path: string): void {
  const rec = readRecord();
  if (rec === null || readStored(SITE_KEY) !== String(rec.site)) return;
  if (inWorkspace(preSession, path)) return;
  if (inWorkspace(rec.workspace, path)) return;
  applySiteBrand(rec);
}

// Whether path is one of the Workspace routes or below one.
export function inWorkspace(routes: string[], path: string): boolean {
  return routes.some((w) => path === w || path.startsWith(w.endsWith("/") ? w : w + "/"));
}

export function readRecord(): SiteBrandRecord | null {
  const raw = readStored(SITE_BRAND_KEY);
  if (raw === null) return null;
  try {
    const rec = JSON.parse(raw) as Partial<SiteBrandRecord> | null;
    if (!rec || typeof rec.site !== "number" || typeof rec.css !== "string" || !Array.isArray(rec.workspace)) return null;
    return rec as SiteBrandRecord;
  } catch {
    return null;
  }
}
