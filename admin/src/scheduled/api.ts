import type { QueryClient } from "@tanstack/react-query";
import { useQuery } from "@tanstack/react-query";
import { api } from "../api/client";
import { unwrap } from "../api/errors";
import type { components } from "../api/schema";

export type ScheduleRow = components["schemas"]["ScheduleRowOut"];

const schedulesKey = (site: number) => ["schedules", site] as const;

// The site's scheduled publishes and unpublishes of the types the person may publish, by time; failed runs stay
// until they are dismissed.
export function useSchedules(site: number, enabled = true) {
  return useQuery({
    queryKey: schedulesKey(site),
    enabled,
    queryFn: async () => unwrap(await api.GET("/sites/{site}/schedules", { params: { path: { site } } })) ?? [],
  });
}

// What a cancel or a dismiss moves: the list, the menu's item and its badge, the bell, and the lists and editors of
// entries (their Scheduled notes).
export async function refreshSchedules(client: QueryClient, site: number) {
  await Promise.all(["schedules", "manifest", "counts", "entries", "entry"].map((key) => client.invalidateQueries({ queryKey: [key, site] })));
}

// Drops the schedules of the rows (a failed one is dismissed the same way), one call per entry. Every row is tried;
// the number that failed comes back.
export async function unscheduleRows(site: number, rows: Pick<ScheduleRow, "type" | "entryId" | "action">[]): Promise<number> {
  let failed = 0;
  for (const r of rows) {
    try {
      unwrap(
        await api.DELETE("/sites/{site}/collections/{type}/entries/{id}/schedule", {
          params: { path: { site, type: r.type, id: r.entryId }, query: { action: r.action } },
        }),
      );
    } catch {
      failed++;
    }
  }
  return failed;
}
