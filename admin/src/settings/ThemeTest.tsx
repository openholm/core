import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { X } from "lucide-react";
import type { ReactNode } from "react";
import { useEffect, useRef, useState } from "react";
import { api } from "../api/client";
import { ApiError, expectOk, unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, IconButton, InlineAlert, Modal, Select, TextField, useConfirm, useToast } from "../ui";
import styles from "./area.module.css";
import { ImpactPages } from "./ImpactPages";

type State = components["schemas"]["ThemeState"];
type ThemeRow = components["schemas"]["ThemeOut"];
type Impact = components["schemas"]["ThemeImpact"];
type Test = NonNullable<components["schemas"]["ThemeTestOut"]>;
type MenuSlot = { slot: string; label?: string };

// The server takes one to three other themes.
const MAX_ARMS = 3;

export const themeKey = (site: number) => ["theme", site] as const;

const impactQuery = (site: number, to: string) => ({
  queryKey: ["theme-impact", site, to] as const,
  queryFn: async (): Promise<Impact> =>
    unwrap(await api.GET("/sites/{site}/theme/impact", { params: { path: { site }, query: { to } } })),
});

// What goes out when visitors get another theme, one line per change with the pages behind it: the switch confirm and
// the theme test build it the same way. missingModules are the modules that step switches on first.
export function switchLines(
  site: number,
  th: { name: string; missingModules?: string[] },
  impact: Impact,
  slots: MenuSlot[] | undefined,
): { line: string; pages?: ReactNode }[] {
  const slotLabel = (slot: string) => slots?.find((s) => s.slot === slot)?.label || slot;
  const goes: { line: string; pages?: ReactNode }[] = [];
  const enable = th.missingModules ?? [];
  if (enable.length > 0) goes.push({ line: t("theme.confirmEnable", { module: enable.join(", ") }) });
  const n = impact.pagesWithUnavailableBlocks;
  if (n > 0) {
    goes.push({
      line: n === 1 ? t("theme.confirmPagesOne", { theme: th.name }) : t("theme.confirmPages", { n, theme: th.name }),
      pages: <ImpactPages site={site} pages={impact.blockPages} restricted={impact.blockPagesRestricted} />,
    });
  }
  // Values the current theme hides with errors: the new theme shows them, so they would stop a publish.
  const h = impact.pagesWithHiddenErrors;
  if (h > 0) {
    goes.push({
      line:
        h === 1 ? t("theme.confirmHiddenOne", { theme: th.name }) : t("theme.confirmHidden", { n: h, theme: th.name }),
      pages: <ImpactPages site={site} pages={impact.hiddenErrorPages} restricted={impact.hiddenErrorPagesRestricted} />,
    });
  }
  if (impact.lostMenuSlots.length > 0) {
    goes.push({ line: t("theme.confirmSlots", { slots: impact.lostMenuSlots.map(slotLabel).join(", ") }) });
  }
  return goes;
}

export function GoesOut({ goes }: { goes: { line: string; pages?: ReactNode }[] }) {
  if (goes.length === 0) return null;
  return (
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
  );
}

// The shares as typed: an empty or half-typed field is a string.
interface Draft {
  name: string;
  arms: { theme: string; share: string }[];
}

const draftFrom = (test: Test): Draft => ({
  name: test.name,
  arms: test.arms.map((a) => ({ theme: a.theme, share: String(a.share) })),
});

export interface ThemeTestProps {
  state: State;
  onState: (state: State) => void;
  // The theme whose settings form has unsaved edits: a step that takes the form away asks first.
  unsaved?: string;
  // Told whether the draft has unsaved edits.
  onDirty?: (dirty: boolean) => void;
}

// The "Theme test" section: set up a draft, start it, stop it. themes.manage only, like the whole screen.
export function ThemeTest({ state, onState, unsaved, onDirty }: ThemeTestProps) {
  const { site, manifest } = useShell();
  const client = useQueryClient();
  const toast = useToast();
  const { confirm, dialog } = useConfirm();
  const [edit, setEdit] = useState<Draft | null>(null);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState<"save" | "start" | "stop" | "remove">();
  const [failed, setFailed] = useState<string>();
  const [stopping, setStopping] = useState(false);

  const test = state.test ?? null;
  const running = test?.running === true;
  // A running test has no draft: an edit made before it must not come back when it stops.
  if (running && edit !== null) {
    setEdit(null);
    setErrors({});
  }
  const cur = state.current;
  const others = state.themes.filter((th) => th.id !== cur.id);
  const saved = test ? draftFrom(test) : null;
  const draft = running ? null : (edit ?? saved);
  const dirty = !running && edit !== null && JSON.stringify(edit) !== JSON.stringify(saved);
  const canModules = manifest.permissions.includes("modules.manage");
  const themeOf = (id: string): ThemeRow | undefined => state.themes.find((th) => th.id === id);
  const nameOf = (id: string) => themeOf(id)?.name ?? id;

  useEffect(() => onDirty?.(dirty), [dirty, onDirty]);

  // What goes out for each theme of the draft that this build has.
  const armIds = [...new Set((draft?.arms ?? []).map((a) => a.theme))].filter((id) => themeOf(id));
  const impacts = useQueries({ queries: armIds.map((id) => impactQuery(site.id, id)) });
  const missing = [...new Set(armIds.flatMap((id) => themeOf(id)?.missingModules ?? []))];
  const notInBuild = test?.notInBuild ?? [];

  function change(next: Draft, pointer?: string) {
    setEdit(next);
    setFailed(undefined);
    // An edited field drops its refusal; without a pointer the rows moved, so all of them go.
    setErrors((old) => {
      if (pointer === undefined) return {};
      const rest = { ...old };
      delete rest[pointer];
      delete rest["/arms"];
      return rest;
    });
  }

  function done(next: State) {
    onState(next);
    setEdit(null);
    setErrors({});
    // Block types, menu slots and fields follow the themes; modules may have been switched on.
    void client.invalidateQueries({ queryKey: ["manifest", site.id] });
    void client.invalidateQueries({ queryKey: ["modules", site.id] });
    void client.invalidateQueries({ queryKey: ["sites"] });
  }

  function refused(err: unknown) {
    const problem = err instanceof ApiError ? err.problem : undefined;
    if (err instanceof ApiError && err.status === 422 && problem?.errors?.some((e) => e.location)) {
      const found: Record<string, string> = {};
      for (const e of problem.errors) if (e.location) found[e.location] = e.message ?? "";
      // Only a field this section draws can show its message.
      if (Object.keys(found).some((p) => p === "/name" || p.startsWith("/arms"))) {
        setErrors(found);
        return;
      }
    }
    const off = err instanceof ApiError && err.status === 422 ? problem?.modules : undefined;
    if (off && off.length > 0) {
      const needing = armIds.filter((id) => themeOf(id)?.missingModules?.some((m) => off.includes(m)));
      // None known to need them (the list here is older than the server's): name them all.
      const names = (needing.length > 0 ? needing : armIds).map(nameOf).join(", ");
      setFailed(t("theme.needs", { theme: names, module: off.join(", ") }));
    } else if (err instanceof ApiError && err.code === "test_running") {
      setFailed(t("themeTest.running409"));
    } else {
      setFailed(t("problem.generic"));
    }
    void client.invalidateQueries({ queryKey: themeKey(site.id) });
  }

  async function run(step: NonNullable<typeof busy>, work: () => Promise<void>) {
    setFailed(undefined);
    setBusy(step);
    try {
      await work();
    } catch (err) {
      refused(err);
    } finally {
      setBusy(undefined);
    }
  }

  // Asks before a step takes away a settings form with unsaved edits.
  async function mayDrop(kept: string[]): Promise<boolean> {
    if (unsaved === undefined || kept.includes(unsaved)) return true;
    return confirm({
      title: t("editor.leaveTitle"),
      message: t("editor.leaveBody"),
      confirmLabel: t("editor.leave"),
      cancelLabel: t("editor.stay"),
      destructive: true,
    });
  }

  async function save(d: Draft) {
    if (!(await mayDrop([cur.id, ...d.arms.map((a) => a.theme)]))) return;
    await run("save", async () => {
      // The field takes digits only; an empty one is 0, which the server refuses at the field.
      const arms = d.arms.map((a) => ({ theme: a.theme, share: Number(a.share) }));
      const params = { path: { site: site.id } };
      done(unwrap(await api.PUT("/sites/{site}/theme/test", { params, body: { name: d.name, arms } })));
    });
  }

  async function remove() {
    if (!test) {
      setEdit(null);
      setErrors({});
      return;
    }
    if (!(await mayDrop([cur.id]))) return;
    await run("remove", async () => {
      expectOk(await api.DELETE("/sites/{site}/theme/test", { params: { path: { site: site.id } } }));
      done({ ...state, test: null, testSettings: [] });
      void client.invalidateQueries({ queryKey: themeKey(site.id) });
    });
  }

  async function start(draftTest: Test) {
    await run("start", async () => {
      let answers: Impact[];
      try {
        const fresh = (id: string) => client.fetchQuery({ ...impactQuery(site.id, id), staleTime: 0 });
        answers = await Promise.all(armIds.map(fresh));
      } catch {
        setFailed(t("theme.impactFailed"));
        return;
      }
      const goes = answers.flatMap((impact, i) =>
        switchLines(site.id, { name: nameOf(armIds[i]!) }, impact, manifest.menuSlots),
      );
      if (missing.length > 0) goes.unshift({ line: t("theme.confirmEnable", { module: missing.join(", ") }) });
      // Two themes may lose the same menu slot: one line says it.
      const once = goes.filter((g, i) => goes.findIndex((x) => x.line === g.line) === i);
      const ok = await confirm({
        title: t("themeTest.startTitle"),
        message: (
          <div className={styles.dialogBody}>
            <ul className={styles.goesOutList}>
              {draftTest.arms.map((a) => (
                <li key={a.theme}>
                  {a.name} <span className={styles.mono}>{t("themeTest.percent", { n: a.share })}</span>
                </li>
              ))}
            </ul>
            <GoesOut goes={once} />
          </div>
        ),
        confirmLabel: t("themeTest.startConfirm"),
        safeFocus: true, // visible outside: Enter never confirms
      });
      if (!ok) return;
      const params = { path: { site: site.id } };
      const body = missing.length > 0 ? { enableModules: missing } : {};
      done(unwrap(await api.POST("/sites/{site}/theme/test/start", { params, body })));
      toast.push({ message: t("themeTest.started", { host: site.host }), tone: "success" });
    });
  }

  async function stop(theme: string) {
    setStopping(false);
    await run("stop", async () => {
      const params = { path: { site: site.id } };
      done(unwrap(await api.POST("/sites/{site}/theme/test/stop", { params, body: { theme } })));
      toast.push({ message: t("themeTest.stopped", { theme: nameOf(theme), host: site.host }), tone: "success" });
    });
  }

  const shares = (arms: { theme: string; share: number }[]) => {
    const rest = Math.max(0, 100 - arms.reduce((sum, a) => sum + a.share, 0));
    return { rest, all: [rest, ...arms.map((a) => Math.max(0, a.share))] };
  };

  const missingLines = notInBuild.map((id) => (
    <InlineAlert key={id} tone="warning">
      {t("themeTest.notInBuild", { theme: id })}
    </InlineAlert>
  ));

  const currentRow = (share: number) => (
    <li className={`${styles.row} ${styles.testRow}`}>
      <span className={styles.testTheme}>
        <span className={styles.testThemeName}>{cur.name}</span>{" "}
        <span className={styles.muted}>{t("theme.isCurrent")}</span>
      </span>
      <span className={styles.mono}>{t("themeTest.percent", { n: share })}</span>
    </li>
  );

  let body: ReactNode;
  if (running && test) {
    const { rest, all } = shares(test.arms);
    body = (
      <>
        <span className={styles.mono}>{test.name}</span>
        <ul className={styles.rows}>
          {currentRow(rest)}
          {test.arms.map((a) => (
            <li key={a.theme} className={`${styles.row} ${styles.testRow}`}>
              <span className={styles.testTheme}>
                <span className={styles.testThemeName}>{a.name}</span>
              </span>
              <span className={styles.mono}>{t("themeTest.percent", { n: a.share })}</span>
            </li>
          ))}
        </ul>
        <ShareBar shares={all} />
        {missingLines}
        <div>
          <Button loading={busy === "stop"} disabled={busy !== undefined} onClick={() => setStopping(true)}>
            {t("themeTest.stop")}
          </Button>
        </div>
      </>
    );
  } else if (!draft) {
    const first = others[0];
    body = (
      <>
        <p className={styles.note}>{t("themeTest.help")}</p>
        <div>
          <Button
            disabled={!first}
            onClick={() => first && change({ name: "", arms: [{ theme: first.id, share: "50" }] })}
          >
            {t("themeTest.setUp")}
          </Button>
        </div>
      </>
    );
  } else {
    const { rest, all } = shares(draft.arms.map((a) => ({ theme: a.theme, share: Number(a.share) || 0 })));
    const free = others.find((th) => !draft.arms.some((a) => a.theme === th.id));
    const setArm = (i: number, over: Partial<Draft["arms"][number]>, pointer: string) =>
      change({ ...draft, arms: draft.arms.map((a, j) => (j === i ? { ...a, ...over } : a)) }, pointer);
    body = (
      <>
        <p className={styles.note}>{t("themeTest.help")}</p>
        <div className={styles.testName}>
          <TextField
            label={t("themeTest.name")}
            hint={t("themeTest.nameHint")}
            error={errors["/name"]}
            value={draft.name}
            readOnly={busy !== undefined}
            autoCapitalize="none"
            spellCheck={false}
            onChange={(e) => change({ ...draft, name: e.target.value }, "/name")}
          />
        </div>
        <ul className={styles.rows}>
          {currentRow(rest)}
          {draft.arms.map((a, i) => (
            <li key={i} className={`${styles.row} ${styles.testRow}`}>
              <div className={styles.testTheme}>
                <Select
                  label={t("themeTest.theme")}
                  required
                  disabled={busy !== undefined}
                  error={errors[`/arms/${i}/theme`]}
                  value={a.theme}
                  options={[
                    ...others.map((th) => ({
                      value: th.id,
                      label: th.name,
                      disabled: draft.arms.some((x, j) => j !== i && x.theme === th.id),
                    })),
                    // A theme of the draft this build lacks, or one that became the current one.
                    ...(others.some((th) => th.id === a.theme) ? [] : [{ value: a.theme, label: nameOf(a.theme) }]),
                  ]}
                  onChange={(theme) => setArm(i, { theme }, `/arms/${i}/theme`)}
                />
              </div>
              <div className={styles.testShare}>
                <TextField
                  label={t("themeTest.share")}
                  error={errors[`/arms/${i}/share`]}
                  inputMode="numeric"
                  value={a.share}
                  readOnly={busy !== undefined}
                  onChange={(e) => {
                    if (/^\d{0,3}$/.test(e.target.value)) setArm(i, { share: e.target.value }, `/arms/${i}/share`);
                  }}
                />
              </div>
              <IconButton
                className={styles.testRemove}
                label={t("themeTest.removeArm", { theme: nameOf(a.theme) })}
                icon={<X size={16} />}
                // A test has at least one other theme: "Remove" below takes the whole draft.
                disabled={draft.arms.length === 1 || busy !== undefined}
                onClick={() => change({ ...draft, arms: draft.arms.filter((_, j) => j !== i) })}
              />
            </li>
          ))}
        </ul>
        {errors["/arms"] && <InlineAlert tone="error">{errors["/arms"]}</InlineAlert>}
        <ShareBar shares={all} />
        {missingLines}
        {armIds.map((id, i) => {
          const th = themeOf(id)!;
          const off = th.missingModules ?? [];
          const answer = impacts[i];
          const goes = answer?.data ? switchLines(site.id, { name: th.name }, answer.data, manifest.menuSlots) : [];
          return (
            <div key={id} className={styles.testImpact}>
              {off.length > 0 && (
                <span className={styles.themeNeeds}>
                  {t("theme.needs", { theme: th.name, module: off.join(", ") })}
                </span>
              )}
              {answer?.isError && <InlineAlert tone="error">{t("theme.impactFailed")}</InlineAlert>}
              <GoesOut goes={goes} />
            </div>
          );
        })}
        <div className={styles.testActions}>
          {free && draft.arms.length < MAX_ARMS && (
            <Button
              disabled={busy !== undefined}
              onClick={() => change({ ...draft, arms: [...draft.arms, { theme: free.id, share: "10" }] })}
            >
              {t("themeTest.add")}
            </Button>
          )}
          <span className={styles.spacer} />
          <Button
            variant="ghost"
            loading={busy === "remove"}
            disabled={busy !== undefined}
            onClick={() => void remove()}
          >
            {t("themeTest.remove")}
          </Button>
          <Button
            loading={busy === "save"}
            disabled={busy !== undefined || (test !== null && !dirty)}
            onClick={() => void save(draft)}
          >
            {t("themeTest.save")}
          </Button>
          <Button
            variant="primary"
            loading={busy === "start"}
            // Modules are switched on by modules.manage only.
            disabled={
              busy !== undefined || !test || dirty || notInBuild.length > 0 || (missing.length > 0 && !canModules)
            }
            onClick={() => test && void start(test)}
          >
            {t("themeTest.start")}
          </Button>
        </div>
      </>
    );
  }

  return (
    <section className={styles.sec} aria-labelledby="sec-theme-test">
      <div className={styles.secHead}>
        <h2 id="sec-theme-test" className={styles.secTitle}>
          {t("themeTest.title")}
        </h2>
        {running && test && (
          <>
            <span className={styles.mark}>{t("themeTest.running")}</span>
            <span className={styles.spacer} />
            <span className={styles.secSub}>{t("themeTest.since", { time: formatDateTime(test.startedAt) })}</span>
          </>
        )}
      </div>
      <div className={styles.secBody}>
        {failed && <InlineAlert tone="error">{failed}</InlineAlert>}
        {body}
      </div>
      {dialog}
      {stopping && running && test && (
        <StopDialog
          site={site.id}
          current={cur.id}
          choices={[
            { id: cur.id, name: cur.name },
            ...test.arms.filter((a) => themeOf(a.theme)).map((a) => ({ id: a.theme, name: a.name })),
          ]}
          slots={manifest.menuSlots}
          unsaved={unsaved}
          onClose={() => setStopping(false)}
          onStop={(theme) => void stop(theme)}
        />
      )}
    </section>
  );
}

// The visitors' split: the current theme first. The rows say the numbers.
function ShareBar({ shares }: { shares: number[] }) {
  return (
    <div className={styles.shareBar} aria-hidden="true">
      {shares.map((share, i) => (
        <span key={i} style={{ flexGrow: share }} />
      ))}
    </div>
  );
}

interface StopDialogProps {
  site: number;
  current: string;
  choices: { id: string; name: string }[];
  slots: MenuSlot[] | undefined;
  unsaved?: string;
  onClose: () => void;
  onStop: (theme: string) => void;
}

// Which theme stays, and what goes out with it when it is not the current one. Focus starts on Cancel and nothing is
// a form: Enter never confirms. The button waits for the pages; a check that failed does not block stopping.
function StopDialog({ site, current, choices, slots, unsaved, onClose, onStop }: StopDialogProps) {
  const [picked, setPicked] = useState(current);
  const cancel = useRef<HTMLButtonElement>(null);
  const impact = useQuery({ ...impactQuery(site, picked), enabled: picked !== current, staleTime: 0 });
  const name = choices.find((c) => c.id === picked)?.name ?? picked;
  return (
    <Modal
      open
      title={t("themeTest.stopTitle")}
      phone="dialog"
      onClose={onClose}
      initialFocus={cancel}
      footer={
        <>
          <Button ref={cancel} onClick={onClose}>
            {t("ui.cancel")}
          </Button>
          <Button variant="primary" disabled={picked !== current && impact.isFetching} onClick={() => onStop(picked)}>
            {t("themeTest.stopConfirm")}
          </Button>
        </>
      }
    >
      <div className={styles.dialogBody}>
        <fieldset className={styles.choices}>
          <legend className={styles.goesOutLabel}>{t("themeTest.stopWhich")}</legend>
          {choices.map((c) => (
            <label key={c.id} className={styles.choice}>
              <input type="radio" name="theme-stays" checked={picked === c.id} onChange={() => setPicked(c.id)} />
              {c.name}
            </label>
          ))}
        </fieldset>
        {unsaved !== undefined && unsaved !== picked && (
          <p className={styles.dialogText}>{t("theme.confirmDiscard")}</p>
        )}
        {picked !== current && impact.isError && <InlineAlert tone="error">{t("theme.impactFailed")}</InlineAlert>}
        {picked !== current && impact.data && <GoesOut goes={switchLines(site, { name }, impact.data, slots)} />}
      </div>
    </Modal>
  );
}
