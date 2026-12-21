import { useQuery } from "@tanstack/react-query";
import { api } from "../api/client";
import { unwrap } from "../api/errors";
import { addMessages } from "../i18n/t";

// The menu, permissions and collection schemas of one site; each site has its own cache entry.
export function useManifest(siteId: number | undefined) {
  return useQuery({
    queryKey: ["manifest", siteId],
    queryFn: async () => {
      const manifest = unwrap(await api.GET("/sites/{site}/manifest", { params: { path: { site: siteId as number } } }));
      // The modules' strings join the dictionary before any screen renders with this manifest.
      addMessages(manifest.strings ?? {});
      return manifest;
    },
    enabled: siteId !== undefined,
  });
}
