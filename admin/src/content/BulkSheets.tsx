import { useQuery } from "@tanstack/react-query";
import { CircleCheck, CircleMinus, Globe, LogOut, Trash2, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { useRef, useState } from "react";
import { t } from "../i18n/t";
import { Button, InlineAlert, Modal, StatusPill } from "../ui";
import type { PublicationStatus } from "../ui";
import opt from "./AddTranslationDialog.module.css";
import { prefixOf } from "./address";
import type { UrlMode } from "./address";
import type { BulkAction, BulkItemOut, BulkNouns, BulkOut } from "./bulk";
import { andList, docOf, nounOf, runBulk } from "./bulk";
import { ScheduleSheet } from "./ScheduleSheet";
import type { ScheduleSubmit } from "./ScheduleSheet";
import { pillOf } from "./useEntry";
import type { Entry } from "./useEntry";
import styles from "./BulkSheets.module.css";

export type BulkLanguages = "this" | "all";

// What every sheet knows of the list: the rows picked (in the list's order) and how to name them.
export interface BulkContext {
  site: number;
  type: string;
  rows: Entry[];
  nouns: BulkNouns;
  // The list's language, and the site's default one (the address prefix).
  locale: string;
  defaultLocale: string;
  // How the site writes the language in addresses (manifest site.urlMode).
  urlMode?: UrlMode;
  // The site's primary host, for "leave site.test".
  host: string;
  // The site has more than one language: the sheets offer "<locale> only" / "All languages".
  multilingual: boolean;
  titleOf: (e: Entry) => string;
}

// The run a sheet asks for: the action on these rows. It resolves once the run is over (the list closes the sheet
// and tells the outcome); it throws only a 422 about the schedule's times, for the Schedule sheet's fields.
export type BulkRun = (
  action: BulkAction,
  rows: Entry[],
  opts: { languages: BulkLanguages; publishAt?: string | null; unpublishAt?: string | null },
) => Promise<void>;

interface SheetProps {
  ctx: BulkContext;
  onRun: BulkRun;
  onClose: () => void;
}

const rowDoc = (e: Entry) => docOf({ docId: e.docId, id: e.id });
const itemsOf = (rows: Entry[]) => rows.map((r) => ({ id: r.id, version: r.version }));
const unique = (xs: string[]) => [...new Set(xs)];
const pagesText = (n: number) => (n === 1 ? t("bulk.pageOne") : t("bulk.pages", { n }));

// What a run of action would do to the rows (check: true, nothing is written). Asked again whenever a sheet opens;
// while another languages choice is asked, the last answer stays shown (isPlaceholderData) and the primary waits.
function useCheck(ctx: BulkContext, action: BulkAction, languages: BulkLanguages, enabled = true) {
  return useQuery({
    queryKey: ["bulk-check", ctx.site, ctx.type, action, languages, ctx.rows.map((r) => `${r.id}@${r.version}`)],
    queryFn: () => runBulk(ctx.site, ctx.type, { action, languages, check: true, items: itemsOf(ctx.rows) }),
    enabled,
    placeholderData: (prev: BulkOut | undefined) => prev,
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });
}

// The rows whose document the check found something to do for.
function readyRows(ctx: BulkContext, items: BulkItemOut[]): Entry[] {
  const docs = new Set(items.filter((i) => i.outcome === "ready").map(docOf));
  return ctx.rows.filter((r) => docs.has(rowDoc(r)));
}

// The sheet while the check runs, or after it failed (with Try again).
function Checking({ title, check, onClose }: { title: string; check: { isError: boolean; refetch: () => unknown }; onClose: () => void }) {
  return (
    <Modal
      open
      title={title}
      onClose={onClose}
      footer={
        <Button variant="ghost" onClick={onClose}>
          {t("ui.cancel")}
        </Button>
      }
    >
      {check.isError ? (
        <InlineAlert
          tone="error"
          action={
            <Button size="sm" onClick={() => void check.refetch()}>
              {t("common.retry")}
            </Button>
          }
        >
          {t("bulk.checkFailed")}
        </InlineAlert>
      ) : (
        <p role="status" className={styles.status}>
          {t("bulk.checking")}
        </p>
      )}
    </Modal>
  );
}

// "<locale> only" / "All languages …" (a radio card with a count and a line under it).
function LanguagesChoice({ value, onChange, options }: { value: BulkLanguages; onChange: (v: BulkLanguages) => void; options: { value: BulkLanguages; head: ReactNode; help?: string }[] }) {
  return (
    <div role="radiogroup" aria-label={t("bulk.lang.label")} className={opt.opts}>
      {options.map((o) => (
        <button key={o.value} type="button" role="radio" aria-checked={value === o.value} className={`${opt.opt} ${value === o.value ? opt.on : ""}`} onClick={() => onChange(o.value)}>
          <span aria-hidden="true" className={`${opt.radio} ${value === o.value ? opt.radioOn : ""}`} />
          <span className={opt.optText}>
            <span className={opt.optHead}>{o.head}</span>
            {o.help && <span className={opt.od}>{o.help}</span>}
          </span>
        </button>
      ))}
    </div>
  );
}

// The primary of a sheet: busy while the run goes, the sheet closes when it is over.
function useRunning() {
  const [busy, setBusy] = useState<string | null>(null);
  async function go(which: string, run: () => Promise<void>) {
    setBusy(which);
    try {
      await run();
    } finally {
      setBusy(null);
    }
  }
  return { busy, go };
}

// The first issues of a document that would not go out ("No price · Description is empty"), else why not.
// A problem in a block names the block first ("Gallery (block 4): Images: add at least one"), as the editor does.
const issueLine = (i: { message: string; where?: string }) => (i.where ? `${i.where}: ${i.message}` : i.message);
const problemText = (it: BulkItemOut) => (it.issues.length > 0 ? it.issues.slice(0, 2).map(issueLine).join(" · ") : it.reason);

// Publish N in <locale>: which are ready and what goes live, which have problems (Open), the languages choice on a
// multilingual site; only the ready ones are sent.
export function PublishSheet({ ctx, onRun, onClose, onOpen }: SheetProps & { onOpen: (id: string) => void }) {
  const [languages, setLanguages] = useState<BulkLanguages>("this");
  const check = useCheck(ctx, "publish", languages);
  const { busy, go } = useRunning();
  const n = ctx.rows.length;
  const title = t(languages === "this" ? "bulk.publish.title" : "bulk.publish.titleAll", { n, noun: nounOf(ctx.nouns, n), locale: ctx.locale });
  if (!check.data) return <Checking title={title} check={check} onClose={onClose} />;

  const items = check.data.items;
  const ready = items.filter((i) => i.outcome === "ready");
  const problems = items.filter((i) => i.outcome === "failed");
  const skipped = items.filter((i) => i.outcome === "skipped");
  const going = readyRows(ctx, items);
  const fresh = ready.filter((i) => !i.live).length;
  const updated = ready.length - fresh;
  const address = `${ctx.host}${languages === "this" ? prefixOf(ctx.locale, ctx.defaultLocale, ctx.urlMode) : ""}`;
  // "1 new product page": the noun is left out when it is the page itself.
  const item = ctx.nouns.one === t("bulk.page") ? "" : `${ctx.nouns.one} `;
  const pages = (k: number) => (k === 1 ? t("bulk.page") : t("bulk.pagesWord"));
  const goesLine =
    fresh > 0 && updated > 0
      ? t(updated === 1 ? "bulk.publish.newUpdatedOne" : "bulk.publish.newUpdated", { new: fresh, updated, item, pages: pages(fresh) })
      : fresh > 0
        ? t("bulk.publish.newOnly", { new: fresh, item, pages: pages(fresh) })
        : t("bulk.publish.updatedOnly", { updated, item, pages: pages(updated) });
  const where = (it: BulkItemOut) => (languages === "all" ? <span className={styles.mono}> · {it.locale}</span> : null);

  return (
    <Modal
      open
      title={title}
      onClose={onClose}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {t("ui.cancel")}
          </Button>
          <Button
            variant="primary"
            loading={busy !== null}
            disabled={going.length === 0 || check.isPlaceholderData}
            onClick={() => void go("publish", () => onRun("publish", going, { languages }))}
          >
            {t("bulk.publish.confirm", { n: going.length, noun: nounOf(ctx.nouns, going.length) })}
          </Button>
        </>
      }
    >
      <div className={styles.sems}>
        <span className={`${styles.sem} ${styles.ok}`}>
          <CircleCheck size={14} aria-hidden="true" />
          {t("bulk.ready", { n: ready.length })}
        </span>
        {problems.length > 0 && (
          <span className={`${styles.sem} ${styles.warn}`}>
            <TriangleAlert size={14} aria-hidden="true" />
            {t(problems.length === 1 ? "bulk.problemsOne" : "bulk.problems", { n: problems.length })}
          </span>
        )}
      </div>
      {ctx.multilingual && (
        <LanguagesChoice
          value={languages}
          onChange={setLanguages}
          options={[
            { value: "this", head: <b>{t("bulk.lang.this", { locale: ctx.locale })}</b> },
            { value: "all", head: <b>{t("bulk.lang.all")}</b> },
          ]}
        />
      )}
      <ul className={styles.list} aria-label={t("bulk.documents")}>
        {problems.map((it) => (
          <li key={it.id} className={`${styles.row} ${styles.tall}`}>
            <span className={`${styles.icon} ${styles.iconWarn}`}>
              <TriangleAlert size={16} aria-hidden="true" />
            </span>
            <span className={styles.name}>
              <b>{it.title || t("list.untitled")}</b>
              {where(it)}
              <span className={styles.issues}>{problemText(it)}</span>
            </span>
            <Button size="sm" onClick={() => onOpen(it.id)}>
              {t("list.open")}
            </Button>
          </li>
        ))}
        {ready.map((it) => (
          <li key={it.id} className={styles.row}>
            <span className={`${styles.icon} ${styles.iconOk}`}>
              <CircleCheck size={16} aria-hidden="true" />
            </span>
            <span className={styles.name}>
              {it.title || t("list.untitled")}
              {where(it)}
            </span>
            <span className={styles.note}>{t(it.live ? "bulk.publish.changes" : "bulk.publish.draft")}</span>
          </li>
        ))}
        {skipped.map((it) => (
          <li key={it.id} className={styles.row}>
            <span className={`${styles.icon} ${styles.iconMuted}`}>
              <CircleMinus size={16} aria-hidden="true" />
            </span>
            <span className={styles.name}>
              {it.title || t("list.untitled")}
              {where(it)}
            </span>
            <span className={styles.note}>{it.reason}</span>
          </li>
        ))}
      </ul>
      {ready.length > 0 && (
        <div className={styles.out}>
          <span className={styles.outLine}>{t("bulk.goesOutReady", { n: ready.length })}</span>
          <div className={styles.outItem}>
            <Globe size={16} aria-hidden="true" />
            <span>
              {goesLine} <span className={styles.mono}>{address}</span>
            </span>
          </div>
          {problems.length > 0 && (
            <div className={styles.outItem}>
              <TriangleAlert size={16} aria-hidden="true" />
              <span>{t(problems.length === 1 ? "bulk.publish.stayOne" : "bulk.publish.stay", { n: problems.length })}</span>
            </div>
          )}
        </div>
      )}
    </Modal>
  );
}

// Unpublish N?: the rows with the languages they are live in, "<locale> only" or "All languages they're live in"
// with the pages each takes off, and what leaves the website.
export function UnpublishSheet({ ctx, onRun, onClose }: SheetProps) {
  const [languages, setLanguages] = useState<BulkLanguages>("this");
  const one = useCheck(ctx, "unpublish", "this");
  // Every language they are live in: the second choice's count, and the languages that stay live with the first.
  const every = useCheck(ctx, "unpublish", "all", ctx.multilingual);
  const { busy, go } = useRunning();
  const n = ctx.rows.length;
  const title = t("bulk.unpublish.title", { n, noun: nounOf(ctx.nouns, n) });
  const cur = languages === "this" ? one : every;
  if (!one.data || (ctx.multilingual && !every.data)) return <Checking title={title} check={one.isError ? one : every} onClose={onClose} />;

  const items = cur.data?.items ?? [];
  const going = readyRows(ctx, items);
  const ready = items.filter((i) => i.outcome === "ready");
  const thisPages = one.data.items.filter((i) => i.outcome === "ready").length;
  const allLive = (every.data?.items ?? one.data.items).filter((i) => i.outcome === "ready");
  const others = unique(allLive.filter((i) => i.locale !== ctx.locale).map((i) => i.locale));
  const liveIn = (e: Entry) =>
    allLive
      .filter((i) => docOf(i) === rowDoc(e))
      .map((i) => i.locale)
      .join(" · ");
  // Why a row has nothing to unpublish in the choice made ("not live", "changed meanwhile").
  const why = (e: Entry) => (going.includes(e) ? undefined : items.find((i) => docOf(i) === rowDoc(e)));
  const address = `${ctx.host}${languages === "this" ? prefixOf(ctx.locale, ctx.defaultLocale, ctx.urlMode) : ""}`;
  const leave = t(going.length === 1 ? "bulk.unpublish.leaveOne" : "bulk.unpublish.leave", { n: going.length, noun: nounOf(ctx.nouns, going.length) });

  return (
    <Modal
      open
      title={title}
      onClose={onClose}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {t("ui.cancel")}
          </Button>
          <Button variant="primary" loading={busy !== null} disabled={going.length === 0} onClick={() => void go("unpublish", () => onRun("unpublish", going, { languages }))}>
            {languages === "this" ? t("bulk.unpublish.confirm", { pages: pagesText(ready.length), locale: ctx.locale }) : t("bulk.unpublish.confirmAll", { pages: pagesText(ready.length) })}
          </Button>
        </>
      }
    >
      <p className={styles.md}>{t("bulk.unpublish.body")}</p>
      <ul className={styles.list} aria-label={t("bulk.documents")}>
        {ctx.rows.map((e) => {
          const no = why(e);
          return (
            <li key={e.id} className={styles.row}>
              <span className={`${styles.icon} ${styles.iconMuted}`}>
                <LogOut size={16} aria-hidden="true" />
              </span>
              <span className={styles.name}>{ctx.titleOf(e)}</span>
              {no ? <span className={`${styles.note} ${no.outcome === "failed" ? styles.noteWarn : ""}`}>{no.reason}</span> : <span className={`${styles.note} ${styles.mono}`}>{liveIn(e)}</span>}
            </li>
          );
        })}
      </ul>
      {ctx.multilingual && (
        <LanguagesChoice
          value={languages}
          onChange={setLanguages}
          options={[
            {
              value: "this",
              head: (
                <span>
                  <b>{t("bulk.lang.this", { locale: ctx.locale })}</b> · {pagesText(thisPages)}
                </span>
              ),
              help: others.length > 0 ? t("bulk.unpublish.othersHelp", { locales: andList(others) }) : undefined,
            },
            {
              value: "all",
              head: (
                <span>
                  <b>{t("bulk.unpublish.all")}</b> · {pagesText(allLive.length)}
                </span>
              ),
              help: andList(unique(allLive.map((i) => i.locale))),
            },
          ]}
        />
      )}
      {going.length > 0 && (
        <div className={styles.out}>
          <span className={styles.outLine}>{t("bulk.goesOut")}</span>
          <div className={styles.outItem}>
            <LogOut size={16} aria-hidden="true" />
            <span>
              {leave} <span className={styles.mono}>{address}</span> {t("bulk.unpublish.pagesLeave", { pages: pagesText(ready.length) })}
              {languages === "this" && others.length > 0 && t("bulk.unpublish.othersStay")}
            </span>
          </div>
        </div>
      )}
    </Modal>
  );
}

// Move N to the trash?: the live ones by name with the languages that leave, the drafts in one row, what leaves the
// website, and "Move only the drafts" when both are there. Trash moves whole documents.
export function TrashSheet({ ctx, onRun, onClose }: SheetProps) {
  const check = useCheck(ctx, "trash", "this");
  const { busy, go } = useRunning();
  const cancel = useRef<HTMLButtonElement>(null);
  const n = ctx.rows.length;
  const title = t("bulk.trash.title", { n, noun: nounOf(ctx.nouns, n) });
  if (!check.data) return <Checking title={title} check={check} onClose={onClose} />;

  const items = check.data.items;
  const byDoc = new Map<string, BulkItemOut[]>();
  for (const it of items) byDoc.set(docOf(it), [...(byDoc.get(docOf(it)) ?? []), it]);
  const going = readyRows(ctx, items);
  const isLive = (e: Entry) => (byDoc.get(rowDoc(e)) ?? []).some((i) => i.live);
  const live = going.filter(isLive);
  const drafts = going.filter((e) => !isLive(e));
  const refused = ctx.rows.filter((e) => !going.includes(e));
  const livePages = live.reduce((k, e) => k + (byDoc.get(rowDoc(e)) ?? []).filter((i) => i.live).length, 0);
  // A live row is Published or Changed; one that is a draft in this language is live in another.
  const pill = (e: Entry): PublicationStatus => (e.status === "published" ? pillOf(e) : "published");

  let lead: ReactNode = null;
  if (live.length > 0 && drafts.length > 0) {
    lead = (
      <>
        <b>{t(live.length === 1 ? "bulk.trash.someLiveOne" : "bulk.trash.someLive", { n: live.length, total: going.length, host: ctx.host })}</b>{" "}
        {t(drafts.length === 1 ? "bulk.trash.otherDraftsOne" : "bulk.trash.otherDrafts", { n: drafts.length })}
      </>
    );
  } else if (live.length > 0) {
    lead = <b>{t(live.length === 1 ? "bulk.trash.allLiveOne" : "bulk.trash.allLive", { n: live.length, host: ctx.host })}</b>;
  } else if (drafts.length > 0) {
    lead = t(drafts.length === 1 ? "bulk.trash.allDraftsOne" : "bulk.trash.allDrafts");
  }

  return (
    <Modal
      open
      title={title}
      onClose={onClose}
      initialFocus={cancel}
      footer={
        <>
          <Button ref={cancel} variant="ghost" onClick={onClose}>
            {t("ui.cancel")}
          </Button>
          {live.length > 0 && drafts.length > 0 && (
            <Button loading={busy === "drafts"} disabled={busy !== null} onClick={() => void go("drafts", () => onRun("trash", drafts, { languages: "all" }))}>
              {t(drafts.length === 1 ? "bulk.trash.onlyDraftsOne" : "bulk.trash.onlyDrafts", { n: drafts.length })}
            </Button>
          )}
          <Button variant="danger" loading={busy === "all"} disabled={going.length === 0 || busy !== null} onClick={() => void go("all", () => onRun("trash", going, { languages: "all" }))}>
            {t("bulk.trash.confirm", { n: going.length })}
          </Button>
        </>
      }
    >
      {lead && <p className={styles.md}>{lead}</p>}
      <ul className={styles.list} aria-label={t("bulk.documents")}>
        {live.map((e) => (
          <li key={e.id} className={styles.row}>
            <StatusPill status={pill(e)} size="sm" />
            <span className={styles.name}>{ctx.titleOf(e)}</span>
            <span className={`${styles.note} ${styles.mono}`}>{(byDoc.get(rowDoc(e)) ?? []).map((i) => i.locale).join(" · ")}</span>
          </li>
        ))}
        {drafts.length > 0 && (
          <li className={styles.row}>
            <StatusPill status="draft" size="sm" />
            <span className={styles.name}>{drafts.length === 1 ? t("bulk.trash.draftOne") : t("bulk.trash.drafts", { n: drafts.length })}</span>
            <span className={styles.note}>{t("bulk.trash.notOnSite")}</span>
          </li>
        )}
        {refused.map((e) => {
          const it = (byDoc.get(rowDoc(e)) ?? [])[0];
          return (
            <li key={e.id} className={styles.row}>
              <span className={`${styles.icon} ${styles.iconWarn}`}>
                <TriangleAlert size={16} aria-hidden="true" />
              </span>
              <span className={styles.name}>{ctx.titleOf(e)}</span>
              <span className={`${styles.note} ${styles.noteWarn}`}>{it?.reason ?? ""}</span>
            </li>
          );
        })}
      </ul>
      {live.length > 0 && (
        <div className={styles.out}>
          <span className={styles.outLine}>{t("bulk.goesOut")}</span>
          <div className={styles.outItem}>
            <Trash2 size={16} aria-hidden="true" />
            <span>
              {t(livePages === 1 ? "bulk.trash.pageLeaves" : "bulk.trash.pagesLeave", { n: livePages })} <span className={styles.mono}>{ctx.host}</span>{" "}
              {t("bulk.trash.inAll", { n: live.length, noun: nounOf(ctx.nouns, live.length) })}
            </span>
          </div>
        </div>
      )}
      <p className={styles.after}>{t("bulk.trash.restore")}</p>
    </Modal>
  );
}

// Schedule N (the editor's Schedule sheet in list form): the problems and the ready count come from a publish check;
// the times and the languages go to the bulk call. heading is left out for one row (Schedule “<title>”).
export function BulkScheduleSheet({
  ctx,
  onRun,
  onClose,
  onOpen,
  heading,
  zone,
  languageCount,
  address,
}: SheetProps & { onOpen: (id: string) => void; heading?: string; zone: string; languageCount: number; address?: string }) {
  const check = useCheck(ctx, "publish", "this");
  const single = ctx.rows.length === 1 ? ctx.rows[0] : undefined;
  const title = single ? ctx.titleOf(single) : "";
  if (!check.data) return <Checking title={heading ?? t("schedule.title", { title })} check={check} onClose={onClose} />;

  const items = check.data.items;
  const problems = items
    .filter((i) => i.outcome === "failed")
    .map((i) => ({ id: i.id, title: i.title || t("list.untitled"), issues: i.issues.length > 0 ? i.issues.map((x) => ({ ...x, message: issueLine(x) })) : [{ pointer: "", message: i.reason }] }));
  const ready = readyRows(ctx, items).length;
  // Nothing new anywhere (every one is live as it is): only the unpublish time is offered.
  const showPublish = !items.every((i) => i.outcome === "skipped");
  const submit = (req: ScheduleSubmit) =>
    onRun("schedule", ctx.rows, {
      languages: req.languages,
      ...("publishAt" in req ? { publishAt: req.publishAt } : {}),
      ...("unpublishAt" in req ? { unpublishAt: req.unpublishAt } : {}),
    });

  return (
    <ScheduleSheet
      title={title}
      heading={heading}
      problems={problems}
      ready={ready}
      showPublish={showPublish}
      languagesChoice={ctx.multilingual}
      locale={ctx.locale}
      languageCount={languageCount}
      zone={zone}
      address={address}
      current={single?.schedule ?? undefined}
      onSubmit={submit}
      onClose={onClose}
      onFix={(id) => onOpen(id)}
    />
  );
}

// What a run left undone (the result toast's Details): each document and why, as the server said it.
export function DetailsSheet({ title, items, onClose }: { title: string; items: (BulkItemOut & { name: string })[]; onClose: () => void }) {
  const perDoc = new Map<string, number>();
  for (const it of items) perDoc.set(docOf(it), (perDoc.get(docOf(it)) ?? 0) + 1);
  return (
    <Modal open title={title} onClose={onClose}>
      <ul className={styles.list} aria-label={t("bulk.notDone")}>
        {items.map((it) => (
          <li key={`${it.id}-${it.locale}`} className={styles.row}>
            <span className={`${styles.icon} ${it.outcome === "failed" ? styles.iconWarn : styles.iconMuted}`}>
              {it.outcome === "failed" ? <TriangleAlert size={16} aria-hidden="true" /> : <CircleMinus size={16} aria-hidden="true" />}
            </span>
            <span className={styles.name}>
              {it.name}
              {(perDoc.get(docOf(it)) ?? 0) > 1 && <span className={styles.mono}> · {it.locale}</span>}
            </span>
            <span className={`${styles.note} ${it.outcome === "failed" ? styles.noteWarn : ""}`}>{it.reason}</span>
          </li>
        ))}
      </ul>
    </Modal>
  );
}
