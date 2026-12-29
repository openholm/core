import { Key, Plus } from "lucide-react";
import type { ReactNode } from "react";
import { useState } from "react";
import { formatDate, formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import { PageHead } from "../settings/PageHead";
import { useShell } from "../shell/context";
import { Button, EmptyState, InlineAlert, Segmented, Table, useConfirm, useToast } from "../ui";
import type { TableColumn } from "../ui";
import type { Token } from "./api";
import { isDead, isForbidden, useTokenActions, useTokens } from "./api";
import { NewTokenDialog } from "./NewTokenDialog";
import styles from "./tokens.module.css";

// /settings/tokens: the signed-in user's personal access tokens for AI agents and API clients, in a table; a dialog
// makes a new one. Owners can switch to everyone's tokens.
export function Tokens() {
  const { me } = useShell();
  const [scope, setScope] = useState<"mine" | "all">("mine");
  const all = me.isOwner && scope === "all";
  const tokens = useTokens(all);
  const actions = useTokenActions();
  const toast = useToast();
  const { confirm, dialog } = useConfirm();
  const [creating, setCreating] = useState(false);

  async function revoke(token: Token) {
    const ok = await confirm({
      title: t("tokens.revoke.title"),
      message: t("tokens.revoke.message", { name: token.name }),
      confirmLabel: t("tokens.revoke.confirm"),
      destructive: true,
    });
    if (!ok) return;
    try {
      await actions.revoke(token.id);
      toast.push({ tone: "success", message: t("tokens.revoke.done") });
    } catch {
      toast.push({ tone: "error", message: t("tokens.revoke.failed") });
    }
  }

  // A token that no longer works is greyed, its cells and all.
  const cell = (token: Token, content: ReactNode) => <span className={isDead(token) ? styles.dead : undefined}>{content}</span>;

  const revokeButton = (k: Token) =>
    k.revokedAt ? null : (
      <Button size="sm" variant="ghost" aria-label={t("tokens.revokeNamed", { name: k.name })} onClick={() => void revoke(k)}>
        {t("tokens.revoke")}
      </Button>
    );

  // On a phone every value stands under the name: a row has no screen of its own to show the rest.
  const phoneLines = (k: Token): ReactNode[] => [
    <span className={styles.prefix}>{k.prefix}…</span>,
    ...(all ? [k.user.name] : []),
    ...(k.revokedAt
      ? [t("tokens.revoked", { date: formatDate(k.revokedAt) })]
      : [
          `${k.mayPublish ? t("tokens.access.publish") : t("tokens.access.drafts")}${k.mayChangeSettings ? t("tokens.access.settings") : ""}`,
          k.allSites ? t("tokens.access.allSites") : k.sites.map((s) => s.name).join(", "),
        ]),
    t("tokens.phoneValue", { name: t("tokens.col.expires"), value: k.expiresAt ? formatDate(k.expiresAt) : t("tokens.never") }),
    t("tokens.phoneValue", { name: t("tokens.col.lastUsed"), value: k.lastUsedAt ? formatDateTime(k.lastUsedAt) : t("tokens.never") }),
  ];

  const columns: TableColumn<Token>[] = [
    {
      key: "name",
      header: t("tokens.col.name"),
      width: all ? "22%" : "30%",
      render: (k) =>
        cell(
          k,
          <div className={styles.nameCell}>
            <span className={styles.name}>{k.name}</span>
            <span className={styles.prefix}>{k.prefix}…</span>
          </div>,
        ),
    },
    ...(all ? [{ key: "user", header: t("tokens.col.user"), width: "12%", render: (k: Token) => cell(k, k.user.name) }] : []),
    {
      key: "access",
      header: t("tokens.col.access"),
      width: all ? "22%" : "26%",
      render: (k) =>
        cell(
          k,
          k.revokedAt ? (
            <span className={styles.nowrap}>{t("tokens.revoked", { date: formatDate(k.revokedAt) })}</span>
          ) : (
            <div className={`${styles.nameCell} ${styles.nowrap}`}>
              <span>
                {k.mayPublish ? t("tokens.access.publish") : t("tokens.access.drafts")}
                {k.mayChangeSettings && t("tokens.access.settings")}
              </span>
              {k.allSites ? (
                <span className={styles.sub}>{t("tokens.access.allSites")}</span>
              ) : (
                // A long list is cut short; the full list is the tooltip.
                <span className={`${styles.sub} ${styles.sitesLine}`} title={k.sites.map((s) => s.name).join(", ")}>
                  {k.sites.map((s) => s.name).join(", ")}
                </span>
              )}
            </div>
          ),
        ),
    },
    {
      key: "expires",
      header: t("tokens.col.expires"),
      width: "14%",
      render: (k) => cell(k, <span className={styles.nowrap}>{k.expiresAt ? formatDate(k.expiresAt) : <span className={styles.muted}>{t("tokens.never")}</span>}</span>),
    },
    {
      key: "lastUsed",
      header: t("tokens.col.lastUsed"),
      width: "18%",
      render: (k) => cell(k, <span className={styles.nowrap}>{k.lastUsedAt ? formatDateTime(k.lastUsedAt) : <span className={styles.muted}>{t("tokens.never")}</span>}</span>),
    },
    {
      key: "actions",
      header: "",
      width: "90px",
      align: "end",
      render: revokeButton,
    },
  ];

  const actionsBar = (
    <>
      {me.isOwner && (
        <Segmented
          label={t("tokens.scope")}
          options={[
            { value: "mine", label: t("tokens.scope.mine") },
            { value: "all", label: t("tokens.scope.all") },
          ]}
          value={scope}
          onChange={(v) => setScope(v === "all" ? "all" : "mine")}
        />
      )}
      <Button variant="primary" icon={<Plus size={16} />} onClick={() => setCreating(true)}>
        {t("tokens.new")}
      </Button>
    </>
  );

  return (
    <div className={styles.page}>
      <PageHead crumb={t("tokens.crumb")} title={t("tokens.title")} sub={t("tokens.sub")} actions={actionsBar} />
      {tokens.isError ? (
        <InlineAlert
          tone="error"
          action={
            isForbidden(tokens.error) ? undefined : (
              <Button size="sm" onClick={() => void tokens.refetch()}>
                {t("common.retry")}
              </Button>
            )
          }
        >
          {isForbidden(tokens.error) ? t("problem.forbidden") : t("tokens.loadFailed")}
        </InlineAlert>
      ) : (
        <Table
          label={t("tokens.title")}
          columns={columns}
          rows={tokens.data ?? []}
          getKey={(k) => k.id}
          loading={tokens.isPending}
          phoneRow={(k) => ({ title: cell(k, k.name), status: revokeButton(k), lines: phoneLines(k).map((line) => cell(k, line)) })}
          empty={<EmptyState icon={<Key size={24} />} title={t("tokens.empty.title")} description={t("tokens.empty.body")} />}
        />
      )}
      <NewTokenDialog open={creating} onClose={() => setCreating(false)} />
      {dialog}
    </div>
  );
}
