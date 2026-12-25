import { useMemo } from "react";
import { callJSON } from "../api/client";

export interface Api {
  // A JSON call under /api/v1 with the admin's rules: X-Openholm on writes, a 401 ends the session, a failure throws
  // ApiError with the server's problem detail; a 204 answers undefined.
  request<T>(method: string, path: string, body?: unknown): Promise<T>;
  // The URL of a plain GET under /api/v1, for links (a CSV, a zip).
  downloadUrl(path: string): string;
}

const api: Api = {
  request: (method, path, body) => callJSON(method, path, body),
  downloadUrl: (path) => `/api/v1${path}`,
};

// The admin API for a module's own operations, which are not in the core's typed client.
export function useApi(): Api {
  return useMemo(() => api, []);
}

// The absolute URL of an admin path ("/x/seo/redirects"), for links to copy.
export function adminUrl(path: string): string {
  return new URL(path, window.location.origin).href;
}
