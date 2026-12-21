import { useCallback, useEffect, useState } from "react";
import { useLocation, useSearchParams } from "react-router";
import type { MeSite } from "./context";
import { readStored, writeStored } from "./storage";

export const SITE_KEY = "openholm.site";

// Current site: ?site= on entry (the /admin redirect), else the remembered one, else the first the user has.
// refused is the ?site= value of the entry when the user has no such site (an empty string never counts): another
// site opens then, so the caller says so, and the entry's ?m= (a message of the refused site) is dropped.
export function useCurrentSite(sites: MeSite[]): { site: MeSite | undefined; setSite: (id: number) => void; refused: string | undefined } {
  const [params, setParams] = useSearchParams();
  const [refused] = useState<string | undefined>(() => {
    const raw = params.get("site");
    return raw && !sites.some((s) => String(s.id) === raw) ? raw : undefined;
  });
  const [chosen, setChosen] = useState<number | undefined>(() => {
    for (const raw of [params.get("site"), readStored(SITE_KEY)]) {
      const found = sites.find((s) => String(s.id) === raw);
      if (found) return found.id;
    }
    return undefined;
  });
  const site = sites.find((s) => s.id === chosen) ?? sites[0];
  const siteId = site?.id;

  useEffect(() => {
    if (siteId !== undefined) writeStored(SITE_KEY, String(siteId));
  }, [siteId]);

  // The entry parameter has done its job; keep the address clean.
  const hasParam = params.has("site");
  useEffect(() => {
    if (!hasParam) return;
    const next = new URLSearchParams(params);
    next.delete("site");
    if (refused !== undefined) next.delete("m");
    setParams(next, { replace: true });
  }, [hasParam, params, setParams, refused]);

  // The switcher navigates to "/" carrying the site; it applies once that navigation went through.
  const location = useLocation();
  const requested = (location.state as { site?: unknown } | null)?.site;
  useEffect(() => {
    if (typeof requested === "number" && sites.some((s) => s.id === requested)) setChosen(requested);
  }, [requested, location.key, sites]);

  const setSite = useCallback((id: number) => setChosen(id), []);
  return { site, setSite, refused };
}
