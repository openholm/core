import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import { expectOk, unwrap } from "../../api/errors";
import type { components } from "../../api/schema";
import type { ListParams } from "./listParams";

export type SavedView = components["schemas"]["ViewOut"];

const viewsKey = (site: number, type: string) => ["views", site, type] as const;

// The person's saved views of a type's list, by name.
export function viewsQuery(site: number, type: string) {
  return {
    queryKey: viewsKey(site, type),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/views", { params: { path: { site }, query: { type } } })) ?? [],
  };
}

export function useViews(site: number, type: string) {
  return useQuery(viewsQuery(site, type));
}

// Saving, renaming and deleting views; each reads the type's views again.
export function useViewCalls(site: number, type: string) {
  const client = useQueryClient();
  const again = () => void client.invalidateQueries({ queryKey: viewsKey(site, type) });
  return {
    async create(name: string, params: ListParams): Promise<SavedView> {
      const v = unwrap(await api.POST("/sites/{site}/views", { params: { path: { site } }, body: { type, name, params } }));
      again();
      return v;
    },
    async update(id: number, change: { name?: string; params?: ListParams }): Promise<SavedView> {
      const v = unwrap(await api.PUT("/sites/{site}/views/{id}", { params: { path: { site, id } }, body: change }));
      again();
      return v;
    },
    async remove(id: number): Promise<void> {
      expectOk(await api.DELETE("/sites/{site}/views/{id}", { params: { path: { site, id } } }));
      again();
    },
  };
}
