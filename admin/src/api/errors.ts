import type { components } from "./schema";

export type Problem = components["schemas"]["Problem"];

// A failed API call: HTTP status, the stable code of the problem and the Retry-After wait in seconds.
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string | undefined,
    readonly problem: Problem | undefined,
    readonly retryAfter?: number,
  ) {
    super(code ?? `HTTP ${status}`);
  }

  // True when a field error points at the given JSON pointer, e.g. "/password".
  hasField(pointer: string): boolean {
    return this.problem?.errors?.some((e) => e.location === pointer) ?? false;
  }
}

interface Result<T> {
  data?: T;
  error?: unknown;
  response: Response;
}

export function toApiError(error: unknown, response: Response): ApiError {
  const problem = typeof error === "object" && error !== null ? (error as Problem) : undefined;
  const wait = Number.parseInt(response.headers.get("Retry-After") ?? "", 10);
  return new ApiError(response.status, problem?.code, problem, Number.isFinite(wait) ? wait : undefined);
}

// Returns the body of a successful call or throws ApiError.
export function unwrap<T>({ data, error, response }: Result<T>): T {
  if (!response.ok || data === undefined) throw toApiError(error, response);
  return data;
}

// For calls that answer 204: resolves on success, throws ApiError otherwise.
export function expectOk({ error, response }: Result<unknown>): void {
  if (!response.ok) throw toApiError(error, response);
}
