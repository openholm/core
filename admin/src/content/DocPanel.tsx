import { ChevronDown, ChevronRight, FileText, History, Image as ImageIcon, Languages, Lock, PanelRight, Search, TriangleAlert } from "lucide-react";
import type { ReactNode, Ref } from "react";
import { useEffect, useId, useRef, useState } from "react";
import { Link } from "react-router";
import { SchemaForm } from "../forms/SchemaForm";
import type { FieldErrors, Schema } from "../forms/SchemaForm";
import { t } from "../i18n/t";
import { useMediaItem } from "../media/api";
import { Thumb } from "../media/MediaTile";
import { useMediaScope } from "../media/scope";
import { Field, IconButton } from "../ui";
import { isObject } from "./draft";
import styles from "./DocPanel.module.css";
import type { Base, Issue } from "./editorState";
import { formatDateTime } from "./format";
import type { PanelSection, PanelState } from "./usePanel";

// "1 problem" / "3 problems".
export const problemsOf = (n: number, one: string, many: string) => (n === 1 ? t(one) : t(many, { n }));

export interface DocPanelProps {
  type: string;
  // Undefined for a page not saved yet: no history and no checklist.
  entryId?: string;
  // The fields the canvas does not edit (title and description live there); null when there are none.
  restSchema: Schema | null;
  fields: Record<string, unknown>;
  onFields: (value: unknown) => void;
  slug: string;
  // What the address starts with before the slug, shown in front of the URL field ("/uk/blog/"; "/" for pages).
  slugPrefix?: string;
  onSlug: (slug: string) => void;
  errors: FieldErrors;
  readOnly: boolean;
  // A translation of a type with shared fields: they are edited in this language, at href.
  shared?: { locale: string; href?: string };
  slugFixed: boolean;
  // The type holds the site's home page: the URL field says which address that is.
  homeType?: boolean;
  // Address of the published copy; undefined while the page is not live.
  liveSlug?: string;
  // The published version and its date, "Last changed … by …".
  history: Pick<Base, "publishedVersion" | "lastPublishedAt" | "lastChange">;
  // The publish checklist; undefined without the right to publish. Warnings are suggestions: publishing goes ahead.
  issues?: Issue[];
  warnings?: Issue[];
  // "Hero (block 2)" for a pointer into a block.
  whereOf: (pointer: string) => string | undefined;
  onJump: (pointer: string) => void;
  state: PanelState;
  // Inside the details screen of a phone, which has the title and the way back.
  phone?: boolean;
  // The sections between the document fields and History: SEO, Translations, Menu.
  children?: ReactNode;
}

// The page cover ("Cover image") is the document field named cover, when it is a media field.
const COVER_POINTER = "/fields/cover/id";

export function coverField(rest: Schema | null): boolean {
  const props = rest?.["properties"];
  const cover = isObject(props) ? props["cover"] : undefined;
  return isObject(cover) && cover["x-openholm-widget"] === "media";
}

// The file chosen as the cover, if any.
export function coverPid(fields: Record<string, unknown>): string | undefined {
  const v = fields["cover"];
  return isObject(v) && typeof v["id"] === "string" && v["id"] !== "" ? v["id"] : undefined;
}

// A collapsible part of the panel: chevron, title, a short line on the right.
export function Section({ id, title, meta, state, children }: { id: PanelSection; title: string; meta: ReactNode; state: PanelState; children: ReactNode }) {
  const bodyId = useId();
  const ref = useRef<HTMLElement>(null);
  const open = state.expanded.has(id);
  const reveal = state.reveal?.section === id ? state.reveal.n : 0;
  useEffect(() => {
    if (reveal > 0) ref.current?.scrollIntoView?.({ block: "nearest", behavior: "smooth" });
  }, [reveal]);
  return (
    <section ref={ref} className={styles.sec}>
      <button type="button" className={styles.sech} aria-expanded={open} aria-controls={bodyId} onClick={() => state.toggle(id)}>
        {open ? <ChevronDown size={16} aria-hidden="true" /> : <ChevronRight size={16} aria-hidden="true" />}
        <span className={styles.sechTitle}>{title}</span>
        {meta}
      </button>
      {open && (
        <div id={bodyId} className={styles.secBody}>
          {children}
        </div>
      )}
    </section>
  );
}

// Right panel of the editor: the address and other document fields, SEO, Translations, Menu, History, Publish
// checklist.
export function DocPanel(p: DocPanelProps) {
  const { state, history } = p;
  const ref = useRef<HTMLElement>(null);
  // The rail's cover button opened the panel: the cover field is scrolled to and takes the focus, once.
  const cover = state.reveal?.section === "cover" ? state.reveal.n : 0;
  useEffect(() => {
    if (cover === 0 || !state.claim(cover)) return;
    const field = ref.current?.querySelector<HTMLElement>(`[data-pointer="${COVER_POINTER}"]`);
    field?.scrollIntoView?.({ block: "nearest", behavior: "smooth" });
    field?.focus({ preventScroll: true });
  }, [cover, state]);
  const version =
    history.publishedVersion > 0 && history.lastPublishedAt
      ? t("doc.history.version", { n: history.publishedVersion, date: formatDateTime(history.lastPublishedAt) })
      : t("doc.history.none");
  const issues = p.issues;
  const warnings = p.warnings ?? [];
  // Problems first; with none, the suggestions ("Ready · 1 suggestion").
  const line =
    issues && issues.length > 0
      ? problemsOf(issues.length, "doc.checklist.toFixOne", "doc.checklist.toFix")
      : warnings.length > 0
        ? problemsOf(warnings.length, "doc.checklist.readyOne", "doc.checklist.ready")
        : t("doc.checklist.none");
  const rows = [...(issues ?? []).map((issue) => ({ issue, warn: false })), ...warnings.map((issue) => ({ issue, warn: true }))];
  const Frame = p.phone ? "div" : "aside";
  return (
    <Frame ref={ref as Ref<HTMLDivElement>} className={p.phone ? undefined : styles.panel} aria-label={p.phone ? undefined : t("doc.panel")}>
      {!p.phone && (
        <div className={styles.head}>
          <span className={styles.headTitle}>{t("doc.document")}</span>
          <IconButton label={t("doc.collapse")} icon={<PanelRight size={16} />} className={styles.collapse} onClick={() => state.setOpen(false)} />
        </div>
      )}
      <div className={styles.doc}>
        {/* Publishing locks the address again. */}
        <Address key={p.liveSlug ?? ""} {...p} />
        {p.restSchema && <SchemaForm schema={p.restSchema} value={p.fields} onChange={p.onFields} errors={p.errors} pointer="/fields" readOnly={p.readOnly} shared={p.shared} />}
      </div>
      {p.children}
      {p.entryId !== undefined && (
        <Section id="history" title={t("doc.history")} meta={<span className={styles.meta}>{version}</span>} state={state}>
          {history.lastChange && <p className={styles.line}>{history.lastChange}</p>}
          <Link to={`/c/${p.type}/${p.entryId}/history`} className={styles.link}>
            {t("doc.history.open")}
          </Link>
        </Section>
      )}
      {p.entryId !== undefined && issues && (
        <Section
          id="checklist"
          title={t("doc.checklist")}
          meta={
            issues.length > 0 ? (
              <span className={styles.problems}>{problemsOf(issues.length, "doc.checklist.one", "doc.checklist.many")}</span>
            ) : (
              warnings.length > 0 && <span className={styles.meta}>{problemsOf(warnings.length, "doc.checklist.suggestionOne", "doc.checklist.suggestionMany")}</span>
            )
          }
          state={state}
        >
          <p className={styles.line}>{line}</p>
          {rows.length > 0 && (
            <ul className={styles.issues} aria-label={t("doc.checklist")}>
              {rows.map(({ issue, warn }, i) => {
                const where = p.whereOf(issue.pointer);
                return (
                  <li key={`${issue.pointer}-${i}`} className={`${styles.issue} ${warn ? styles.suggestion : ""}`}>
                    <span className={styles.issueText}>{where ? `${where}: ${issue.message}` : issue.message}</span>
                    <button type="button" className={styles.goTo} onClick={() => p.onJump(issue.pointer)}>
                      {t("doc.checklist.goTo")}
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
        </Section>
      )}
    </Frame>
  );
}

// The address: locked on a live page until Unlock, since a change moves the public page.
function Address({ slug, slugPrefix = "/", onSlug, errors, readOnly, slugFixed, homeType, liveSlug }: DocPanelProps) {
  const [unlocked, setUnlocked] = useState(() => liveSlug === undefined || slug !== liveSlug);
  const locked = !slugFixed && !unlocked && liveSlug !== undefined;
  const moved = liveSlug !== undefined && slug !== liveSlug;
  // Until the page is live; an error takes its place (an empty address names "home" itself).
  const homeHint = homeType && !slugFixed && !readOnly && liveSlug === undefined && !errors["/slug"];
  let hint: ReactNode = null;
  if (slugFixed) hint = t("editor.slugFixed");
  else if (moved) hint = t("doc.address.redirect");
  else if (locked && !readOnly) {
    hint = (
      <>
        {t("doc.address.locked")}{" "}
        <button type="button" className={styles.unlock} onClick={() => setUnlocked(true)}>
          {t("doc.address.unlock")}
        </button>{" "}
        {t("doc.address.lockedTail")}
      </>
    );
  }
  return (
    <div className={styles.address}>
      {/* Required, but without the star: the design's URL field has none. */}
      <Field label={t("doc.url")} hint={homeHint ? t("doc.address.homeHint") : undefined} error={errors["/slug"]}>
        {(c) => (
          <span className={`${styles.url} ${locked || slugFixed || readOnly ? styles.urlLocked : ""} ${c["aria-invalid"] ? styles.urlInvalid : ""}`}>
            <span className={styles.urlPrefix} aria-hidden="true" title={slugPrefix}>
              {slugPrefix}
            </span>
            <input
              type="text"
              {...c}
              aria-required={!slugFixed || undefined}
              data-pointer="/slug"
              className={styles.urlInput}
              value={slug}
              disabled={readOnly || slugFixed}
              readOnly={locked}
              onChange={(e) => onSlug(e.target.value)}
            />
            {(locked || slugFixed) && <Lock size={14} aria-hidden="true" className={styles.urlLock} />}
          </span>
        )}
      </Field>
      {hint && <p className={styles.line}>{hint}</p>}
    </div>
  );
}

export interface DocRailProps {
  // Undefined for a page not saved yet.
  entryId?: string;
  // Undefined without the right to publish.
  issues?: Issue[];
  // The panel has these sections.
  seo?: boolean;
  translations?: boolean;
  // The page has a cover field: its picture (none yet when pid is undefined) opens the panel on it.
  cover?: { pid?: string };
  onOpen: (section: PanelSection) => void;
}

// The cover in the rail: its picture, or the image icon while there is none; opens the panel at the cover field.
function RailCover({ pid, onOpen }: { pid?: string; onOpen: () => void }) {
  const scope = useMediaScope();
  const item = useMediaItem(scope?.site ?? 0, pid);
  return (
    <button type="button" className={styles.railCover} aria-label={t("doc.rail.cover")} title={t("doc.rail.cover")} onClick={onOpen}>
      {scope && item.data ? <Thumb site={scope.site} item={item.data} /> : <ImageIcon size={16} aria-hidden="true" />}
    </button>
  );
}

// The collapsed panel: one icon per section, the cover, the checklist with a count of its problems (Split).
export function DocRail({ entryId, issues, seo, translations, cover, onOpen }: DocRailProps) {
  const n = issues?.length ?? 0;
  return (
    <aside className={styles.rail} aria-label={t("doc.rail")}>
      <IconButton label={t("doc.rail.document")} icon={<FileText size={16} />} onClick={() => onOpen("document")} />
      {cover && <RailCover pid={cover.pid} onOpen={() => onOpen("cover")} />}
      {seo && <IconButton label={t("doc.rail.seo")} icon={<Search size={16} />} onClick={() => onOpen("seo")} />}
      {translations && <IconButton label={t("doc.rail.translations")} icon={<Languages size={16} />} onClick={() => onOpen("translations")} />}
      {entryId !== undefined && <IconButton label={t("doc.history")} icon={<History size={16} />} onClick={() => onOpen("history")} />}
      {entryId !== undefined && issues && (
        <button
          type="button"
          className={styles.railCheck}
          aria-label={n > 0 ? problemsOf(n, "doc.checklist.badgeOne", "doc.checklist.badge") : t("doc.checklist")}
          title={t("doc.checklist")}
          onClick={() => onOpen("checklist")}
        >
          <TriangleAlert size={16} aria-hidden="true" />
          {n > 0 && (
            <span className={styles.badge} aria-hidden="true">
              {n}
            </span>
          )}
        </button>
      )}
    </aside>
  );
}
