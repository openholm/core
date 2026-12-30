import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { api } from "../api/client";
import { ApiError, unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, InlineAlert, Segmented, Skeleton, useConfirm, useToast } from "../ui";
import styles from "./area.module.css";
import { PageHead } from "./PageHead";
import { GroupForm, LeaveGuard } from "./SiteSettings";
import { GoesOut, switchLines, ThemeTest, themeKey } from "./ThemeTest";

type State = components["schemas"]["ThemeState"];
type ThemeRow = components["schemas"]["ThemeOut"];
type Impact = components["schemas"]["ThemeImpact"];

// /settings/theme: the site's theme with Change theme → the compiled themes → what the switch changes and a confirm;
// a theme needing a module that is off offers "Enable {module} and switch". Below, the theme's settings form, saved
// live like other settings; a theme test (ThemeTest) sits between the two. themes.manage only.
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
  const [settingsEdited, setSettingsEdited] = useState(false);
  const [testEdited, setTestEdited] = useState(false);
  // The theme whose settings show while there is a test.
  const [tab, setTab] = useState<string>();
  const canModules = manifest.permissions.includes("modules.manage");
  const cur = state.current;

  // The confirm: what happens, what goes out, a button naming the action; Enter never confirms.
  // Unsaved theme settings would be lost with the old theme's form: the confirm says so and its button names it.
  function ask(th: ThemeRow, impact: Impact) {
    const goes = switchLines(site.id, th, impact, manifest.menuSlots);
    const discard = settingsDirty.current;
    return confirm({
      title: t("theme.confirmTitle", { theme: th.name }),
      message: (
        <div className={styles.dialogBody}>
          <p className={styles.dialogText}>{t("theme.confirmLook", { theme: th.name })}</p>
          {discard && <p className={styles.dialogText}>{t("theme.confirmDiscard")}</p>}
          <GoesOut goes={goes} />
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
      if (err instanceof ApiError && err.code === "test_running") {
        setFailed(t("themeTest.running409"));
        setChoosing(false);
      } else {
        const needs = off && off.length > 0 ? off.join(", ") : undefined;
        setFailed(needs ? t("theme.needs", { theme: th.name, module: needs }) : t("problem.generic"));
      }
      void client.invalidateQueries({ queryKey: themeKey(site.id) });
    } finally {
      setBusy(undefined);
    }
  }

  const visible = state.locales.filter((l) => !l.hidden).map((l) => l.code);
  const hidden = state.locales.filter((l) => l.hidden).map((l) => l.code);
  const running = state.test?.running === true;
  // While a test is set up, the settings of every theme in it: one form at a time.
  const inTest = state.test ? [cur.id, ...state.test.arms.map((a) => a.theme)] : [];
  const tested = inTest.filter((id) => state.themes.some((th) => th.id === id));
  // A theme that left the test is forgotten: coming back, it must not take the open form (and its edits) away.
  if (tab !== undefined && !tested.includes(tab)) setTab(undefined);
  const shown = tab !== undefined && tested.includes(tab) ? tab : cur.id;
  const shownName = state.themes.find((th) => th.id === shown)?.name ?? shown;
  const group = shown === cur.id ? state.settings : state.testSettings?.find((g) => g.id === settingsGroup(shown));

  async function showSettings(id: string) {
    if (id === shown) return;
    if (
      settingsDirty.current &&
      !(await confirm({
        title: t("editor.leaveTitle"),
        message: t("editor.leaveBody"),
        confirmLabel: t("editor.leave"),
        cancelLabel: t("editor.stay"),
        destructive: true,
      }))
    )
      return;
    setTab(id);
  }

  const tabs =
    tested.length > 1 ? (
      <Segmented
        label={t("theme.settings")}
        options={tested.map((id) => ({ value: id, label: state.themes.find((th) => th.id === id)?.name ?? id }))}
        value={shown}
        onChange={(id) => void showSettings(id)}
        className={styles.themeTabs}
      />
    ) : undefined;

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
              {!choosing && !running && (
                <Button size="sm" variant="ghost" onClick={() => setChoosing(true)}>
                  {t("theme.change")}
                </Button>
              )}
            </li>
          </ul>
          <p className={styles.note}>{t(running ? "themeTest.locked" : "theme.changeHelp")}</p>
          {choosing && !running && (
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
      <ThemeTest
        key={site.id}
        state={state}
        onState={(s) => {
          client.setQueryData(themeKey(site.id), s);
          setChoosing(false);
          setFailed(undefined);
        }}
        unsaved={settingsEdited ? shown : undefined}
        onDirty={setTestEdited}
      />
      {group ? (
        <GroupForm
          key={`${site.id}:${group.id}`}
          group={group}
          locales={visible}
          hiddenLocales={hidden}
          embedded={{ title: t("theme.settings"), sub: t("theme.settingsSub", { theme: shownName }), top: tabs }}
          onSaved={(g) =>
            client.setQueryData<State>(themeKey(site.id), (old) => {
              if (!old) return old;
              if (old.settings?.id === g.id) return { ...old, settings: g };
              return { ...old, testSettings: old.testSettings.map((x) => (x.id === g.id ? g : x)) };
            })
          }
          onDirty={(d) => {
            settingsDirty.current = d;
            setSettingsEdited(d);
          }}
          unguarded
        />
      ) : tabs ? (
        <section className={styles.sec} aria-labelledby="sec-theme-settings">
          <div className={styles.secHead}>
            <h2 id="sec-theme-settings" className={styles.secTitle}>
              {t("theme.settings")}
            </h2>
          </div>
          <div className={styles.secBody}>
            {tabs}
            <p className={styles.note}>{t("theme.noSettings", { theme: shownName })}</p>
          </div>
        </section>
      ) : (
        <p className={styles.note}>{t("theme.noSettings", { theme: cur.name })}</p>
      )}
      <LeaveGuard dirty={settingsEdited || testEdited} />
      {dialog}
    </>
  );
}

// The id of a theme's settings group, as theme.SettingsGroup makes it.
const settingsGroup = (theme: string) => `theme_${theme.replaceAll("-", "_")}`;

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
