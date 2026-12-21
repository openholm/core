import { useCallback, useState } from "react";
import { readStored, writeStored } from "./storage";

const keyOf = (site: number) => `openholm.lang.${site}`;

// The working language from what is stored: kept while the site's languages load (undefined), dropped for the
// default once they are known and it is not one of them.
export function pickLanguage(stored: string | null, locales: string[] | undefined, defaultLocale: string): string {
  if (stored === null || stored === "") return defaultLocale;
  if (locales !== undefined && !locales.includes(stored)) return defaultLocale;
  return stored;
}

// The person's working content language on a site ("Content language": the default for lists and new
// documents; an open document keeps its own). Kept in the browser per site; it starts as the site default.
export function useWorkingLanguage(site: number, locales: string[] | undefined, defaultLocale: string): [string, (lang: string) => void] {
  const [picked, setPicked] = useState<{ site: number; lang: string | null }>(() => ({ site, lang: readStored(keyOf(site)) }));
  // Another site reads its own choice.
  const stored = picked.site === site ? picked.lang : readStored(keyOf(site));
  const set = useCallback(
    (lang: string) => {
      writeStored(keyOf(site), lang);
      setPicked({ site, lang });
    },
    [site],
  );
  return [pickLanguage(stored, locales, defaultLocale), set];
}
