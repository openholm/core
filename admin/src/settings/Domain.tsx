import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useState } from "react";
import { api } from "../api/client";
import { ApiError, unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { meKey } from "../auth/useSession";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, InlineAlert, Menu, Skeleton, TextField, useConfirm } from "../ui";
import type { MenuItem } from "../ui";
import styles from "./area.module.css";
import { PageHead } from "./PageHead";

type Host = components["schemas"]["HostOut"];

const hostsKey = (site: number) => ["hosts", site] as const;

// /settings/domain: the site's hosts, the primary one marked; add a host, make one primary, remove one. Owners only
// (the manifest lists the item for them).
export function Domain() {
  const { site } = useShell();
  const client = useQueryClient();
  const { confirm, dialog } = useConfirm();
  const hosts = useQuery({
    queryKey: hostsKey(site.id),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/hosts", { params: { path: { site: site.id } } })).hosts,
  });
  const [failed, setFailed] = useState<string>();
  const list = hosts.data ?? [];
  const primary = list.find((h) => h.primary);

  // The primary host shows in the Sites list and, through the session, in the switcher, "goes live on", toasts and
  // previews.
  const refresh = (next: Host[]) => {
    client.setQueryData(hostsKey(site.id), next);
    void client.invalidateQueries({ queryKey: ["sites"] });
    void client.invalidateQueries({ queryKey: ["manifest", site.id] });
    void client.invalidateQueries({ queryKey: meKey });
  };

  async function run(call: () => Promise<Host[]>) {
    setFailed(undefined);
    try {
      refresh(await call());
    } catch (err) {
      // A refusal (the primary or the last host) says why; anything else is the generic text.
      setFailed(refusal(err) ?? t("problem.generic"));
    }
  }

  async function makePrimary(host: string) {
    const ok = await confirm({
      title: t("domain.primaryTitle", { host }),
      message: <p className={styles.dialogText}>{t("domain.primaryBody", { host })}</p>,
      confirmLabel: t("domain.primaryButton"),
      safeFocus: true, // visible outside: Enter never confirms
    });
    if (!ok) return;
    await run(async () => unwrap(await api.PUT("/sites/{site}/hosts/primary", { params: { path: { site: site.id } }, body: { host } })).hosts);
  }

  async function remove(host: string) {
    const ok = await confirm({
      title: t("domain.removeTitle", { host }),
      message: <p className={styles.dialogText}>{t("domain.removeBody")}</p>,
      confirmLabel: t("domain.removeButton"),
      destructive: true,
    });
    if (!ok) return;
    await run(async () => unwrap(await api.DELETE("/sites/{site}/hosts/{host}", { params: { path: { site: site.id, host } } })).hosts);
  }

  const actions = (h: Host): MenuItem[] => [
    { id: "primary", label: t("domain.makePrimary"), onSelect: () => void makePrimary(h.host) },
    { id: "remove", label: t("domain.remove"), danger: true, onSelect: () => void remove(h.host) },
  ];

  const sub = list.length === 1 ? t("domain.sub.one") : list.length > 1 ? t("domain.sub.other", { n: list.length, host: primary?.host ?? "" }) : undefined;
  return (
    <div className={styles.page}>
      <PageHead crumb={t("area.crumb", { site: site.name })} title={t("domain.title")} sub={sub} />
      {failed && <InlineAlert tone="error">{failed}</InlineAlert>}
      <section className={styles.sec} aria-labelledby="sec-hosts">
        <div className={styles.secHead}>
          <h2 id="sec-hosts" className={styles.secTitle}>
            {t("domain.hosts")}
          </h2>
          <span className={styles.secSub}>{t("domain.hostsSub")}</span>
        </div>
        <div className={styles.secBody}>
          {hosts.isError ? (
            <InlineAlert tone="error" action={<Button size="sm" onClick={() => void hosts.refetch()}>{t("common.retry")}</Button>}>
              {t("domain.loadFailed")}
            </InlineAlert>
          ) : hosts.isPending ? (
            <Skeleton height={48} />
          ) : (
            <ul className={styles.rows} aria-label={t("domain.hosts")}>
              {list.map((h) => (
                <li key={h.host} className={styles.row}>
                  <span className={styles.rowHost}>{h.host}</span>
                  {h.primary && <span className={styles.mark}>{t("domain.primary")}</span>}
                  <span className={styles.spacer} />
                  {!h.primary && <Menu label={t("domain.actions", { host: h.host })} items={actions(h)} />}
                </li>
              ))}
            </ul>
          )}
          <AddHost onAdded={refresh} />
          <p className={styles.note}>{t("domain.note")}</p>
        </div>
      </section>
      {dialog}
    </div>
  );
}

// The core's refusals of a host change, by code, in the admin's words.
const REFUSALS = ["host_here", "host_taken", "host_admin", "host_invalid", "host_primary", "host_last"];

function refusal(err: unknown): string | undefined {
  return err instanceof ApiError && err.code && REFUSALS.includes(err.code) ? t(`domain.error.${err.code}`) : undefined;
}

function AddHost({ onAdded }: { onAdded: (next: Host[]) => void }) {
  const { site } = useShell();
  const [host, setHost] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const trimmed = host.trim();

  async function add() {
    setBusy(true);
    setError(undefined);
    try {
      onAdded(unwrap(await api.POST("/sites/{site}/hosts", { params: { path: { site: site.id } }, body: { host: trimmed } })).hosts);
      setHost("");
    } catch (err) {
      // The admin host, another site's host, not a host name: said at the field.
      setError(refusal(err) ?? t("problem.generic"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      className={styles.addRow}
      onSubmit={(e) => {
        e.preventDefault();
        if (trimmed !== "") void add();
      }}
    >
      <div className={styles.addField}>
        <TextField
          label={t("domain.field")}
          value={host}
          maxLength={260}
          autoComplete="off"
          spellCheck={false}
          placeholder="www.example.com"
          error={error}
          hint={error ? undefined : t("domain.fieldHint")}
          onChange={(e) => {
            setHost(e.target.value);
            setError(undefined);
          }}
        />
      </div>
      <div className={styles.addButton}>
        <Button type="submit" icon={<Plus size={16} />} disabled={trimmed === ""} loading={busy}>
          {t("domain.add")}
        </Button>
      </div>
    </form>
  );
}
