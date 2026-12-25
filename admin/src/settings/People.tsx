import { UserPlus, Users } from "lucide-react";
import { useState } from "react";
import { ApiError } from "../api/errors";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Avatar, Button, EmptyState, InlineAlert, Table } from "../ui";
import type { TableColumn } from "../ui";
import { InviteDialog } from "./InviteDialog";
import { PersonDrawer } from "./PersonDrawer";
import type { Person } from "./api";
import { usePeople } from "./api";
import styles from "./settings.module.css";
import { useRoleOptions } from "./useRoleOptions";

// /settings/people: who has a role on the current site. Emails are shown here, a screen for managers.
export function People() {
  const { me, site } = useShell();
  const people = usePeople(site.id);
  const { options } = useRoleOptions();
  const [inviting, setInviting] = useState(false);
  const [openId, setOpenId] = useState<number | null>(null);
  const open = people.data?.find((p) => p.id === openId);

  const columns: TableColumn<Person>[] = [
    {
      key: "person",
      header: t("people.col.person"),
      render: (p) => (
        <div className={styles.person}>
          <Avatar name={p.name || p.email} size="sm" />
          <div className={styles.personText}>
            <button type="button" className={styles.link} onClick={() => setOpenId(p.id)}>
              {p.name || p.email}
            </button>
            {p.id === me.id && <span className={styles.you}> · {t("people.you")}</span>}
            <div className={styles.email}>{p.email}</div>
          </div>
        </div>
      ),
    },
    { key: "role", header: t("people.col.role"), render: (p) => (
        <span className={styles.nowrap}>{(p.locales ?? []).length > 0 ? t("people.locales.scope", { role: p.roleName, locales: p.locales.join(", ") }) : p.roleName}</span>
      ),
    },
    {
      key: "status",
      header: t("people.col.status"),
      render: (p) => (
        <span className={`${p.disabled ? styles.disabled : styles.active} ${styles.nowrap}`}>
          {p.disabled ? t("people.status.disabled") : t("people.status.active")}
        </span>
      ),
    },
    {
      key: "last",
      header: t("people.col.lastActive"),
      render: (p) => <span className={styles.nowrap}>{p.lastActiveAt ? formatDateTime(p.lastActiveAt) : <span className={styles.muted}>{t("people.never")}</span>}</span>,
    },
  ];

  const invite = (
    <Button variant="primary" icon={<UserPlus size={16} />} onClick={() => setInviting(true)}>
      {t("people.invite")}
    </Button>
  );
  const isEmpty = people.data?.length === 0;
  const forbidden = people.error instanceof ApiError && people.error.status === 403;

  return (
    <div className={styles.page}>
      <header className={styles.header}>
        <h1 className={styles.heading}>{t("settings.people")}</h1>
        {!isEmpty && invite}
      </header>
      {people.isError ? (
        <InlineAlert
          tone="error"
          action={
            forbidden ? undefined : (
              <Button size="sm" onClick={() => void people.refetch()}>
                {t("common.retry")}
              </Button>
            )
          }
        >
          {forbidden ? t("people.forbidden") : t("people.loadFailed")}
        </InlineAlert>
      ) : (
        <Table
          label={t("settings.people")}
          columns={columns}
          rows={people.data ?? []}
          getKey={(p) => p.id}
          loading={people.isPending}
          phoneRow={(p) => ({
            title: p.name || p.email,
            status: p.disabled ? <span className={styles.disabled}>{t("people.status.disabled")}</span> : <span className={styles.muted}>{t("people.status.active")}</span>,
            line: `${p.roleName} · ${p.email}`,
            onSelect: () => setOpenId(p.id),
          })}
          empty={<EmptyState icon={<Users size={24} />} title={t("people.empty.title")} description={t("people.empty.body")} action={invite} />}
        />
      )}
      <InviteDialog open={inviting} onClose={() => setInviting(false)} siteId={site.id} roles={options} />
      {open && <PersonDrawer key={open.id} person={open} roles={options} onClose={() => setOpenId(null)} />}
    </div>
  );
}
