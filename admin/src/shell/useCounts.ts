import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { api } from "../api/client";
import { unwrap } from "../api/errors";

export const countsKey = (site: number) => ["counts", site] as const;

// The bell's numbers (unread Inbox messages, failed scheduled runs). The live refresh reads them again when they change
// (live/useLive.ts); without its stream they are also read when the window gets the focus back.
export function useCounts(site: number | undefined, connected: boolean) {
  const query = useQuery({
    queryKey: countsKey(site ?? 0),
    enabled: site !== undefined,
    queryFn: async () => unwrap(await api.GET("/sites/{site}/counts", { params: { path: { site: site as number } } })),
  });
  const refetch = query.refetch;
  useEffect(() => {
    if (site === undefined || connected) return;
    const again = () => void refetch();
    window.addEventListener("focus", again);
    return () => window.removeEventListener("focus", again);
  }, [site, connected, refetch]);
  return query;
}
