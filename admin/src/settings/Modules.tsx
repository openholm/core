import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api } from "../api/client";
import { ApiError, unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, InlineAlert, Skeleton, Switch, useConfirm } from "../ui";
import styles from "./area.module.css";
import { PageHead } from "./PageHead";

type Mod = components["schemas"]["ModuleOut"];
type Lock = components["schemas"]["ModuleLock"];

const modulesKey = (site: number) => ["modules", site] as const;

// Why a module cannot be switched off.
function lockText(lock: Lock) {
  return lock.kind === "theme" ? t("modules.lockedTheme", { theme: lock.name }) : t("modules.lockedModule", { module: lock.name });
}

// /settings/modules: the build's modules with a switch "on for this site". A module the theme or another module on
// the site needs cannot be switched off; switching off asks first. Admins (modules.manage) only: the manifest lists
// the item for them.
export function Modules() {
  const { site } = useShell();
  const client = useQueryClient();
  const { confirm, dialog } = useConfirm();
  const mods = useQuery({
    queryKey: modulesKey(site.id),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/modules", { params: { path: { site: site.id } } })),
  });
  const [failed, setFailed] = useState<string>();
  const [busy, setBusy] = useState<string>();
  const list = mods.data ?? [];

  async function toggle(m: Mod, enabled: boolean) {
    if (!enabled) {
      const ok = await confirm({
        title: t("modules.offTitle", { module: m.name }),
        message: <p className={styles.dialogText}>{t("modules.offBody")}</p>,
        confirmLabel: t("modules.offButton"),
        safeFocus: true, // visible outside: Enter never confirms
      });
      if (!ok) return;
    }
    setFailed(undefined);
    setBusy(m.name);
    try {
      const next = unwrap(await api.PUT("/sites/{site}/modules/{name}", { params: { path: { site: site.id, name: m.name } }, body: { enabled } }));
      client.setQueryData(modulesKey(site.id), (old: Mod[] | undefined) => old?.map((x) => (x.name === next.name ? next : x)));
    } catch (err) {
      const lock = err instanceof ApiError && err.status === 409 ? err.problem?.lockedBy : undefined;
      setFailed(lock ? lockText(lock) : t("problem.generic"));
    } finally {
      setBusy(undefined);
      // Switching one on may switch on what it needs, and locks move; the menu gains or loses the module's items.
      void client.invalidateQueries({ queryKey: modulesKey(site.id) });
      void client.invalidateQueries({ queryKey: ["manifest", site.id] });
    }
  }

  const on = list.filter((m) => m.enabled).length;
  return (
    <div className={styles.page}>
      <PageHead
        crumb={t("area.crumb", { site: site.name })}
        title={t("modules.title")}
        sub={list.length > 0 ? t("modules.sub", { on, n: list.length }) : undefined}
      />
      {failed && <InlineAlert tone="error">{failed}</InlineAlert>}
      <section className={styles.sec} aria-labelledby="sec-modules">
        <div className={`${styles.secHead} ${styles.repeats}`}>
          <h2 id="sec-modules" className={styles.secTitle}>
            {t("modules.list")}
          </h2>
        </div>
        <div className={styles.secBody}>
          {mods.isError ? (
            <InlineAlert tone="error" action={<Button size="sm" onClick={() => void mods.refetch()}>{t("common.retry")}</Button>}>
              {t("modules.loadFailed")}
            </InlineAlert>
          ) : mods.isPending ? (
            <Skeleton height={48} />
          ) : (
            <ul className={styles.rows} aria-label={t("modules.list")}>
              {list.map((m) => {
                const locked = m.enabled && m.lockedBy !== undefined;
                return (
                  <li key={m.name} className={`${styles.row} ${styles.modRow} ${styles.switchRow}`}>
                    <div className={styles.modText}>
                      <div className={styles.modHead}>
                        <span className={styles.modName}>{m.name}</span>
                        <span className={styles.mono}>{m.version}</span>
                      </div>
                      {m.description && <span className={styles.modDesc}>{m.description}</span>}
                    </div>
                    {locked && m.lockedBy && (
                      <span id={`modlock-${m.name}`} className={styles.modLock}>
                        {lockText(m.lockedBy)}
                      </span>
                    )}
                    <Switch
                      label={t("modules.switch")}
                      ariaLabel={t("modules.switchFor", { module: m.name })}
                      describedBy={locked ? `modlock-${m.name}` : undefined}
                      checked={m.enabled}
                      disabled={locked || busy !== undefined}
                      onChange={(next) => void toggle(m, next)}
                      className={styles.modSwitch}
                    />
                  </li>
                );
              })}
            </ul>
          )}
          <p className={styles.note}>{t("modules.note")}</p>
        </div>
      </section>
      {dialog}
    </div>
  );
}
