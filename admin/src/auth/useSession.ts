import type { QueryClient } from "@tanstack/react-query";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../api/client";
import { ApiError, toApiError, unwrap } from "../api/errors";

export const authStateKey = ["auth", "state"] as const;
type AuthState = { hasUsers: boolean; signedIn: boolean; mail: boolean };

export const meKey = ["me"] as const;

// Who is asking: whether any account exists and whether this browser has a session.
// It is read once; only a sign-in or sign-out changes it, so a focus refetch can never throw away an open editor.
export function useAuthState() {
  return useQuery({
    queryKey: authStateKey,
    queryFn: async () => unwrap(await api.GET("/auth/state")),
    staleTime: Infinity,
  });
}

export function useMe(enabled = true) {
  return useQuery({
    queryKey: meKey,
    queryFn: async () => unwrap(await api.GET("/me")),
    enabled,
  });
}

// After any call that set the session cookie: mark the browser signed in, then refetch what is on screen.
export async function completeSignIn(client: QueryClient) {
  await setSignedIn(client, true);
  await client.invalidateQueries({ predicate: (q) => q.queryKey[0] !== "auth" });
}

// Flips signedIn in the cached auth state and keeps its other fields (mail). A page that never read the state
// (a reset or invite link) has nothing to keep, so the state is read again instead of guessing mail.
export async function setSignedIn(client: QueryClient, signedIn: boolean) {
  const prev = client.getQueryData<AuthState>(authStateKey);
  client.setQueryData<AuthState>(authStateKey, { hasUsers: true, mail: false, ...prev, signedIn });
  if (!prev) await client.invalidateQueries({ queryKey: authStateKey });
}

// Drops everything cached for the previous account; the auth state stays.
export function forgetAccount(client: QueryClient) {
  client.removeQueries({ predicate: (q) => q.queryKey[0] !== "auth" });
}

export type SignInResult =
  | { ok: true }
  | { ok: false; kind: "credentials" }
  | { ok: false; kind: "throttled"; retryAfter?: number }
  | { ok: false; kind: "other" };

export function useSignIn() {
  const client = useQueryClient();
  return async function signIn(email: string, password: string): Promise<SignInResult> {
    let res;
    try {
      res = await api.POST("/auth/sign-in", { body: { email, password } });
    } catch {
      return { ok: false, kind: "other" };
    }
    if (res.response.ok) {
      await completeSignIn(client);
      return { ok: true };
    }
    const err: ApiError = toApiError(res.error, res.response);
    if (err.status === 401) return { ok: false, kind: "credentials" };
    if (err.status === 429) return { ok: false, kind: "throttled", retryAfter: err.retryAfter };
    return { ok: false, kind: "other" };
  };
}
