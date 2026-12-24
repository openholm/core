import { useEffect, useLayoutEffect, useMemo } from "react";
import type { components } from "../api/schema";
import { thumbUrl } from "../media/api";
import type { Manifest } from "../shell/context";
import { SITE_KEY } from "../shell/site";
import { readStored, removeStored, writeStored } from "../shell/storage";
import { applySiteBrand, inWorkspace, readRecord, SITE_BRAND_KEY, type SiteBrandRecord } from "./apply";
import { tokensCss } from "./css";

type BrandInfo = components["schemas"]["BrandInfo"];

// What the selected site changes about the logo; the name stays the installation's.
export type SiteBrand = { logo?: string; logoDark?: string; logoHasName: boolean };

// The record of a manifest: its look as the page needs it, or null when the site changes nothing.
function recordOf(siteId: number, manifest: Manifest): SiteBrandRecord | null {
  const b = manifest.brand;
  if (!b) return null;
  return {
    site: siteId,
    css: b.tokens ? tokensCss(b.tokens.light, b.tokens.dark) : "",
    ...(b.logo ? { logo: thumbUrl(siteId, b.logo.id, b.logo.version) } : {}),
    ...(b.logoDark ? { logoDark: thumbUrl(siteId, b.logoDark.id, b.logoDark.version) } : {}),
    logoHasName: b.logoHasName,
    workspace: manifest.sections.filter((s) => s.area === "workspace").flatMap((s) => s.items.map((i) => i.route)),
  };
}

function logosOf(rec: SiteBrandRecord): SiteBrand {
  return { ...(rec.logo ? { logo: rec.logo } : {}), ...(rec.logoDark ? { logoDark: rec.logoDark } : {}), logoHasName: rec.logoHasName };
}

// The record kept from the last load when it is the site's (and null otherwise).
function storedFor(siteId: number | undefined): SiteBrandRecord | null {
  const rec = readRecord();
  return rec !== null && rec.site === siteId ? rec : null;
}

// The logos the page can show before any request is answered: those of the site the shell will open, off Workspace.
export function storedSiteBrand(path: string): SiteBrand | null {
  const raw = readStored(SITE_KEY);
  const rec = storedFor(raw === null ? undefined : Number(raw));
  return rec === null || inWorkspace(rec.workspace, path) ? null : logosOf(rec);
}

// The site's logos laid over the installation's: a site logo with no dark one serves both themes, a site with only
// a dark one keeps the installation's light one.
export function brandLogos(inst: BrandInfo, site: SiteBrand | null): SiteBrand {
  if (site === null || (!site.logo && !site.logoDark)) {
    return {
      ...(inst.logo ? { logo: inst.logo } : {}),
      ...(inst.logoDark ? { logoDark: inst.logoDark } : {}),
      logoHasName: inst.logoHasName,
    };
  }
  const logo = site.logo ?? inst.logo ?? undefined;
  const logoDark = site.logoDark ?? site.logo ?? undefined;
  return { ...(logo ? { logo } : {}), ...(logoDark ? { logoDark } : {}), logoHasName: site.logoHasName };
}

// Keeps the page in step with the selected site's brand: the token <style> and the record kept for the next load
// follow the manifest, and Workspace screens (which speak for the installation) get none of it. Returns the site's
// logos for the top bar; until the manifest arrives that is the stored record's.
export function useSiteBrand(siteId: number | undefined, manifest: Manifest | undefined, path: string): SiteBrand | null {
  const fresh = useMemo(() => (siteId !== undefined && manifest ? recordOf(siteId, manifest) : undefined), [siteId, manifest]);
  // Read once per site: the record the last load left, used only while there is no manifest yet.
  const stored = useMemo(() => storedFor(siteId), [siteId]);
  const shown = fresh === undefined ? stored : fresh;
  const away = shown !== null && inWorkspace(shown.workspace, path);

  useEffect(() => {
    if (fresh === undefined) return;
    if (fresh === null) removeStored(SITE_BRAND_KEY);
    else writeStored(SITE_BRAND_KEY, JSON.stringify(fresh));
  }, [fresh]);

  // A layout effect, so the tokens change in the commit that changes the logos, not a frame after it.
  useLayoutEffect(() => {
    applySiteBrand(shown !== null && !away ? shown : null);
  }, [shown, away]);

  // Leaving the shell (sign-out, a session that ended) leaves the installation's look.
  useLayoutEffect(() => () => applySiteBrand(null), []);

  return shown === null || away ? null : logosOf(shown);
}
