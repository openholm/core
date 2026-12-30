import { useQuery } from "@tanstack/react-query";
import { ChevronLeft, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { useMemo, useRef, useState } from "react";
import { Link, useParams } from "react-router";
import { ApiError } from "../../api/errors";
import { Node } from "../../forms/fields";
import type { Span } from "../../forms/inline/spans";
import { isSpanList } from "../../forms/inline/spans";
import type { FieldErrors } from "../../forms/SchemaForm";
import { useHistory, useRevision } from "../../history/api";
import type { Comparable } from "../../history/diff";
import { compareEntries, display } from "../../history/diff";
import { t } from "../../i18n/t";
import { useShell } from "../../shell/context";
import { NotFound } from "../../shell/Placeholders";
import { useLeaveGuard } from "../../shell/useLeaveGuard";
import { useTabUnsaved } from "../../shell/tabs/unsaved";
import { Button, InlineAlert, Skeleton, StatusPill, useToast } from "../../ui";
import { Warning } from "../coverage";
import type { BlockDef, Draft } from "../draft";
import { adoptIds, isObject, payloadOf, snapshotOf, withoutShared } from "../draft";
import head from "../EditorHeader.module.css";
import type { Base } from "../editorState";
import { stateOf } from "../editorState";
import { itemVars, listPathOf, pluralText } from "../labels";
import { PublishMenu } from "../PublishMenu";
import { SaveIndicator } from "../SaveIndicator";
import { useAutosave } from "../useAutosave";
import { onFreshVersion, serverDraft, unsharedOf, withSharedOf } from "../openEntry";
import { useConflict } from "../useConflict";
import { useOutside } from "../useOutside";
import type { Entry } from "../useEntry";
import { entryQuery, pillOf, useEntry, useEntryCalls } from "../useEntry";
import type { Row, Side } from "./rows";
import { buildRows, changedKeys, getAt, isChanged, setAt } from "./rows";
import styles from "./SideBySide.module.css";

// Nothing: the older side when the translation was made before the source was ever published.
const NOTHING: Comparable = { slug: "", fields: {}, blocks: [] };

// Screen of /c/:type/:id/translate: one translation beside its source, field by field.
export function SideBySide() {
  const { type, id } = useParams();
  const { manifest } = useShell();
  if (!type || !id || !manifest.collections[type]) return <NotFound />;
  return <Loader type={type} id={id} />;
}

function Loading() {
  return (
    <div role="status" aria-label={t("ui.loading")} className={styles.loading}>
      <Skeleton height={28} width="30%" />
      <Skeleton height={36} />
      <Skeleton height={120} />
    </div>
  );
}

// Loads the translation as the server has it now; a reload after a conflict starts the screen again from it.
function Loader({ type, id }: { type: string; id: string }) {
  const { site } = useShell();
  const toast = useToast();
  const query = useEntry(site.id, type, id);
  const [generation, setGeneration] = useState(0);

  if (query.isError && !query.data) {
    const missing = query.error instanceof ApiError && query.error.status === 404;
    return missing ? (
      <NotFound />
    ) : (
      <InlineAlert tone="error" action={<Button size="sm" onClick={() => void query.refetch()}>{t("common.retry")}</Button>}>
        {t("shell.loadFailed")}
      </InlineAlert>
    );
  }
  if (!query.data || !query.isFetchedAfterMount) return <Loading />;

  async function latest(): Promise<Entry | null> {
    const result = await query.refetch();
    if (result.isSuccess) return result.data;
    toast.push({ message: t("editor.reloadFailed"), tone: "error" });
    return null;
  }
  async function reload() {
    if (await latest()) setGeneration((g) => g + 1);
  }
  return <Screen key={`${id}:${generation}`} type={type} entry={query.data} reload={reload} latest={latest} />;
}

// The draft exactly as stored: what the screen does not show goes back unchanged.
function draftOf(entry: Entry): Draft {
  return {
    slug: entry.slug,
    fields: isObject(entry.fields) ? entry.fields : {},
    blocks: Array.isArray(entry.blocks) ? (entry.blocks as unknown[]) : [],
  };
}

type Busy = "publish" | null;

interface ScreenProps {
  type: string;
  entry: Entry;
  reload: () => Promise<void>;
  latest: () => Promise<Entry | null>;
}

function Screen({ type, entry, reload, latest }: ScreenProps) {
  const { me, site, manifest } = useShell();
  const collection = manifest.collections[type]!;
  const { perms } = collection;
  const defs = collection.blocks as Record<string, BlockDef>;
  const hasBlocks = (collection as { hasBlocks?: boolean }).hasBlocks !== false;
  const calls = useEntryCalls(site.id, type);
  const toast = useToast();

  // A translation never sends its shared fields: they belong to the default language's row.
  const defaultLocale = manifest.site.defaultLocale;
  const unshared = useMemo(() => unsharedOf(entry.locale, defaultLocale, collection.fields), [entry.locale, defaultLocale, collection.fields]);

  const [draft, setDraft] = useState<Draft>(() => draftOf(entry));
  const draftRef = useRef(draft);
  const [base, setBase] = useState<Base>(() => ({ ...stateOf(entry, me.id, unshared), snapshot: snapshotOf(draftOf(entry)) }));
  const baseRef = useRef(base);
  const commit = (next: Base) => {
    baseRef.current = next;
    setBase(next);
  };
  const [saveErrors, setSaveErrors] = useState<FieldErrors>({});
  const [busy, setBusy] = useState<Busy>(null);
  // The publish in flight: a save waits for it, then reads the version it returned.
  const operation = useRef<Promise<unknown> | null>(null);

  // Same rules as the editor: a member limited to some languages reads the others but never changes them.
  const editLocales = manifest.site.editLocales ?? [];
  const outOfScope = editLocales.length > 0 && !editLocales.includes(entry.locale);
  const canEdit = !outOfScope && (perms.edit || (perms.editOwn && entry.createdBy === me.id));

  const conflicts = useConflict(reload, latest, (fresh) => {
    // My draft stays; the version and the saved draft to compare with are theirs, so the save sends mine.
    commit({ ...stateOf(fresh, me.id, unshared), snapshot: snapshotOf(draftOf(fresh)) });
    autosave.resume();
    void autosave.flush();
  });
  const autosave = useAutosave({
    save: persist,
    auto: canEdit,
    hasWork: () => mayWrite() && snapshotOf(draftRef.current) !== baseRef.current.snapshot,
  });
  const waiting = autosave.state === "pending" || autosave.state === "saving";
  // What a publish, a save or a move to the trash elsewhere does to this screen.
  const outside = useOutside({
    entry,
    read: calls.read,
    version: () => baseRef.current.version,
    same: sameDraft,
    take,
    edited: () => canEdit && snapshotOf(draftRef.current) !== baseRef.current.snapshot,
    autosave,
    conflicts,
    reload,
  });
  const readOnly = !canEdit || outside.gone;
  function mayWrite(): boolean {
    return canEdit && !outside.isGone();
  }
  const dirty = snapshotOf(draft) !== base.snapshot;
  // A page in the trash saves nothing more: only what was typed is worth asking about.
  const unsaved = outside.gone ? dirty : autosave.unsaved;
  const guard = useLeaveGuard(unsaved, () => (waiting ? autosave.flush() : null));
  // The document's tab shows ● while this work is not saved (or its save failed).
  useTabUnsaved(unsaved);

  function edit(key: string, value: unknown) {
    const next = setAt(draftRef.current, key, value);
    draftRef.current = next;
    setDraft(next);
    setSaveErrors((e) => {
      const { [key]: _gone, ...rest } = e;
      return rest;
    });
    if (snapshotOf(next) !== baseRef.current.snapshot && !outside.editedOver()) autosave.touch();
  }

  // The answer of a failed call on screen; a 409 conflict stops the saves until the banner is answered.
  function fail(err: unknown, quiet = false) {
    if (err instanceof ApiError) {
      if (err.status === 409 && err.code === "conflict") {
        outside.conflict({ name: err.problem?.updatedByName, at: err.problem?.updatedAt });
        return;
      }
      if (err.status === 422) {
        const found: FieldErrors = {};
        for (const e of err.problem?.errors ?? []) if (e.location && !(e.location in found)) found[e.location] = e.message ?? t("forms.error.invalid");
        if (Object.keys(found).length > 0) {
          setSaveErrors(found);
          return;
        }
      }
      if (err.status === 403) {
        toast.push({ message: t("editor.forbidden"), tone: "error" });
        return;
      }
    }
    if (!quiet) toast.push({ message: t("editor.saveFailed"), tone: "error" });
  }

  // The shared fields as the server has them, in the draft on screen and in the saved one: never an edit.
  function adoptShared(fresh: Entry) {
    const { fields } = draftOf(fresh);
    const next = withSharedOf(draftRef.current, fields, unshared);
    if (next === draftRef.current) return;
    draftRef.current = next;
    setDraft(next);
    commit({ ...baseRef.current, snapshot: snapshotOf(withSharedOf(JSON.parse(baseRef.current.snapshot) as Draft, fields, unshared)) });
  }

  // The server's entry with the draft this screen knows: its version and state, and nothing of what is typed.
  function take(fresh: Entry) {
    calls.keep(fresh);
    adoptShared(fresh);
    commit({ ...stateOf(fresh, me.id, unshared), snapshot: baseRef.current.snapshot });
  }
  function sameDraft(fresh: Entry): boolean {
    return serverDraft(fresh, unshared) === baseRef.current.server;
  }
  // For the calls that send the version: a publish elsewhere is no conflict (onFreshVersion).
  const fresher = { version: () => baseRef.current.version, read: () => calls.read(entry.id), same: sameDraft, take };

  // One save of the newest draft with the newest version: the whole target entry with the edited values in it.
  async function persist() {
    if (!mayWrite()) return;
    await operation.current?.catch(() => undefined);
    const sent = draftRef.current;
    if (snapshotOf(sent) === baseRef.current.snapshot) return;
    try {
      const saved = await outside.during(() => onFreshVersion((v) => calls.update(entry.id, withoutShared(payloadOf(sent, hasBlocks), unshared), v), fresher));
      const untouched = draftRef.current === sent;
      const kept = withSharedOf({ ...sent, blocks: adoptIds(sent.blocks, saved.blocks) }, draftOf(saved).fields, unshared);
      adoptShared(saved);
      commit({ ...stateOf(saved, me.id, unshared), snapshot: snapshotOf(kept) });
      if (untouched) {
        draftRef.current = kept;
        setDraft(kept);
      }
    } catch (err) {
      fail(err, true);
      throw err;
    }
  }

  // Runs a call after the pending edits are saved.
  async function run(kind: Exclude<Busy, null>, call: () => Promise<void>) {
    if (busy) return;
    setBusy(kind);
    try {
      if (!readOnly && !(await autosave.flush())) {
        toast.push({ message: t("editor.notDone"), tone: "error" });
        return;
      }
      const pending = outside.during(call);
      operation.current = pending;
      try {
        await pending;
      } finally {
        operation.current = null;
      }
    } finally {
      setBusy(null);
    }
  }

  // ---- The source ----
  const languages = base.languages;
  const sourceLocale = base.sourceLocale;
  const sourceId = languages.find((l) => l.locale === sourceLocale && l.id !== "")?.id ?? "";
  const source = useQuery({ ...entryQuery(site.id, type, sourceId), enabled: sourceId !== "" });
  const src = source.data;
  // A live source is read at its live version (what the translation is reviewed against); one never published, as its draft.
  const live = src?.status === "published" && src.publishedVersion > 0;
  const to = live ? src.publishedVersion : 0;
  const from = base.sourceVersion;
  const history = useHistory(site.id, type, sourceId, live);
  const idOf = (n: number) => history.data?.find((r) => r.kind === "version" && r.n === n)?.id ?? null;
  const lost = history.isSuccess && idOf(to) === null;
  const newer = useRevision(site.id, type, sourceId, live && !lost ? idOf(to) : null);
  const older = useRevision(site.id, type, sourceId, live && from > 0 && from < to ? idOf(from) : null);
  const shown: Side | undefined = !src ? undefined : live && !lost ? newer.data : src;
  const sourceFailed = source.isError || history.isError || newer.isError;

  const changed = useMemo(() => {
    if (!live || from >= to || !newer.data) return [];
    const left = from > 0 ? older.data : NOTHING;
    return left ? changedKeys(compareEntries(left, newer.data, defs)) : [];
  }, [live, from, to, newer.data, older.data, defs]);

  // The rows follow the entry as loaded; the values on the right are read from the draft.
  const built = useMemo(() => (shown ? buildRows(shown, entry, collection, manifest.site.themes) : undefined), [shown, entry, collection, manifest.site.themes]);

  const publish = (note: string | undefined) =>
    run("publish", async () => {
      try {
        // Published elsewhere meanwhile: there is nothing left to do.
        const done = await onFreshVersion(
          (v, fresh) => (fresh && fresh.status === "published" && !fresh.changed ? Promise.resolve(fresh) : calls.publish(entry.id, v, note)),
          fresher,
        );
        commit({ ...stateOf(done, me.id, unshared), snapshot: baseRef.current.snapshot });
        toast.push({ message: t("editor.published", itemVars(collection)), tone: "success" });
      } catch (err) {
        fail(err);
      }
    });

  // ---- View ----
  const back = { to: listPathOf(type, collection), label: pluralText(collection) };
  const tgt = entry.locale;
  const direction = from > 0 ? t("translate.direction", { src: sourceLocale, n: from, tgt }) : t("translate.directionDraft", { src: sourceLocale, tgt });
  const isLive = base.status === "published";
  const issuesBlock = base.issues.length > 0;
  const publishDisabled = issuesBlock || busy !== null || conflicts.conflict !== null || outside.changed || (isLive && !base.differs && !dirty);
  const errors: FieldErrors = { ...Object.fromEntries(base.issues.map((i) => [i.pointer, i.message])), ...saveErrors };
  const editorHref = `/c/${type}/${entry.id}`;

  const ctx: CellCtx = { draft, errors, readOnly, editorHref, onEdit: edit };
  const sourceHead = live ? t("translate.sourceHead", { src: sourceLocale, n: to }) : t("translate.sourceHeadDraft", { src: sourceLocale });

  let body: ReactNode;
  if (sourceLocale === "" || sourceId === "") {
    body = <InlineAlert tone="info">{t("translate.notTranslation")}</InlineAlert>;
  } else if (sourceFailed) {
    body = (
      <InlineAlert tone="error" action={<Button size="sm" onClick={() => void source.refetch()}>{t("common.retry")}</Button>}>
        {t("translate.sourceFailed", { src: sourceLocale })}
      </InlineAlert>
    );
  } else if (!built) {
    body = <Loading />;
  } else {
    const rows = "mismatch" in built ? built.rows : built;
    const own = rows.filter((r) => !r.shared);
    const shared = rows.filter((r) => r.shared);
    body = (
      <>
        <div className={`${styles.sbs} ${styles.hd}`}>
          <div />
          <div className={styles.src}>
            <span>{sourceHead}</span>
            <span className={styles.muted}>{t("translate.readOnly")}</span>
          </div>
          <div className={styles.tgt}>
            <span className={styles.mono}>{tgt}</span>
          </div>
        </div>
        {groupsOf(own).map(([group, list]) => (
          <section key={group} aria-label={group}>
            <div className={styles.tgrp}>{group}</div>
            {list.map((row) => (
              <FieldRow key={row.key} row={row} ctx={ctx} changed={isChanged(row.key, changed) ? t("translate.changed", { src: sourceLocale }) : undefined} />
            ))}
          </section>
        ))}
        {"mismatch" in built && (
          <div className={styles.mismatch} role="status">
            <TriangleAlert size={16} aria-hidden="true" className={styles.warnIcon} />
            <div className={styles.mismatchText}>
              <strong>{t("translate.mismatch.title", { src: sourceLocale })}</strong>
              <span>{t("translate.mismatch.body", { tgt })}</span>
            </div>
            <Link to={editorHref} className={styles.linkButton}>
              {t("translate.mismatch.open")}
            </Link>
          </div>
        )}
        {shared.length > 0 && (
          <section aria-label={t("translate.shared.title")}>
            <div className={styles.tgrp}>
              <span>{t("translate.shared.title")}</span>
              <span className={styles.muted}>{t("translate.shared.note", { src: defaultLocale })}</span>
            </div>
            {shared.map((row) => (
              <div key={row.key} role="group" aria-label={row.label} className={`${styles.sbs} ${styles.shared}`}>
                <div className={styles.rl}>{row.label}</div>
                <div className={`${styles.src} ${styles.wide}`}>
                  <SourceValue row={row} />
                </div>
              </div>
            ))}
          </section>
        )}
      </>
    );
  }

  return (
    <div className={styles.page}>
      <header className={head.bar}>
        <Link to={back.to} className={styles.back}>
          <ChevronLeft size={16} aria-hidden="true" />
          {back.label}
        </Link>
        <span className={styles.sep} aria-hidden="true" />
        <span className={styles.title}>{t("translate.title")}</span>
        <span className={styles.mono}>{direction}</span>
        <StatusPill status={pillOf({ status: base.status, changed: base.differs || dirty })} />
        {base.outdated && <Warning>{t("lang.outdated")}</Warning>}
        <SaveIndicator state={autosave.state} savedAt={autosave.savedAt} onRetry={() => void autosave.flush()} />
        <span className={head.spacer} />
        {perms.publish && !outOfScope && !outside.gone && (
          <PublishMenu
            label={isLive ? t("editor.publishChanges") : t("editor.publish")}
            disabled={publishDisabled}
            loading={busy === "publish"}
            onPublish={(note) => void publish(note)}
          />
        )}
      </header>
      {!outside.gone && conflicts.banner}
      {outside.banner}
      {!canEdit && <InlineAlert tone="info">{t(outOfScope ? "editor.readOnlyLocale" : "editor.readOnly")}</InlineAlert>}
      <main className={styles.main}>{body}</main>
      {guard.dialog}
    </div>
  );
}

// Consecutive rows of one group together, in order.
function groupsOf(rows: Row[]): [string, Row[]][] {
  const out: [string, Row[]][] = [];
  for (const row of rows) {
    const last = out[out.length - 1];
    if (last && last[0] === row.group) last[1].push(row);
    else out.push([row.group, [row]]);
  }
  return out;
}

interface CellCtx {
  draft: Draft;
  errors: FieldErrors;
  readOnly: boolean;
  editorHref: string;
  onEdit: (key: string, value: unknown) => void;
}

function FieldRow({ row, ctx, changed }: { row: Row; ctx: CellCtx; changed?: string }) {
  const name = row.key.slice(row.key.lastIndexOf("/") + 1);
  return (
    <div role="group" aria-label={row.label} className={styles.sbs}>
      <div className={styles.rl}>
        <span>{row.label}</span>
        {changed && <span className={styles.changed}>{changed}</span>}
      </div>
      <div className={styles.src}>
        <SourceValue row={row} />
      </div>
      <div className={styles.tgt}>
        {row.kind === "other" ? (
          <>
            <div className={styles.ro}>{shownValue(row, getAt(ctx.draft, row.key))}</div>
            {!ctx.readOnly && (
              <Link to={ctx.editorHref} className={styles.editLink}>
                {t("translate.editInEditor")}
              </Link>
            )}
          </>
        ) : (
          // A disabled fieldset covers the native controls; the rich field takes the flag itself.
          <fieldset className={styles.control} disabled={ctx.readOnly}>
            <Node
              ctx={{ root: row.root, errors: ctx.errors, readOnly: ctx.readOnly }}
              schema={row.schema}
              name={name}
              value={getAt(ctx.draft, row.key)}
              onChange={(v) => ctx.onEdit(row.key, v)}
              pointer={row.key}
              required={row.required}
              depth={1}
            />
          </fieldset>
        )}
      </div>
    </div>
  );
}

function SourceValue({ row }: { row: Row }) {
  return <div className={styles.value}>{shownValue(row, row.source)}</div>;
}

// A value as read-only text: rich text with its marks, anything else as the history shows it; "—" when empty.
function shownValue(row: Row, value: unknown): ReactNode {
  if (row.kind === "rich" && isSpanList(value)) return <Spans spans={value} />;
  const text = display(value);
  return text === "" ? <span className={styles.muted}>{t("translate.empty")}</span> : text;
}

function Spans({ spans }: { spans: Span[] }) {
  return (
    <>
      {spans.map((s, i) => {
        let node: ReactNode = s.text;
        const marks = s.marks ?? [];
        if (marks.includes("code")) node = <code>{node}</code>;
        if (marks.includes("em")) node = <em>{node}</em>;
        if (marks.includes("strong")) node = <strong>{node}</strong>;
        if (s.href || s.docref || s.mediaref) node = <span className={styles.link}>{node}</span>;
        return <span key={i}>{node}</span>;
      })}
    </>
  );
}
