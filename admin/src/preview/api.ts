import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../api/client";
import { expectOk, unwrap } from "../api/errors";
import type { components } from "../api/schema";

export type PreviewLink = components["schemas"]["PreviewLinkOut"];
export type ShareLink = components["schemas"]["ShareLinkOut"];
export type ShareTtl = "24h" | "72h" | "168h";

const sharesKey = (site: number, type: string, id: string) => ["previews", site, type, id] as const;

// The preview address in the theme of a theme test; null leaves the parameter out, which shows the current theme.
export function withTheme(url: string, theme: string | null): string {
  const u = new URL(url);
  if (theme === null) u.searchParams.delete("theme");
  else u.searchParams.set("theme", theme);
  return u.toString();
}

// A preview link of the entry's draft: `panel` for the editor's own frame (1 h), `share` to pass around.
// showContact (share only): the guest sees the author's name and email.
export async function createPreview(site: number, type: string, id: string, kind: "panel" | "share", ttl: "1h" | ShareTtl, showContact?: boolean): Promise<PreviewLink> {
  const body = showContact === undefined ? { kind, ttl } : { kind, ttl, showContact };
  return unwrap(await api.POST("/sites/{site}/collections/{type}/entries/{id}/preview", { params: { path: { site, type, id } }, body }));
}

// The entry's share links that still work.
export function useShareLinks(site: number, type: string, id: string, enabled: boolean) {
  return useQuery({
    queryKey: sharesKey(site, type, id),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/collections/{type}/entries/{id}/previews", { params: { path: { site, type, id } } })) ?? [],
    enabled,
  });
}

// Share link calls of one entry; the list is refetched after each.
export function useShareCalls(site: number, type: string, id: string) {
  const client = useQueryClient();
  const changed = () => client.invalidateQueries({ queryKey: sharesKey(site, type, id) });
  return {
    async create(ttl: ShareTtl, showContact: boolean): Promise<PreviewLink> {
      const link = await createPreview(site, type, id, "share", ttl, showContact);
      void changed();
      return link;
    },
    async revoke(tokenId: string): Promise<void> {
      expectOk(await api.DELETE("/sites/{site}/collections/{type}/entries/{id}/previews/{tokenId}", { params: { path: { site, type, id, tokenId } } }));
      void changed();
    },
  };
}
