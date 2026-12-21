import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../api/client";
import { ApiError, unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { t } from "../i18n/t";

export type Person = components["schemas"]["Person"];
export type Role = components["schemas"]["RoleOut"];
export type Permission = components["schemas"]["PermissionOut"];

export const peopleKey = (site: number) => ["people", site] as const;
export const rolesKey = ["roles"] as const;
export const permissionsKey = ["permissions"] as const;

export function usePeople(site: number) {
  return useQuery({
    queryKey: peopleKey(site),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/people", { params: { path: { site } } })) ?? [],
  });
}

export function useRoles() {
  return useQuery({ queryKey: rolesKey, queryFn: async () => unwrap(await api.GET("/roles")) ?? [] });
}

export function usePermissions() {
  return useQuery({ queryKey: permissionsKey, queryFn: async () => unwrap(await api.GET("/permissions")) ?? [] });
}

// Roles and the people lists change together (a role's user count follows assignments).
export function useRefresh() {
  const client = useQueryClient();
  return {
    people: () => client.invalidateQueries({ queryKey: ["people"] }),
    roles: () => client.invalidateQueries({ queryKey: rolesKey }),
  };
}

export function problemText(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case "role_too_strong":
        return t("people.roleTooStrong");
      case "own_role":
        return t("people.ownRole");
      case "last_owner":
        return t("people.lastOwner");
      case "role_in_use":
        return t("roles.inUseError");
      case "locale_scope":
        // The server names which languages the manager may give.
        return err.problem?.detail || t("people.locales.scopeFailed");
    }
    if (err.status === 403) return t("problem.forbidden");
    if (err.status === 404) return t("problem.notFound");
  }
  return t("problem.generic");
}
