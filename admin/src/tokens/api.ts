import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../api/client";
import { ApiError, expectOk, unwrap } from "../api/errors";
import type { components } from "../api/schema";

export type Token = components["schemas"]["TokenOut"];
export type TokenCreate = components["schemas"]["TokenCreateInBody"];

const tokensKey = (all: boolean) => ["tokens", all] as const;

// all: every user's tokens (owners only); otherwise the signed-in user's own.
export function useTokens(all: boolean) {
  return useQuery({
    queryKey: tokensKey(all),
    queryFn: async () => unwrap(await api.GET("/tokens", { params: { query: { all } } })) ?? [],
  });
}

// Create and revoke: the call, then every token list reads again. The secret is returned to the caller only and is
// never put in the query cache.
export function useTokenActions() {
  const client = useQueryClient();
  const refresh = () => client.invalidateQueries({ queryKey: ["tokens"] });
  return {
    async create(body: TokenCreate) {
      try {
        return unwrap(await api.POST("/tokens", { body }));
      } finally {
        void refresh();
      }
    },
    async revoke(id: number) {
      try {
        expectOk(await api.DELETE("/tokens/{id}", { params: { path: { id } } }));
      } finally {
        void refresh();
      }
    },
  };
}

export function isForbidden(err: unknown): boolean {
  return err instanceof ApiError && err.status === 403;
}

// A token that no longer works: revoked, or past its expiry.
export function isDead(token: Token, now = Date.now()): boolean {
  return !!token.revokedAt || (!!token.expiresAt && Date.parse(token.expiresAt) <= now);
}

// The API wants "2006-01-02T15:04:05Z": no fraction of a second.
export function apiTime(d: Date): string {
  return d.toISOString().replace(/\.\d{3}Z$/, "Z");
}

// The URL of the MCP endpoint: the admin's own origin plus /mcp.
export function mcpUrl(): string {
  return `${window.location.origin}/mcp`;
}

// Client setup lines. They read the secret from OPENHOLM_TOKEN and never contain it.
export function snippets(url: string) {
  return {
    claude: `{
  "mcpServers": {
    "openholm": {
      "type": "http",
      "url": "${url}",
      "headers": { "Authorization": "Bearer \${OPENHOLM_TOKEN}" }
    }
  }
}`,
    codex: `[mcp_servers.openholm]
url = "${url}"
bearer_token_env_var = "OPENHOLM_TOKEN"`,
    opencode: `{
  "mcp": {
    "openholm": {
      "type": "remote",
      "url": "${url}",
      "headers": { "Authorization": "Bearer {env:OPENHOLM_TOKEN}" }
    }
  }
}`,
  };
}
