import { useQuery } from "@tanstack/react-query";
import { api } from "../api/client";
import { unwrap } from "../api/errors";
import type { components } from "../api/schema";

export type Locale = components["schemas"]["LocaleOut"];

export const localesKey = (site: number) => ["locales", site] as const;

// The site's languages in order, the default first (Languages screen, per-language settings).
export function useLocales(site: number) {
  return useQuery({
    queryKey: localesKey(site),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/locales", { params: { path: { site } } })) ?? [],
  });
}
