import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { useRef, useState } from "react";
import { api } from "../api/client";
import { ApiError, unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, InlineAlert, Skeleton, useConfirm, useToast } from "../ui";
import styles from "./area.module.css";
import { ImpactPages } from "./ImpactPages";
import { PageHead } from "./PageHead";
import { GroupForm } from "./SiteSettings";

type State = components["schemas"]["ThemeState"];
type ThemeRow = components["schemas"]["ThemeOut"];
type Impact = components["schemas"]["ThemeImpact"];

const themeKey = (site: number) => ["theme", site] as const;

// /settings/theme: the site's theme with Change theme → the compiled themes → what the switch changes and a confirm;
// a theme needing a module that is off offers "Enable {module} and switch". Below, the theme's settings form, saved
// live like other settings. themes.manage only.
export function Theme() {
  const { site } = useShell();
  const state = useQuery({
    queryKey: themeKey(site.id),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/theme", { params: { path: { site: site.id } } })),
  });

  return (
    <div className={styles.page}>
      <PageHead crumb={t("area.crumb", { site: site.name })} title={t("theme.title")} sub={t("theme.sub")} />
      {state.isError ? (
        <InlineAlert tone="error" action={<Button size="sm" onClick={() => void state.refetch()}>{t("common.retry")}</Button>}>
          {t("theme.loadFailed")}
        </InlineAlert>
      ) : state.isPending ? (
        <div role="status" aria-label={t("ui.loading")}>
          <Skeleton height={120} />
        </div>
      ) : (
        <ThemeSections state={state.data} />
      )}
    </div>
  );
}

// The languages come with theme-get: locales-list needs site.settings, which a themes.manage role may lack.
function ThemeSections({ state }: { state: State }) {
  const { site, manifest } = useShell();
  const client = useQueryClient();
  const toast = useToast();
  const { confirm, dialog } = useConfirm();
  const [choosing, setChoosing] = useState(false);
  const [busy, setBusy] = useState<string>();
  const [failed, setFailed] = useState<string>();
  // The theme settings form has unsaved edits: a switch replaces the form, so the confirm says they go.
  const settingsDirty = useRef(false);
  const canModules = manifest.permissions.includes("modules.manage");
  const cur = state.current;

  // The confirm: what happens, what goes out, a button naming the action; Enter never confirms.
  // Unsaved theme settings would be lost with the old theme's form: the confirm says so and its button names it.
  function ask(th: ThemeRow, impact: Impact) {
    const slotLabel = (slot: string) => manifest.menuSlots?.find((s) => s.slot === slot)?.label || slot;
    const goes: { line: string; pages?: ReactNode }[] = [];
    const enable = th.missingModules ?? [];
    if (enable.length > 0) goes.push({ line: t("theme.confirmEnable", { module: enable.join(", ") }) });
    const n = impact.pagesWithUnavailableBlocks;
    if (n > 0) {
      goes.push({
        line: n === 1 ? t("theme.confirmPagesOne", { theme: th.name }) : t("theme.confirmPages", { n, theme: th.name }),
        pages: <ImpactPages site={site.id} pages={impact.blockPages} restricted={impact.blockPagesRestricted} />,
      });
    }
    // Values the current theme hides with errors: the new theme shows them, so they would stop a publish.
    const h = impact.pagesWithHiddenErrors;
    if (h > 0) {
      goes.push({
        line: h === 1 ? t("theme.confirmHiddenOne", { theme: th.name }) : t("theme.confirmHidden", { n: h, theme: th.name }),
        pages: <ImpactPages site={site.id} pages={impact.hiddenErrorPages} restricted={impact.hiddenErrorPagesRestricted} />,
      });
    }
    if (impact.lostMenuSlots.length > 0) goes.push({ line: t("theme.confirmSlots", { slots: impact.lostMenuSlots.map(slotLabel).join(", ") }) });
    const discard = settingsDirty.current;
    return confirm({
      title: t("theme.confirmTitle", { theme: th.name }),
      message: (
        <div className={styles.dialogBody}>
          <p className={styles.dialogText}>{t("theme.confirmLook", { theme: th.name })}</p>
          {discard && <p className={styles.dialogText}>{t("theme.confirmDiscard")}</p>}
          {goes.length > 0 && (
            <div className={styles.goesOut}>
              <span className={styles.goesOutLabel}>{t("theme.goesOut")}</span>
              <ul className={styles.goesOutList}>
                {goes.map(({ line, pages }) => (
                  <li key={line}>
                    <span>{line}</span>
                    {pages}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      ),
      confirmLabel: t(discard ? "theme.confirmDiscardButton" : "theme.confirmButton"),
      safeFocus: true, // visible outside: Enter never confirms
    });
  }

  async function switchTo(th: ThemeRow) {
    setFailed(undefined);
    setBusy(th.id);
    try {
      let impact: Impact;
      try {
        impact = unwrap(await api.GET("/sites/{site}/theme/impact", { params: { path: { site: site.id }, query: { to: th.id } } }));
      } catch {
        setFailed(t("theme.impactFailed"));
        return;
      }
      if (!(await ask(th, impact))) return;
      const enableModules = th.missingModules ?? [];
      const next = unwrap(
        await api.PUT("/sites/{site}/theme", { params: { path: { site: site.id } }, body: enableModules.length > 0 ? { theme: th.id, enableModules } : { theme: th.id } }),
      );
      client.setQueryData(themeKey(site.id), next);
      setChoosing(false);
      toast.push({ message: t("theme.switched", { theme: th.name, host: site.host }), tone: "success" });
      // Menu slots and block types follow the theme; modules may have been switched on.
      void client.invalidateQueries({ queryKey: ["manifest", site.id] });
      void client.invalidateQueries({ queryKey: ["modules", site.id] });
      void client.invalidateQueries({ queryKey: ["sites"] });
    } catch (err) {
      const off = err instanceof ApiError && err.status === 422 ? err.problem?.modules : undefined;
      setFailed(off && off.length > 0 ? t("theme.needs", { theme: th.name, module: off.join(", ") }) : t("problem.generic"));
      void client.invalidateQueries({ queryKey: themeKey(site.id) });
    } finally {
      setBusy(undefined);
    }
  }

  const visible = state.locales.filter((l) => !l.hidden).map((l) => l.code);
  const hidden = state.locales.filter((l) => l.hidden).map((l) => l.code);
  return (
    <>
      {failed && <InlineAlert tone="error">{failed}</InlineAlert>}
      <section className={styles.sec} aria-labelledby="sec-theme">
        <div className={`${styles.secHead} ${styles.repeats}`}>
          <h2 id="sec-theme" className={styles.secTitle}>
            {t("theme.section")}
          </h2>
        </div>
        <div className={styles.secBody}>
          <ul className={styles.rows} aria-label={t("theme.current")}>
            <li className={`${styles.row} ${styles.modRow} ${styles.switchRow}`}>
              <ThemeText th={cur} />
              {!choosing && (
                <Button size="sm" variant="ghost" onClick={() => setChoosing(true)}>
                  {t("theme.change")}
                </Button>
              )}
            </li>
          </ul>
          <p className={styles.note}>{t("theme.changeHelp")}</p>
          {choosing && (
            <div className={styles.themeList}>
              <div className={styles.secHead}>
                <h3 className={styles.secSub}>{t("theme.list")}</h3>
                <span className={styles.spacer} />
                <Button size="sm" variant="ghost" onClick={() => setChoosing(false)}>
                  {t("ui.cancel")}
                </Button>
              </div>
              <ul className={styles.rows} aria-label={t("theme.list")}>
                {state.themes.map((th) => {
                  const missing = th.missingModules ?? [];
                  const isCurrent = th.id === cur.id;
                  return (
                    <li key={th.id} className={`${styles.row} ${styles.modRow}`}>
                      <ThemeText th={th} needs={!isCurrent && missing.length > 0 ? t("theme.needs", { theme: th.name, module: missing.join(", ") }) : undefined} />
                      {isCurrent ? (
                        <span className={styles.mark}>{t("theme.isCurrent")}</span>
                      ) : missing.length > 0 ? (
                        // Switching modules on is modules.manage's: without it the line above says why.
                        canModules && <Button size="sm" loading={busy === th.id} disabled={busy !== undefined} onClick={() => void switchTo(th)}>
                          {t("theme.enableAndSwitch", { module: missing.join(", ") })}
                        </Button>
                      ) : (
                        <Button size="sm" loading={busy === th.id} disabled={busy !== undefined} onClick={() => void switchTo(th)}>
                          {t("theme.switch", { theme: th.name })}
                        </Button>
                      )}
                    </li>
                  );
                })}
              </ul>
            </div>
          )}
        </div>
      </section>
      {state.settings ? (
        <GroupForm
          key={`${site.id}:${state.settings.id}`}
          group={state.settings}
          locales={visible}
          hiddenLocales={hidden}
          embedded={{ title: t("theme.settings"), sub: t("theme.settingsSub", { theme: cur.name }) }}
          onSaved={(g) => client.setQueryData<State>(themeKey(site.id), (old) => (old ? { ...old, settings: g } : old))}
          onDirty={(d) => {
            settingsDirty.current = d;
          }}
        />
      ) : (
        <p className={styles.note}>{t("theme.noSettings", { theme: cur.name })}</p>
      )}
      {dialog}
    </>
  );
}

// A theme's name, version and description; needs says which module it lacks on this site.
function ThemeText({ th, needs }: { th: ThemeRow; needs?: string }) {
  return (
    <div className={styles.modText}>
      <div className={styles.modHead}>
        <span className={styles.modName}>{th.name}</span>
        <span className={styles.mono}>{th.version}</span>
      </div>
      {th.description && <span className={styles.modDesc}>{th.description}</span>}
      {needs && <span className={styles.themeNeeds}>{needs}</span>}
    </div>
  );
}
