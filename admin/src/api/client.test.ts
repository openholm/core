import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "./errors";
import { callJSON, createApi, UNAUTHORIZED_EVENT } from "./client";

// Requests reach the stub as a Request; baseUrl is absolute because Node cannot resolve a relative one.
function setup(status = 200) {
  const seen: Request[] = [];
  const fetch = vi.fn(async (input: Request | URL | string) => {
    seen.push(input as Request);
    return new Response("{}", { status, headers: { "Content-Type": "application/json" } });
  });
  const api = createApi({ baseUrl: "http://admin.test/api/v1", fetch });
  const unauthorized = vi.fn();
  window.addEventListener(UNAUTHORIZED_EVENT, unauthorized);
  listeners.push(unauthorized);
  return { api, seen, unauthorized };
}

const listeners: (() => void)[] = [];

afterEach(() => {
  for (const l of listeners.splice(0)) window.removeEventListener(UNAUTHORIZED_EVENT, l);
  vi.restoreAllMocks();
});

describe("api client", () => {
  it("adds X-Openholm on a non-GET call", async () => {
    const { api, seen } = setup();
    await api.POST("/auth/sign-out");
    expect(seen[0]?.headers.get("X-Openholm")).toBe("1");
  });

  it("does not add X-Openholm on a GET call", async () => {
    const { api, seen } = setup();
    await api.GET("/me");
    expect(seen[0]?.headers.get("X-Openholm")).toBeNull();
  });

  it("sends the session cookie to the same origin only", async () => {
    const { api, seen } = setup();
    await api.GET("/me");
    expect(seen[0]?.credentials).toBe("same-origin");
  });

  it("fires openholm:unauthorized on a 401 outside /auth", async () => {
    const { api, unauthorized } = setup(401);
    await api.GET("/me");
    expect(unauthorized).toHaveBeenCalledOnce();
  });

  it("does not fire openholm:unauthorized on a 401 from /auth/sign-in", async () => {
    const { api, unauthorized } = setup(401);
    await api.POST("/auth/sign-in", { body: { email: "a@b.c", password: "x" } });
    expect(unauthorized).not.toHaveBeenCalled();
  });
});

describe("callJSON", () => {
  function stub(status: number, body?: unknown) {
    const seen: Request[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: Request) => {
        seen.push(input);
        return new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
      }),
    );
    const unauthorized = vi.fn();
    window.addEventListener(UNAUTHORIZED_EVENT, unauthorized);
    listeners.push(unauthorized);
    return { seen, unauthorized };
  }
  afterEach(() => vi.unstubAllGlobals());

  it("a GET carries no X-Openholm and no body, and answers the JSON", async () => {
    const { seen } = stub(200, { a: 1 });
    expect(await callJSON<{ a: number }>("GET", "/modules/x/1/things")).toEqual({ a: 1 });
    expect(seen[0]?.url).toBe(new URL("/api/v1/modules/x/1/things", window.location.origin).href);
    expect(seen[0]?.headers.get("X-Openholm")).toBeNull();
    expect(seen[0]?.credentials).toBe("same-origin");
  });

  it("a write carries X-Openholm and the body as JSON", async () => {
    const { seen } = stub(200, {});
    await callJSON("POST", "/modules/x/1/things", { name: "n" });
    expect(seen[0]?.headers.get("X-Openholm")).toBe("1");
    expect(seen[0]?.headers.get("Content-Type")).toBe("application/json");
    expect(await seen[0]?.text()).toBe('{"name":"n"}');
  });

  it("a 204 answers undefined", async () => {
    stub(204);
    expect(await callJSON<void>("DELETE", "/modules/x/1/things/2")).toBeUndefined();
  });

  it("a failure throws the ApiError of the problem", async () => {
    stub(422, { code: "invalid_thing", title: "Invalid" });
    await expect(callJSON("PUT", "/modules/x/1/things/2", {})).rejects.toMatchObject({ status: 422, code: "invalid_thing" });
    await expect(callJSON("PUT", "/modules/x/1/things/2", {})).rejects.toBeInstanceOf(ApiError);
  });

  it("a 401 fires openholm:unauthorized", async () => {
    const { unauthorized } = stub(401, { code: "unauthorized" });
    await expect(callJSON("GET", "/modules/x/1/things")).rejects.toBeInstanceOf(ApiError);
    expect(unauthorized).toHaveBeenCalledOnce();
  });
});
