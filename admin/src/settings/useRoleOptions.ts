import type { SelectOption } from "../ui";
import { useShell } from "../shell/context";
import { usePermissions, useRoles } from "./api";

// Every role as a select option. A role that grants more than the manager has on this site is shown
// disabled, so the choice is visible but cannot be made; the server still has the last word.
export function useRoleOptions(): { options: SelectOption[]; ready: boolean } {
  const { me, manifest } = useShell();
  const roles = useRoles();
  const permissions = usePermissions();
  if (!roles.data || !permissions.data) return { options: [], ready: false };
  const registered = new Set(permissions.data.map((p) => p.id));
  const own = new Set(manifest.permissions);
  const options = roles.data.map((r) => ({
    value: String(r.id),
    label: r.name,
    disabled: !me.isOwner && r.permissions.some((p) => registered.has(p) && !own.has(p)),
  }));
  return { options, ready: true };
}
