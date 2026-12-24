import type { QueryClient } from "@tanstack/react-query";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../api/client";
import { ApiError, toApiError, unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { applyInstallationBrand, applySiteBrand, SITE_BRAND_KEY } from "../brand/apply";
import { removeStored } from "../shell/storage";

export const authStateKey = ["auth", "state"] as const;
type BrandInfo = components["schemas"]["BrandInfo"];
type AuthState = { hasUsers: boolean; signedIn: boolean; mail: boolean; brand: BrandInfo };

// What a state without a brand reads as: nothing set, the page as the HTML has it.
export const noBrand: BrandInfo = { name: "", logoHasName: false, signInNote: "", logo: null, logoDark: null, favicon: null };

export const meKey = ["me"] as const;

// Who is asking: whether any account exists and whether this browser has a session.
// It is read once; only a sign-in or sign-out changes it, so a focus refetch can never throw away an open editor.
export function useAuthState() {
  return useQuery({
    queryKey: authStateKey,
    queryFn: async () => {
      const state = unwrap(await api.GET("/auth/state"));
      // The page's name, title and icon follow the installation as soon as it is known.
      applyInstallationBrand(state.brand ?? noBrand);
      // A session that ended (or a link page) shows the installation's brand: the last site's look is dropped.
      if (!state.signedIn) {
        removeStored(SITE_BRAND_KEY);
        applySiteBrand(null);
      }
      return state;
    },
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
  client.setQueryData<AuthState>(authStateKey, { hasUsers: true, mail: false, brand: noBrand, ...prev, signedIn });
  // The site's look belongs to the signed-in session: the next person on this browser starts from the installation's.
  if (!signedIn) {
    removeStored(SITE_BRAND_KEY);
    applySiteBrand(null);
  }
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
