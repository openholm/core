import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { useEffect, useRef, useState } from "react";
import { Navigate, useParams } from "react-router";
import { api } from "../api/client";
import { ApiError, unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { SchemaForm } from "../forms/SchemaForm";
import type { FieldErrors, Schema } from "../forms/SchemaForm";
import { tokens } from "../forms/pointer";
import { t, tOr } from "../i18n/t";
import { NotFound } from "../shell/Placeholders";
import { useShell } from "../shell/context";
import { useLeaveGuard } from "../shell/useLeaveGuard";
import { Button, InlineAlert, Skeleton, useToast } from "../ui";
import styles from "./area.module.css";
import { PageHead } from "./PageHead";
import type { SaveState } from "./SaveBar";
import { SaveBar, useOnline, useSaveWhenOnline } from "./SaveBar";
import { useLocales } from "./useLocales";

type Group = components["schemas"]["SettingsGroupOut"];

// The manifest names one Settings item per group the person may edit ("site.<group>").
export const GROUP_ITEM = "site.";

export const settingsKey = (site: number) => ["settings", site] as const;

// /settings/site/:group — one settings group (General, Contact and social, SEO defaults, Analytics), saved live.
// /settings/site opens the first group the person may edit, else the site's first screen (a Sites row opens a site
// whose settings are not theirs).
export function SiteSettings() {
  const { group } = useParams();
  const { manifest } = useShell();
  const items = manifest.sections.flatMap((s) => s.items).filter((i) => i.id.startsWith(GROUP_ITEM));
  if (!group) {
    const first = items[0];
    return <Navigate to={first ? first.route : "/"} replace />;
  }
  if (!items.some((i) => i.id === GROUP_ITEM + group)) return <NotFound />;
  return <GroupScreen id={group} />;
}

function GroupScreen({ id }: { id: string }) {
  const { site } = useShell();
  const groups = useQuery({
    queryKey: settingsKey(site.id),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/settings", { params: { path: { site: site.id } } })) ?? [],
  });
  const locales = useLocales(site.id);
  const g = groups.data?.find((x) => x.id === id);

  if (groups.isError) {
    return (
      <InlineAlert tone="error" action={<Button size="sm" onClick={() => void groups.refetch()}>{t("common.retry")}</Button>}>
        {t("siteSettings.loadFailed")}
      </InlineAlert>
    );
  }
  if (groups.isPending || locales.isPending) {
    return (
      <div className={styles.page} role="status" aria-label={t("ui.loading")}>
        <Skeleton height={28} width="30%" />
        <Skeleton height={120} />
      </div>
    );
  }
  if (!g) return <NotFound />;
  // A hidden language leaves the per-language rows; its stored value is kept as it is.
  const list = locales.data ?? [];
  return (
    <GroupForm
      key={`${site.id}:${g.id}`}
      group={g}
      locales={list.filter((l) => !l.hidden).map((l) => l.code)}
      hiddenLocales={list.filter((l) => l.hidden).map((l) => l.code)}
    />
  );
}

export interface GroupFormProps {
  group: Group;
  locales: string[];
  hiddenLocales: string[];
  // Inside another screen (the Theme section): no page head; the section takes this title and note.
  embedded?: { title: string; sub?: string; top?: ReactNode };
  // After a save, instead of updating the settings list (theme groups are not in it).
  onSaved?: (group: Group) => void;
  // Told whether the form has unsaved edits, and false when it goes away.
  onDirty?: (dirty: boolean) => void;
  // The screen around guards leaving itself (a router takes one blocker).
  unguarded?: boolean;
}

// One settings group as a form with the save bar: Save makes it live at once.
export function GroupForm({ group, locales, hiddenLocales, embedded, onSaved, onDirty, unguarded }: GroupFormProps) {
  const { site } = useShell();
  const client = useQueryClient();
  const toast = useToast();
  const schema = (group.schema ?? {}) as Schema;
  const [saved, setSaved] = useState<unknown>(group.value);
  const [draft, setDraft] = useState<unknown>(group.value);
  const [errors, setErrors] = useState<FieldErrors>({});
  const [state, setState] = useState<SaveState>({ kind: "idle" });
  const online = useOnline();
  const changes = countChanges(saved, draft);
  const dirty = changes > 0;
  const onDirtyRef = useRef(onDirty);
  onDirtyRef.current = onDirty;
  useEffect(() => onDirtyRef.current?.(dirty), [dirty]);
  useEffect(() => () => onDirtyRef.current?.(false), []);

  // A newer value from the server (another tab's save, after a refetch) replaces the form while it has no edits.
  const [seen, setSeen] = useState<unknown>(group.value);
  if (group.value !== seen) {
    setSeen(group.value);
    if (!dirty && state.kind === "idle") {
      setSaved(group.value);
      setDraft(group.value);
    }
  }

  // Installation settings belong to the whole admin, not to the open site.
  const installation = group.scope === "installation";
  const title = embedded?.title ?? tOr(schema["x-openholm-label"], group.label);
  const sub = tOr(schema["x-openholm-help"], typeof schema["description"] === "string" ? schema["description"] : "");

  async function save() {
    setState({ kind: "saving" });
    try {
      const out = unwrap(
        await api.PUT("/sites/{site}/settings/{group}", { params: { path: { site: site.id, group: group.id } }, body: draft as never }),
      );
      setSaved(out.value);
      setDraft(out.value);
      setErrors({});
      setState({ kind: "idle" });
      toast.push({ message: installation ? t("siteSettings.savedInstallation") : t("siteSettings.saved", { host: site.host }), tone: "success" });
      if (onSaved) onSaved(out);
      else client.setQueryData<Group[]>(settingsKey(site.id), (list) => list?.map((x) => (x.id === out.id ? out : x)));
      // The site name shows in the switcher and the Sites list.
      void client.invalidateQueries({ queryKey: ["me"] });
      void client.invalidateQueries({ queryKey: ["sites"] });
    } catch (err) {
      if (err instanceof ApiError && err.status === 422) {
        const found: FieldErrors = {};
        for (const e of err.problem?.errors ?? []) if (e.location) found[e.location] = e.message ?? "";
        const first = Object.keys(found)[0] ?? "";
        setErrors(found);
        setState({ kind: "invalid", count: Math.max(1, Object.keys(found).length), field: fieldName(schema, first) || title });
      } else {
        setState({ kind: "failed" });
      }
    }
  }
  const requestSave = useSaveWhenOnline(online, () => void save());

  // An edited field drops its refusal; the bar recounts what is left.
  function change(next: unknown) {
    const left: FieldErrors = {};
    for (const [ptr, msg] of Object.entries(errors)) if (JSON.stringify(at(next, ptr)) === JSON.stringify(at(draft, ptr))) left[ptr] = msg;
    setDraft(next);
    if (Object.keys(left).length === Object.keys(errors).length) return;
    setErrors(left);
    const first = Object.keys(left)[0];
    setState(first === undefined ? { kind: "idle" } : { kind: "invalid", count: Object.keys(left).length, field: fieldName(schema, first) || title });
  }

  function discard() {
    setDraft(saved);
    setErrors({});
    setState({ kind: "idle" });
  }

  const body = (
    <>
      {!online && (
        <InlineAlert tone="warning">
          <b>{t("offline.title")}</b> {t("offline.body")}
        </InlineAlert>
      )}
      <section className={styles.sec} aria-labelledby={`sec-${group.id}`}>
        <div className={embedded ? styles.secHead : `${styles.secHead} ${styles.repeats}`}>
          <h2 id={`sec-${group.id}`} className={styles.secTitle}>
            {title}
          </h2>
          {embedded?.sub && <span className={styles.secSub}>{embedded.sub}</span>}
        </div>
        <div className={styles.secBody}>
          {embedded?.top}
          <SchemaForm
            schema={schema}
            value={draft}
            onChange={change}
            errors={errors}
            locales={locales}
            hiddenLocales={hiddenLocales}
            // The answer of a save in flight replaces the value; edits meanwhile would be lost.
            readOnly={state.kind === "saving"}
          />
        </div>
      </section>
      {(dirty || state.kind !== "idle") && (
        <SaveBar what="settings" changes={changes} host={installation ? undefined : site.host} state={state} online={online} onDiscard={discard} onSave={requestSave} />
      )}
      {!unguarded && <LeaveGuard dirty={dirty} />}
    </>
  );
  if (embedded) return body;
  return (
    <div className={styles.page}>
      <PageHead crumb={installation ? t("area.crumbWorkspace") : t("area.crumb", { site: site.name })} title={title} sub={sub} />
      {body}
    </div>
  );
}

// The unsaved-changes question, for a form or for a screen with several of them.
export function LeaveGuard({ dirty }: { dirty: boolean }) {
  return useLeaveGuard(dirty).dialog;
}

// The label of the field an error pointer names ("/tagline/uk" → "Tagline · per language").
function fieldName(schema: Schema, pointer: string): string {
  const path = tokens(pointer) ?? [];
  let node: unknown = schema;
  let name = "";
  for (const token of path) {
    const props = (node as Schema | undefined)?.["properties"];
    const next = props && typeof props === "object" ? (props as Schema)[token] : undefined;
    if (!next || typeof next !== "object") break;
    node = next;
    const s = next as Schema;
    name = tOr(s["x-openholm-label"], typeof s["title"] === "string" ? s["title"] : token);
  }
  return name;
}

// The value at a JSON pointer; undefined when it is not there.
function at(doc: unknown, pointer: string): unknown {
  let v = doc;
  for (const token of tokens(pointer) ?? []) v = typeof v === "object" && v !== null ? (v as Record<string, unknown>)[token] : undefined;
  return v;
}

// How many values differ between two JSON documents, counted at the leaves (a changed tagline row is one).
export function countChanges(a: unknown, b: unknown): number {
  if (Array.isArray(a) || Array.isArray(b)) return JSON.stringify(a) === JSON.stringify(b) ? 0 : 1;
  const isObj = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null;
  if (isObj(a) || isObj(b)) {
    const x = isObj(a) ? a : {};
    const y = isObj(b) ? b : {};
    let n = 0;
    for (const k of new Set([...Object.keys(x), ...Object.keys(y)])) n += countChanges(x[k], y[k]);
    return n;
  }
  return a === b || (blankish(a) && blankish(b)) ? 0 : 1;
}

// A missing value and an empty string are the same to the website.
const blankish = (v: unknown) => v === undefined || v === "";
