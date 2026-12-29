import { Pencil, Plus, Trash2 } from "lucide-react";
import { useState } from "react";
import { api } from "../api/client";
import { expectOk } from "../api/errors";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { useLeaveGuard } from "../shell/useLeaveGuard";
import { Button, InlineAlert, Menu, Skeleton, useConfirm, useToast } from "../ui";
import type { MenuItem } from "../ui";
import { RoleEditor } from "./RoleEditor";
import type { Permission, Role } from "./api";
import { problemText, usePermissions, useRefresh, useRoles } from "./api";
import styles from "./settings.module.css";

type Editor = { role?: Role } | null;

const sameSet = (a: string[], b: string[]) => a.length === b.length && a.every((x) => b.includes(x));

// /settings/roles: permissions (rows, grouped) by roles (columns). Owners tick boxes and save; others only read.
export function Roles() {
  const { me } = useShell();
  const roles = useRoles();
  const permissions = usePermissions();
  const refresh = useRefresh();
  const toast = useToast();
  const { confirm, dialog } = useConfirm();
  // Unsaved changes: role id -> the permissions it will have.
  const [draft, setDraft] = useState<Record<number, string[]>>({});
  const [editor, setEditor] = useState<Editor>(null);
  const [alert, setAlert] = useState<string>();
  const [saving, setSaving] = useState(false);
  const canEdit = me.isOwner;
  const dirty = Object.keys(draft).length > 0;
  const guard = useLeaveGuard(dirty);

  // A failed background reload keeps the loaded matrix (and its unsaved draft and leave guard) on screen.
  const loadFailed = roles.isError || permissions.isError;
  if (loadFailed && (!roles.data || !permissions.data)) {
    return (
      <div className={styles.page}>
        <h1 className={styles.heading}>{t("roles.title")}</h1>
        <InlineAlert
          tone="error"
          action={
            <Button size="sm" onClick={() => void Promise.all([roles.refetch(), permissions.refetch()])}>
              {t("common.retry")}
            </Button>
          }
        >
          {t("roles.loadFailed")}
        </InlineAlert>
      </div>
    );
  }
  if (!roles.data || !permissions.data) {
    return (
      <div className={styles.page} role="status" aria-label={t("ui.loading")}>
        <h1 className={styles.heading}>{t("roles.title")}</h1>
        <Skeleton height={160} />
      </div>
    );
  }

  const list = permissions.data;
  const registered = list.map((p) => p.id);
  // A role may still hold a permission whose module is gone; the matrix and saves leave those out.
  const savedOf = (r: Role) => registered.filter((id) => r.permissions.includes(id));
  const currentOf = (r: Role) => draft[r.id] ?? savedOf(r);

  const groups: { name: string; items: Permission[] }[] = [];
  for (const p of list) {
    const group = groups.find((g) => g.name === p.group);
    if (group) group.items.push(p);
    else groups.push({ name: p.group, items: [p] });
  }

  function toggle(role: Role, id: string, on: boolean) {
    const now = currentOf(role);
    const next = registered.filter((x) => (x === id ? on : now.includes(x)));
    setDraft((d) => {
      const { [role.id]: _drop, ...rest } = d;
      return sameSet(next, savedOf(role)) ? rest : { ...rest, [role.id]: next };
    });
  }

  async function save() {
    setSaving(true);
    setAlert(undefined);
    const left = { ...draft };
    try {
      for (const role of roles.data ?? []) {
        const next = draft[role.id];
        if (!next) continue;
        expectOk(await api.PUT("/roles/{role}", { params: { path: { role: role.id } }, body: { name: role.name, permissions: next } }));
        delete left[role.id];
      }
      toast.push({ tone: "success", message: t("roles.saved") });
    } catch (err) {
      setAlert(problemText(err));
    } finally {
      setDraft(left);
      setSaving(false);
      await refresh.roles();
    }
  }

  async function remove(role: Role) {
    const ok = await confirm({
      title: t("roles.delete.title"),
      message: t("roles.delete.body", { name: role.name }),
      confirmLabel: t("roles.delete"),
      destructive: true,
    });
    if (!ok) return;
    setAlert(undefined);
    try {
      expectOk(await api.DELETE("/roles/{role}", { params: { path: { role: role.id } } }));
      setDraft(({ [role.id]: _drop, ...rest }) => rest);
      toast.push({ tone: "success", message: t("roles.deleted") });
    } catch (err) {
      setAlert(problemText(err));
    }
    await refresh.roles();
  }

  function actions(role: Role): MenuItem[] {
    const inUse = role.users > 0;
    return [
      { id: "rename", label: t("roles.rename"), icon: <Pencil size={16} aria-hidden="true" />, onSelect: () => setEditor({ role }) },
      {
        id: "delete",
        label: inUse ? t(role.users === 1 ? "roles.inUse.one" : "roles.inUse.many", { count: role.users }) : t("roles.delete"),
        icon: <Trash2 size={16} aria-hidden="true" />,
        danger: true,
        disabled: inUse,
        onSelect: () => void remove(role),
      },
    ];
  }

  return (
    <div className={styles.page}>
      <header className={styles.header}>
        <h1 className={styles.heading}>{t("roles.title")}</h1>
        {canEdit && (
          <Button variant="primary" icon={<Plus size={16} />} onClick={() => setEditor({})}>
            {t("roles.new")}
          </Button>
        )}
      </header>
      <p className={styles.note}>{canEdit ? t("roles.intro") : t("roles.readOnly")}</p>
      {alert && <InlineAlert tone="error">{alert}</InlineAlert>}
      {loadFailed && (
        <InlineAlert
          tone="error"
          action={
            <Button size="sm" onClick={() => void Promise.all([roles.refetch(), permissions.refetch()])}>
              {t("common.retry")}
            </Button>
          }
        >
          {t("roles.loadFailed")}
        </InlineAlert>
      )}
      {dirty && (
        <InlineAlert
          tone="info"
          action={
            <span className={styles.buttons}>
              <Button size="sm" disabled={saving} onClick={() => setDraft({})}>
                {t("roles.discard")}
              </Button>
              <Button size="sm" variant="primary" loading={saving} loadingLabel={t("roles.saving")} onClick={() => void save()}>
                {t("roles.save")}
              </Button>
            </span>
          }
        >
          {t("roles.unsaved")}
        </InlineAlert>
      )}
      <div className={styles.matrixWrap}>
        <table className={styles.matrix} aria-label={t("roles.matrix")}>
          <thead>
            <tr>
              <th scope="col">{t("roles.permission")}</th>
              {roles.data.map((r) => (
                <th key={r.id} scope="col" className={styles.roleHead}>
                  <span className={styles.roleName}>{r.name}</span>
                  <span className={styles.roleCount}>{t(r.users === 1 ? "roles.people.one" : "roles.people.many", { count: r.users })}</span>
                  {canEdit && <Menu label={t("roles.actions", { name: r.name })} items={actions(r)} />}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {groups.map((g) => (
              <GroupRows key={g.name} group={g} roles={roles.data} currentOf={currentOf} canEdit={canEdit && !saving} onToggle={toggle} />
            ))}
          </tbody>
        </table>
      </div>
      {editor && (
        <RoleEditor
          key={editor.role?.id ?? "new"}
          role={editor.role}
          keep={editor.role ? savedOf(editor.role) : undefined}
          onClose={() => setEditor(null)}
        />
      )}
      {dialog}
      {guard.dialog}
    </div>
  );
}

function GroupRows({
  group,
  roles,
  currentOf,
  canEdit,
  onToggle,
}: {
  group: { name: string; items: Permission[] };
  roles: Role[];
  currentOf: (r: Role) => string[];
  canEdit: boolean;
  onToggle: (role: Role, id: string, on: boolean) => void;
}) {
  return (
    <>
      <tr>
        <th scope="rowgroup" colSpan={roles.length + 1} className={styles.group}>
          <span className={styles.groupName}>{group.name}</span>
        </th>
      </tr>
      {group.items.map((p) => (
        <tr key={p.id}>
          <th scope="row" className={styles.permission}>
            {p.label}
          </th>
          {roles.map((r) => (
            <td key={r.id} className={styles.cell}>
              <input
                type="checkbox"
                className={styles.box}
                aria-label={t("roles.cellLabel", { role: r.name, permission: p.label })}
                checked={currentOf(r).includes(p.id)}
                disabled={!canEdit}
                onChange={(e) => onToggle(r, p.id, e.target.checked)}
              />
            </td>
          ))}
        </tr>
      ))}
    </>
  );
}
