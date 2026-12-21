import { vi } from "vitest";

type Handler = (req: Request) => Response | Promise<Response>;

export function json(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });
}

export function problem(status: number, code: string, extra: Record<string, unknown> = {}, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify({ status, code, title: code, ...extra }), {
    status,
    headers: { "Content-Type": "application/problem+json", ...headers },
  });
}

export const noContent = () => new Response(null, { status: 204 });

export interface MockApi {
  // Every request seen so far, as "METHOD /path".
  calls: string[];
  bodies: Record<string, unknown[]>;
  count: (key: string) => number;
}

// Stubs the global fetch with a route table keyed "METHOD /path" (no /api/v1 prefix, no query string).
export function mockApi(routes: Record<string, Handler>): MockApi {
  const api: MockApi = {
    calls: [],
    bodies: {},
    count: (key) => api.calls.filter((c) => c === key).length,
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: Request | URL | string) => {
      const req = input as Request;
      const path = new URL(req.url).pathname.replace(/^\/api\/v1/, "");
      const key = `${req.method} ${path}`;
      api.calls.push(key);
      if (req.method !== "GET") {
        const text = await req.clone().text();
        (api.bodies[key] ??= []).push(text ? JSON.parse(text) : undefined);
      }
      const handler = routes[key];
      return handler ? handler(req) : problem(404, "not_found");
    }),
  );
  return api;
}
