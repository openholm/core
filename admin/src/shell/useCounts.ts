import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { api } from "../api/client";
import { unwrap } from "../api/errors";

export const countsKey = (site: number) => ["counts", site] as const;

const EVERY = 60_000;

// The bell's numbers (unread Inbox messages, failed scheduled runs): read every minute and when the tab gets the focus
// back, so a new submission shows without a reload.
export function useCounts(site: number | undefined) {
  const query = useQuery({
    queryKey: countsKey(site ?? 0),
    enabled: site !== undefined,
    refetchInterval: EVERY,
    queryFn: async () => unwrap(await api.GET("/sites/{site}/counts", { params: { path: { site: site as number } } })),
  });
  const refetch = query.refetch;
  useEffect(() => {
    if (site === undefined) return;
    const again = () => void refetch();
    window.addEventListener("focus", again);
    return () => window.removeEventListener("focus", again);
  }, [site, refetch]);
  return query;
}
