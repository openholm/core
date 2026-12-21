import createClient, { type Middleware } from "openapi-fetch";
import { toApiError } from "./errors";
import type { paths } from "./schema";

export const UNAUTHORIZED_EVENT = "openholm:unauthorized";

const middleware: Middleware = {
  onRequest({ request }) {
    if (request.method !== "GET") request.headers.set("X-Openholm", "1");
    return request;
  },
  onResponse({ response, schemaPath }) {
    // A 401 from /auth/* is a normal answer (wrong password, no session yet), not an expired session.
    if (response.status === 401 && !schemaPath.startsWith("/auth/")) {
      window.dispatchEvent(new Event(UNAUTHORIZED_EVENT));
    }
  },
};

interface ApiOptions {
  baseUrl?: string;
  fetch?: typeof globalThis.fetch;
}

// Absolute, so a Request can be built outside a browser page too (tests); in the browser it is the same /api/v1.
// The default fetch is looked up per call, so a test can stub globalThis.fetch after import.
export function createApi({
  baseUrl = new URL("/api/v1", window.location.origin).href,
  fetch = (input, init) => globalThis.fetch(input, init),
}: ApiOptions = {}) {
  const client = createClient<paths>({ baseUrl, credentials: "same-origin", fetch });
  client.use(middleware);
  return client;
}

export const api = createApi();

// A JSON call to a path the generated client has no types for (a module's own routes): path is under /api/v1, body
// is sent as JSON, a 204 answers undefined, a failure throws ApiError. Same rules as the middleware above: X-Openholm on
// writes, a 401 ends the session.
export async function callJSON<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {};
  if (method !== "GET") headers["X-Openholm"] = "1";
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const req = new Request(new URL(`/api/v1${path}`, window.location.origin), {
    method,
    headers,
    credentials: "same-origin",
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const res = await globalThis.fetch(req);
  if (res.status === 401) window.dispatchEvent(new Event(UNAUTHORIZED_EVENT));
  const data: unknown = res.status === 204 ? undefined : await res.json().catch(() => undefined);
  if (!res.ok) throw toApiError(data, res);
  return data as T;
}
