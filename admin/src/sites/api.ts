import { useQuery } from "@tanstack/react-query";
import { api } from "../api/client";
import { unwrap } from "../api/errors";
import type { components } from "../api/schema";

export type SiteRow = components["schemas"]["SiteOut"];

export const sitesKey = ["sites"] as const;

// The sites the person may open, with their languages and last publication.
export function useSites() {
  return useQuery({ queryKey: sitesKey, queryFn: async () => unwrap(await api.GET("/sites")) ?? [] });
}

// The installed themes a new site can use; owners only.
export function useThemes() {
  return useQuery({ queryKey: ["themes"], queryFn: async () => unwrap(await api.GET("/themes")) ?? [] });
}
