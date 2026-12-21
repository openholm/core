import { useQuery } from "@tanstack/react-query";
import { useCallback, useEffect, useState } from "react";
import type { PreviewLink } from "./api";
import { createPreview } from "./api";

// A panel token lives 1 h; it is renewed this long before it runs out.
const RENEW_BEFORE_MS = 5 * 60_000;
// Wait before trying again when a renewal fails while the old link still works.
const RETRY_MS = 30_000;
// Assumed lifetime when the server's expiry cannot be read.
const PANEL_TTL_MS = 60 * 60_000;

// When the link should be replaced; an unreadable expiry counts as one hour after the link was made.
function renewAt(link: PreviewLink, fetchedAt: number): number {
  const at = Date.parse(link.expiresAt);
  return (Number.isFinite(at) ? at : fetchedAt + PANEL_TTL_MS) - RENEW_BEFORE_MS;
}

// The editor's own preview link of an entry. It is kept in the query cache, so leaving Split and coming back
// does not make a new token, and renewed before it expires: by a timer, and on demand (`renewIfDue`) because
// timers stop while the computer sleeps.
export function usePanelLink(site: number, type: string, id: string) {
  const query = useQuery({
    queryKey: ["previewPanel", site, type, id] as const,
    queryFn: () => createPreview(site, type, id, "panel", "1h"),
    staleTime: Infinity,
    gcTime: PANEL_TTL_MS,
    retry: false,
  });
  const { data, dataUpdatedAt, errorUpdatedAt, refetch } = query;
  // Never sooner than RETRY_MS after the last link: a clock far ahead of the server's would otherwise renew in a loop.
  const due = data ? Math.max(renewAt(data, dataUpdatedAt), dataUpdatedAt + RETRY_MS) : 0;
  // A cached link that is already due is not shown: it would only load the expired page.
  const [waitFresh, setWaitFresh] = useState(() => data !== undefined && Date.now() >= due);

  // Resolves true when a new link came (the frame then loads it by itself).
  const renew = useCallback(async () => !(await refetch({ cancelRefetch: false })).isError, [refetch]);

  // A renewal when the link is due, else null.
  const renewIfDue = useCallback((): Promise<boolean> | null => (data && Date.now() >= due ? renew() : null), [data, due, renew]);

  useEffect(() => {
    if (waitFresh) void renew().finally(() => setWaitFresh(false));
    // Only the link found in the cache on mount.
  }, []);

  // The timer; after a failed renewal (error newer than the data) it tries again in RETRY_MS.
  useEffect(() => {
    if (!data) return;
    const failedSince = errorUpdatedAt > dataUpdatedAt;
    const wait = Math.max(due - Date.now(), failedSince ? RETRY_MS : 0);
    const timer = setTimeout(() => void renew(), wait);
    return () => clearTimeout(timer);
  }, [data, due, dataUpdatedAt, errorUpdatedAt, renew]);

  // Back from sleep or another tab: the timer may be late.
  useEffect(() => {
    const check = () => {
      if (document.visibilityState !== "hidden") void renewIfDue();
    };
    document.addEventListener("visibilitychange", check);
    window.addEventListener("focus", check);
    return () => {
      document.removeEventListener("visibilitychange", check);
      window.removeEventListener("focus", check);
    };
  }, [renewIfDue]);

  return {
    link: waitFresh ? null : (data ?? null),
    // No link to show at all; Retry starts again.
    failed: query.isError && !data,
    retry: () => void refetch(),
    renewIfDue,
  };
}
