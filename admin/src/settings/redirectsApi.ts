import { useQuery } from "@tanstack/react-query";
import { callJSON } from "../api/client";

// Hand-typed client of the seo module's redirects API: module operations are not in the core's
// generated types. Keep it in step with openholm.com/modules/seo/redirects.go (Redirect, redirectBody, registerAPI).

export interface Redirect {
  id: number;
  // Exact public path with its language prefix.
  from: string;
  // A path on the site or an https:// URL.
  to: string;
  createdBy: number | null;
  // Empty when the account is gone.
  createdByName: string;
  // UTC, 2006-01-02T15:04:05Z.
  createdAt: string;
}

export interface RedirectBody {
  from: string;
  to: string;
}

export const redirectsKey = (site: number) => ["redirects", site] as const;

export function useRedirects(site: number) {
  return useQuery({ queryKey: redirectsKey(site), queryFn: async () => (await callJSON<Redirect[] | null>("GET", `/sites/${site}/redirects`)) ?? [] });
}

export const redirectCalls = (site: number) => ({
  create: (body: RedirectBody) => callJSON<Redirect>("POST", `/sites/${site}/redirects`, body),
  update: (id: number, body: RedirectBody) => callJSON<Redirect>("PUT", `/sites/${site}/redirects/${id}`, body),
  remove: (id: number) => callJSON<void>("DELETE", `/sites/${site}/redirects/${id}`),
});
