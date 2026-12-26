import { Check, FilePlus, FileText, House } from "lucide-react";
import type { KeyboardEvent } from "react";
import { useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { ApiError } from "../api/errors";
import { t } from "../i18n/t";
import { NotFound } from "../shell/Placeholders";
import { useShell } from "../shell/context";
import { PhoneTitle, usePhoneFrame } from "../shell/phoneFrame";
import { Avatar, Button, EmptyState, InlineAlert, StatusPill, Table, useConfirm, useToast } from "../ui";
import type { MenuItem, TableColumn } from "../ui";
import { canPublishAll, canUnpublishAll, outcomeToast, publishAll, unpublishAll } from "./allLanguages";
import type { LangOutcome } from "./allLanguages";
import { headOf, isHome, rowAddress } from "./address";
import { AddTranslationDialog } from "./AddTranslationDialog";
import { readStored, writeStored } from "../shell/storage";
import { byline } from "./byline";
import { validZone } from "../forms/datetime";
import { useSelection } from "../media/useSelection";
import lib from "../media/library.module.css";
import { refreshTrash, restoreRows, useMovedToTrash } from "../trash/api";
import type { BulkAction, BulkItemOut, BulkOut } from "./bulk";
import { afterBulk, bulkToast, docOf, docOutcomes, nounOf, runBulk } from "./bulk";
import type { BulkContext, BulkRun } from "./BulkSheets";
import { BulkScheduleSheet, DetailsSheet, PublishSheet, TrashSheet, UnpublishSheet } from "./BulkSheets";
import bulkStyles from "./BulkSheets.module.css";
import { scheduleOf, timeErrorsOf } from "./schedule";
import { DeleteEntryDialog, existingLanguages, needsConfirm, trashesLive } from "./DeleteEntryDialog";
import { Dot, Legend, shapeOf, shapeWord } from "./coverage";
import { formatDateTime } from "./format";
import styles from "./EntryList.module.css";
import { usedOn } from "./canvas/GlobalCard";
import type { DocUse } from "./globals";
import { useGlobals } from "./globals";
import { InUseDialog, inUsePages } from "./UsedOn";
import { itemVars, labelText, pluralText } from "./labels";
import { listFieldsOf, useListFields } from "./listFields";
import { FilterBar, appliedWords } from "./list/FilterBar";
import { applyParams, pageOf, rowStatus } from "./list/listModel";
import { PAGE_SIZES, Pager } from "./list/Pager";
import { Cards, ViewToggle } from "./list/Cards";
import { paramsOf, sameParams } from "./list/listParams";
import { SaveView } from "./list/SaveView";
import { useViews } from "./list/views";
import { useListState } from "./list/useListState";
import type { Entry } from "./useEntry";
import { entryQuery, pillOf, useEntries, useEntryCalls } from "./useEntry";
import { mayCreate } from "./mayCreate";

// The shape of a media file id (pid) a card's cover may name.
const FILE_ID = /^[A-Za-z0-9_-]{1,64}$/;

// Screen of /c/:type: the entries of a collection with status, address and last change.
export function EntryList() {
  const { type } = useParams();
  const { manifest } = useShell();
  const collection = type ? manifest.collections[type] : undefined;
  if (!type || !collection) return <NotFound />;
  // Keyed by the type: what the list keeps (the filters) is not carried over to another collection.
  return <List key={type} type={type} />;
}

function List({ type }: { type: string }) {
  const { me, site, manifest, lang } = useShell();
  const phoneFrame = usePhoneFrame();
  const collection = manifest.collections[type]!;
  const { perms } = collection;
  const navigate = useNavigate();
  const toast = useToast();
  const { confirm, dialog } = useConfirm();
  const entries = useEntries(site.id, type, lang);
  const calls = useEntryCalls(site.id, type);
  // Global blocks: on how many pages each is used, and the pages of a refused trash.
  const isGlobal = collection.kind === "global";
  const globals = useGlobals(site.id, lang, isGlobal);
  const usesOf = new Map((globals.data ?? []).map((g) => [g.doc, g.uses]));
  const [inUse, setInUse] = useState<DocUse[] | null>(null);
  const moved = useMovedToTrash(site.id);
  const client = useQueryClient();
  const selection = useSelection();
  // The open bulk sheet with the rows it was opened on (single: from a row's menu), and the last run's Details.
  const [sheet, setSheet] = useState<{ kind: BulkAction; rows: Entry[]; single?: boolean } | null>(null);
  const [details, setDetails] = useState<{ title: string; items: (BulkItemOut & { name: string })[] } | null>(null);

  const all = entries.data ?? [];
  // The site's languages as the rows know them, in the site's order.
  const locales = [...new Set(all.flatMap((e) => (e.languages ?? []).map((l) => l.locale)))];
  const state = useListState(type, { locales, fields: listFieldsOf(collection).map((f) => f.name) });
  const { params } = state;
  const listed = useListFields(site.id, collection, lang, all, params.fields, (fields) => state.set({ fields }));
  // The rows that pass the search and the filters, in the list's order.
  // A type with its own author field (Posts: the blog's author) shows that as Author; others the account that made it.
  const ownAuthor = listed.names.includes("author") && listed.columns.some((c) => c.key === "field:author");
  const authorOf = (e: Entry) => (ownAuthor ? listed.firstName(e, "author") : (e.createdByName ?? ""));
  const shown = applyParams(all, params, { now: new Date(), authorOf, fieldMatch: listed.fieldMatch });
  // Pages of 25 / 50 / 100 rows, the size kept per browser.
  const [size, setSizeState] = useState(() => {
    const n = Number(readStored("openholm.list.size"));
    return (PAGE_SIZES as readonly number[]).includes(n) ? n : 25;
  });
  const setSize = (n: number) => {
    writeStored("openholm.list.size", String(n));
    setSizeState(n);
    state.setPage(1);
  };
  const paged = pageOf(shown, state.page, size);
  const pages = Math.max(1, Math.ceil(paged.total / size));
  const words = appliedWords(params, lang, listed.chips);
  // The saved view the list shows by name, and whether what is shown differs from it now.
  const views = useViews(site.id, type);
  const applied = views.data?.find((v) => v.id === state.view);
  const viewChanged = applied !== undefined && !sameParams(params, paramsOf(applied.params, { locales, fields: listed.names }));
  const clearFilters = () => state.set({ q: "", status: [], coverage: null, updated: null, fields: {} });

  const labelOf = (e: Entry) => e.title || t("list.untitled");
  // A document not in this language opens in the first language it has.
  const missing = (e: Entry) => e.status === "missing";
  const idOf = (e: Entry) => (missing(e) ? (e.languages?.find((l) => l.id !== "")?.id ?? "") : e.id);
  const multilingual = (entries.data ?? []).some((e) => (e.languages?.length ?? 0) > 1);

  // Selection: the rows shown in this language; a missing row has no box. Only a role with a bulk action (publish,
  // or delete) gets the column.
  const mayPick = perms.publish || perms.delete;
  // The header box works on this page; "Select all N" then takes every row that passes the filters.
  const everyRow = shown.filter((e) => !missing(e));
  const pickable = paged.rows.filter((e) => !missing(e));
  const order = pickable.map((e) => e.id);
  const picked = everyRow.filter((e) => selection.has(e.id));
  const n = picked.length;
  const pageOn = pickable.filter((e) => selection.has(e.id)).length;
  const allOn = pickable.length > 0 && pageOn === pickable.length;
  const some = pageOn > 0 && !allOn;
  const offerAll = allOn && everyRow.length > pickable.length && n < everyRow.length;
  const nouns = { one: itemVars(collection).item, many: pluralText(collection).toLowerCase() };
  const languageCount = Math.max(1, ...(entries.data ?? []).map((e) => e.languages?.length ?? 0));
  const ctxOf = (rows: Entry[]): BulkContext => ({
    site: site.id,
    type,
    rows,
    nouns,
    locale: lang,
    defaultLocale: manifest.site.defaultLocale,
    urlMode: manifest.site.urlMode,
    host: site.host,
    multilingual,
    titleOf: labelOf,
  });
  const docOfRow = (e: Entry) => docOf({ docId: e.docId, id: e.id });

  async function run<T>(action: () => Promise<T>, done: string | ((result: T) => void)) {
    try {
      const result = await action();
      if (typeof done === "string") toast.push({ message: done, tone: "success" });
      else done(result);
    } catch (err) {
      const pages = inUsePages(err);
      if (pages) {
        setInUse(pages);
      } else if (err instanceof ApiError && err.status === 409) {
        toast.push({ message: t("list.conflict", itemVars(collection)), tone: "error" });
        void entries.refetch();
      } else if (err instanceof ApiError && err.status === 403) {
        toast.push({ message: t("list.forbidden"), tone: "error" });
      } else {
        toast.push({ message: t("list.failed"), tone: "error" });
      }
    }
  }

  // Every language of a document in turn; one toast tells how each went, and the list is read again.
  async function runAll(go: (load: (id: string) => Promise<Entry>) => Promise<LangOutcome[]>, kind: "publish" | "unpublish") {
    // staleTime 0: each language's version is read fresh, never from the cache.
    const outcomes = await go((id) => client.fetchQuery({ ...entryQuery(site.id, type, id), staleTime: 0 }));
    toast.push(outcomeToast(outcomes, kind));
    void entries.refetch();
  }

  // A document in more than one language: the dialog asks which to delete.
  const [deleting, setDeleting] = useState<Entry | null>(null);

  // Moves the document (all: every language) to the trash; the toast undoes it.
  async function trashIt(e: Entry, all: boolean) {
    await run(
      () => calls.remove(e.id, e.version, all),
      (trashId) => moved({ type, trashId, title: labelOf(e), live: trashesLive(e, all) }),
    );
  }

  async function remove(e: Entry) {
    if (existingLanguages(e).length > 1) {
      setDeleting(e);
      return;
    }
    if (needsConfirm(e)) {
      const ok = await confirm({
        title: t("delete.title", { title: labelOf(e) }),
        message: t("delete.body"),
        confirmLabel: t("delete.confirm"),
        destructive: true,
      });
      if (!ok) return;
    }
    await trashIt(e, false);
  }

  // Runs a sheet's action on its rows. What was done leaves the selection, the rest stays; one toast counts the
  // documents, with Details when some were not done and Undo after a trash. A 422 about the schedule's times goes
  // back to the Schedule sheet; any other failure is told and the sheet stays open.
  const execute: BulkRun = async (action, rows, opts) => {
    let res: BulkOut;
    try {
      res = await runBulk(site.id, type, {
        action,
        languages: opts.languages,
        items: rows.map((r) => ({ id: r.id, version: r.version })),
        ...(opts.publishAt !== undefined ? { publishAt: opts.publishAt } : {}),
        ...(opts.unpublishAt !== undefined ? { unpublishAt: opts.unpublishAt } : {}),
      });
    } catch (err) {
      if (timeErrorsOf(err)) throw err;
      toast.push({ message: err instanceof ApiError && err.status === 403 ? t("list.forbidden") : t("list.failed"), tone: "error" });
      return;
    }
    setSheet(null);
    const outcomes = docOutcomes(res.items);
    const done = new Set(rows.filter((r) => outcomes.get(docOfRow(r)) === "done").map((r) => r.id));
    selection.set(selection.pids.filter((id) => !done.has(id)));

    const { message, tone } = bulkToast(action, res.items, nouns);
    const nameOf = (id: string) => {
      const row = rows.find((r) => r.id === id);
      return row ? labelOf(row) : t("list.untitled");
    };
    const left = res.items.filter((i) => outcomes.get(docOf(i)) !== "done" && i.outcome !== "done").map((i) => ({ ...i, name: i.title || nameOf(i.id) }));
    const more = left.length > 0 ? { label: t("bulk.details"), onClick: () => setDetails({ title: message, items: left }) } : undefined;
    if (action === "trash" && res.trashIds.length > 0) {
      const ids = res.trashIds;
      // Undo holds longer (--openholm-dur-toast-hold-undo) and restores every document the call moved.
      const id = toast.push({
        message,
        tone,
        ...(tone === "success" ? { timeout: 8000 } : {}),
        action: {
          label: t("trash.undo"),
          onClick: () => {
            toast.dismiss(id);
            void undoTrash(ids);
          },
        },
        ...(more ? { action2: more } : {}),
      });
    } else {
      toast.push({ message, tone, ...(more ? { action: more } : {}) });
    }
    void afterBulk(client, site.id, action);
  };

  // Brings back what a bulk trash moved, as drafts.
  async function undoTrash(ids: string[]) {
    const results = await restoreRows(
      site.id,
      ids.map((trashId) => ({ type, trashId })),
    );
    const ok = results.filter((r) => r.ok).length;
    if (ok === ids.length) toast.push({ message: ok === 1 ? t("bulk.restoredOne") : t("trash.restored", { n: ok }), tone: "success" });
    else toast.push({ message: t("bulk.undoFailed"), tone: "error", action: { label: t("trash.open"), onClick: () => void navigate("/trash") } });
    await refreshTrash(client, site.id);
  }

  // Esc clears the selection; a dialog's or a menu's own Esc is not ours.
  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    if (e.key !== "Escape" || n === 0 || sheet !== null || e.defaultPrevented) return;
    selection.clear();
  }

  function sheetOf(s: { kind: BulkAction; rows: Entry[]; single?: boolean }) {
    const ctx = ctxOf(s.rows);
    const close = () => setSheet(null);
    const openEntry = (id: string) => void navigate(`/c/${type}/${id}`);
    switch (s.kind) {
      case "publish":
        return <PublishSheet ctx={ctx} onRun={execute} onClose={close} onOpen={openEntry} />;
      case "unpublish":
        return <UnpublishSheet ctx={ctx} onRun={execute} onClose={close} />;
      case "trash":
        return <TrashSheet ctx={ctx} onRun={execute} onClose={close} />;
      case "schedule":
        return (
          <BulkScheduleSheet
            ctx={ctx}
            onRun={execute}
            onClose={close}
            onOpen={openEntry}
            heading={s.single ? undefined : t("bulk.schedule.title", { n: s.rows.length, noun: nounOf(nouns, s.rows.length) })}
            zone={validZone(manifest.site.timeZone)}
            languageCount={languageCount}
            address={s.single && s.rows[0] ? `${site.host}${rowAddress(s.rows[0])}` : undefined}
          />
        );
    }
  }

  // The public address of a live row: its live slug where its address ends in the draft slug.
  const liveUrl = (e: Entry) => {
    const live = e.live?.slug ?? e.slug;
    const head = headOf(e.address ?? "", e.slug);
    const path = head !== null && !isHome(live) ? `${head}${live}` : (e.address ?? "");
    return `${window.location.protocol}//${site.host}${path}`;
  };

  // Duplicate only for a person who may write every language of the document.
  const editLocales = manifest.site.editLocales ?? [];
  const mayDuplicate = (e: Entry) =>
    perms.create && (editLocales.length === 0 || (e.languages ?? []).filter((l) => l.id !== "").every((l) => editLocales.includes(l.locale)));

  async function duplicate(e: Entry) {
    try {
      const copy = await calls.duplicate(e.id);
      const id = toast.push({
        message: t("list.duplicated", { title: copy.title || t("list.untitled") }),
        tone: "success",
        action: {
          label: t("list.open"),
          onClick: () => {
            toast.dismiss(id);
            void navigate(`/c/${type}/${copy.id}`);
          },
        },
      });
      void entries.refetch();
    } catch (err) {
      const reason = err instanceof ApiError && err.status === 422 ? (err.problem?.detail ?? "") : "";
      toast.push({ message: reason || (err instanceof ApiError && err.status === 403 ? t("list.forbidden") : t("list.failed")), tone: "error" });
    }
  }

  // The language a missing badge offers to add, with the row it is made from.
  const [adding, setAdding] = useState<{ row: Entry; locale: string } | null>(null);
  async function addTranslation(mode: "copy" | "empty") {
    if (!adding) return;
    const from = idOf(adding.row);
    try {
      const created = await calls.translate(from, adding.locale, mode);
      setAdding(null);
      void navigate(`/c/${type}/${created.id}`);
    } catch (err) {
      setAdding(null);
      const reason = err instanceof ApiError ? (err.problem?.errors?.[0]?.message ?? err.problem?.detail ?? "") : "";
      toast.push({ message: t("lang.add.failed", { locale: adding.locale, reason }), tone: "error" });
      void entries.refetch();
    }
  }

  function actions(e: Entry): MenuItem[] {
    const items: MenuItem[] = [{ id: "open", label: t("list.edit"), onSelect: () => void navigate(`/c/${type}/${idOf(e)}`) }];
    if (missing(e)) return items;
    if (e.live) items.push({ id: "live", label: t("list.openLive"), onSelect: () => void window.open(liveUrl(e), "_blank", "noopener") });
    if (mayDuplicate(e)) items.push({ id: "duplicate", label: t("list.duplicate"), onSelect: () => void duplicate(e) });
    if (perms.publish) {
      items.push(
        e.status === "published"
          ? { id: "unpublish", label: t("list.unpublish"), onSelect: () => void run(() => calls.unpublish(e.id, e.version), t("list.unpublished", { title: labelOf(e) })) }
          : { id: "publish", label: t("list.publish"), onSelect: () => void run(() => calls.publish(e.id, e.version), t("list.published", { title: labelOf(e) })) },
      );
    }
    if (perms.publish && canPublishAll(e)) {
      items.push({ id: "publish-all", label: t("list.publishAll"), onSelect: () => void runAll((load) => publishAll(e, load, calls.publish), "publish") });
    }
    if (perms.publish && canUnpublishAll(e)) {
      items.push({ id: "unpublish-all", label: t("list.unpublishAll"), onSelect: () => void runAll((load) => unpublishAll(e, load, calls.unpublish), "unpublish") });
    }
    if (perms.publish) {
      items.push({ id: "schedule", label: t("list.schedule"), onSelect: () => setSheet({ kind: "schedule", rows: [e], single: true }) });
      // Cancel schedule drops everything pending (the editor's Cancel schedule).
      const pending = scheduleOf(e);
      const acts = [...(pending?.publishAt ? ["publish" as const] : []), ...(pending?.unpublishAt ? ["unpublish" as const] : [])];
      if (acts.length > 0) {
        items.push({
          id: "cancel-schedule",
          label: t("list.cancelSchedule"),
          onSelect: () =>
            void run(async () => {
              for (const a of acts) await calls.unschedule(e.id, a);
            }, t("schedule.cancelled")),
        });
      }
    }
    // Deleting a live entry needs the publish permission too, and a fixed address (home) is never deleted.
    const mayDelete = perms.delete && (e.status !== "published" || perms.publish) && !collection.fixedSlugs.includes(e.slug);
    if (mayDelete) items.push({ id: "delete", label: t("list.moveToTrash"), danger: true, onSelect: () => void remove(e) });
    return items;
  }

  // A row's selection box; ⇧-click takes every row between the last one clicked and this one. A missing row has none.
  const pickBox = (e: Entry) =>
    !missing(e) && (
      <span className={bulkStyles.pick}>
        <input
          type="checkbox"
          className={lib.box}
          aria-label={t("bulk.select", { title: labelOf(e) })}
          checked={selection.has(e.id)}
          onChange={() => {}}
          onClick={(ev) => {
            if (ev.shiftKey) selection.range(e.id, order);
            else selection.toggle(e.id);
          }}
        />
      </span>
    );

  // One pill (List): Scheduled over Draft / Changed, Unpublished for a draft that was live.
  const statusCell = (e: Entry) => {
    const st = rowStatus(e);
    return <span className={styles.nowrap}>{st === "missing" ? <span className={styles.by}>{t("lang.missing")}</span> : <StatusPill status={st} size="sm" />}</span>;
  };

  // One badge per site language: it opens that language, or offers to add it.
  const langCell = (e: Entry) =>
    multilingual && (
      <span className={styles.langs}>
        {(e.languages ?? []).map((l) => {
          const label = t("lang.chip", { locale: l.locale, status: shapeWord(shapeOf(l)) });
          return (
            <button
              key={l.locale}
              type="button"
              aria-label={label}
              title={label}
              className={styles.lang}
              onClick={() => (l.id !== "" ? void navigate(`/c/${type}/${l.id}`) : setAdding({ row: e, locale: l.locale }))}
            >
              {l.locale}
              <Dot shape={shapeOf(l)} />
            </button>
          );
        })}
      </span>
    );

  // The cover image of a card: the type's "cover" media field (Pages, Projects); null for none.
  const props = typeof collection.fields === "object" && collection.fields !== null ? (collection.fields as { properties?: Record<string, { "x-openholm-widget"?: string }> }).properties : undefined;
  const coverField = props?.["cover"]?.["x-openholm-widget"] === "media";
  const coverOf = (e: Entry): string | null => {
    const v = coverField && typeof e.fields === "object" && e.fields !== null ? (e.fields as Record<string, unknown>)["cover"] : undefined;
    const id = typeof v === "object" && v !== null ? (v as { id?: unknown }).id : undefined;
    // Only a file id (media pids are hex): anything else in a document's fields never becomes a path of the admin.
    return typeof id === "string" && FILE_ID.test(id) ? id : null;
  };

  const columns: TableColumn<Entry>[] = [
    ...(mayPick
      ? [
          {
            key: "select",
            header: (
              <input
                type="checkbox"
                className={lib.box}
                aria-label={t("bulk.selectAll")}
                checked={allOn}
                disabled={pickable.length === 0}
                ref={(el: HTMLInputElement | null) => {
                  if (el) el.indeterminate = some;
                }}
                onChange={() => selection.set(allOn ? selection.pids.filter((id) => !order.includes(id)) : [...new Set([...selection.pids, ...order])])}
              />
            ),
            width: "40px",
            // ⇧-click takes every row between the last one clicked and this one.
            render: pickBox,
          },
        ]
      : []),
    {
      key: "title",
      header: t("list.col.title"),
      sort: "title",
      // The title, its address in mono and the terms of listFields on one line; the home page has a house.
      render: (e) => (
        <span className={styles.titleCell}>
          {isHome(e.slug) && <House size={14} role="img" aria-label={t("list.home")} className={styles.home} />}
          <Link to={`/c/${type}/${idOf(e)}`} className={styles.title} title={labelOf(e)}>
            {labelOf(e)}
          </Link>
          {!missing(e) && <span className={styles.address}>{rowAddress(e)}</span>}
          {listed.afterTitle(e)}
        </span>
      ),
    },
    {
      key: "status",
      header: t("list.col.status"),
      sort: "status",
      width: "120px",
      // One pill (List): Scheduled over Draft / Changed, Unpublished for a draft that was live.
      render: statusCell,
    },
    ...(multilingual
      ? [
          {
            key: "languages",
            header: t("list.col.languages"),
            width: "96px",
            // One badge per site language: it opens that language, or offers to add it.
            render: langCell,
          },
        ]
      : []),
    {
      key: "updated",
      header: t("list.col.updated"),
      sort: "updated",
      width: "140px",
      // Who changed it last is on hover ("by you", "by Alex via token Agent").
      render: (e) =>
        !missing(e) && (
          <span className={styles.updated} title={byline(e, me.id) || undefined}>
            {formatDateTime(e.updatedAt)}
          </span>
        ),
    },
    ...listed.columns.map((c) => (c.key === "field:author" ? { ...c, header: t("list.col.author"), sort: "author", width: "140px" } : { ...c, width: "120px" })),
    ...(isGlobal
      ? [{ key: "uses", header: t("list.col.usedOn"), width: "140px", render: (e: Entry) => !missing(e) && globals.data && <span className={styles.updated}>{usedOn(usesOf.get(e.docId) ?? 0)}</span> }]
      : []),
    ...(ownAuthor
      ? []
      : [
          {
            key: "author",
            header: t("list.col.author"),
            sort: "author",
            width: "140px",
            // The account that made the document (owner: A): initials and name.
            render: (e: Entry) =>
              !missing(e) &&
              e.createdByName && (
                <span className={styles.person}>
                  <span aria-hidden="true" className={styles.avatar}>
                    <Avatar name={e.createdByName} size="xs" />
                  </span>
                  <span className={styles.personName}>{e.createdByName}</span>
                </span>
              ),
          },
        ]),
  ];

  // Header clicks: none → ascending → descending → back to the default.
  const onSort = (key: string) => {
    const cur = params.sort;
    const next = cur?.key !== key ? { key, dir: "asc" as const } : cur.dir === "asc" ? { key, dir: "desc" as const } : null;
    state.set({ sort: next as typeof params.sort });
  };

  // short: beside the title of a phone, where the whole label has no room.
  const createButton = (short: boolean) =>
    mayCreate(collection, manifest.site) ? (
      <Button variant="primary" icon={<FilePlus size={16} />} aria-label={short ? labelText(collection, "new", "list.new") : undefined} onClick={() => void navigate(`/c/${type}/new`)}>
        {short ? t("editor.phone.new") : labelText(collection, "new", "list.new")}
      </Button>
    ) : undefined;
  const create = createButton(false);

  // The empty state carries its own "New …" button.
  const isEmpty = entries.data?.length === 0;
  const forbidden = entries.error instanceof ApiError && entries.error.status === 403;
  // No rows: the type is empty, or nothing passes the search and the filters ("No posts match …").
  const emptyNode =
    words.length > 0 ? (
      <EmptyState
        icon={<FileText size={24} />}
        title={t("list.filter.noMatch", { plural: pluralText(collection).toLowerCase(), what: words.join(" + ") })}
        action={
          <Button size="sm" onClick={clearFilters}>
            {t("list.filter.clear")}
          </Button>
        }
      />
    ) : (
      <EmptyState
        icon={<FileText size={24} />}
        title={labelText(collection, "empty", "list.empty.title")}
        description={create ? labelText(collection, "emptyBody", "list.empty.body") : t("list.empty.bodyReadOnly")}
        action={create}
      />
    );

  return (
    <div className={styles.page} onKeyDown={onKeyDown}>
      <header className={styles.header}>
        <h1 className={styles.heading}>
          <PhoneTitle>{pluralText(collection)}</PhoneTitle>
        </h1>
        {phoneFrame.language}
        {entries.data && <span className={styles.count}>{t("list.count", { n: shown.filter((e) => !missing(e)).length, locale: lang })}</span>}
        <span className={styles.grow} />
        {!isEmpty && !phoneFrame.phone && <ViewToggle mode={params.mode} onChange={state.setMode} />}
        {!isEmpty && createButton(phoneFrame.phone)}
      </header>
      {!isEmpty && (
        <div className={styles.filterRow}>
          <FilterBar
            params={params}
            set={state.set}
            rows={all}
            locales={locales}
            locale={lang}
            plural={pluralText(collection).toLowerCase()}
            chips={listed.chips}
            extra={<SaveView site={site.id} type={type} params={params} view={applied} changed={viewChanged} onSaved={(id) => state.setView(id)} />}
          />
        </div>
      )}
      {n > 0 && (
        <div role="toolbar" aria-label={t("bulk.label")} className={`${lib.bulk} ${styles.bulkRow}`}>
          <span className={`${lib.check} ${lib.checkOn} ${lib.checkBar}`} aria-hidden="true">
            <Check size={12} />
          </span>
          <b className={lib.bulkN}>{t("bulk.selected", { n })}</b>
          <span className={lib.sepv} aria-hidden="true" />
          {perms.publish && (
            <>
              <button type="button" className={lib.barButton} onClick={() => setSheet({ kind: "publish", rows: picked })}>
                {t("bulk.publishAct")}
              </button>
              <button type="button" className={lib.barButton} onClick={() => setSheet({ kind: "unpublish", rows: picked })}>
                {t("bulk.unpublishAct")}
              </button>
              <button type="button" className={lib.barButton} onClick={() => setSheet({ kind: "schedule", rows: picked })}>
                {t("bulk.scheduleAct")}
              </button>
            </>
          )}
          {perms.delete && (
            <button type="button" className={lib.barButton} onClick={() => setSheet({ kind: "trash", rows: picked })}>
              {t("bulk.trashAct")}
            </button>
          )}
          <span className={lib.grow} />
          <button type="button" className={`${lib.barButton} ${bulkStyles.muted}`} aria-keyshortcuts="Escape" onClick={selection.clear}>
            {t("bulk.clear")}
            <span className={bulkStyles.kbd} aria-hidden="true">
              Esc
            </span>
          </button>
        </div>
      )}
      {offerAll && (
        <p className={styles.allBanner}>
          {t("list.allOnPage", { n: pageOn })}{" "}
          <button type="button" className={styles.linkButton} onClick={() => selection.set(everyRow.map((e) => e.id))}>
            {t("list.selectAllIn", { n: everyRow.length, plural: pluralText(collection) })}
          </button>
        </p>
      )}
      {entries.isError ? (
        <div className={styles.alert}>
          <InlineAlert
            tone="error"
            action={
              forbidden ? undefined : (
                <Button size="sm" onClick={() => void entries.refetch()}>
                  {t("common.retry")}
                </Button>
              )
            }
          >
            {forbidden ? t("list.forbidden") : t("shell.loadFailed")}
          </InlineAlert>
        </div>
      ) : (
        params.mode === "cards" && !phoneFrame.phone && !entries.isPending ? (
          <div className={styles.cardsArea}>
            {paged.rows.length > 0 ? (
              <Cards
                label={pluralText(collection)}
                site={site.id}
                rows={paged.rows}
                hrefOf={(e) => `/c/${type}/${idOf(e)}`}
                titleOf={labelOf}
                coverOf={coverOf}
                status={statusCell}
                languages={langCell}
                pick={(e) => (mayPick ? pickBox(e) : null)}
                pickedClass={(e) => (!missing(e) && selection.has(e.id) ? lib.trOn : undefined)}
                actions={actions}
              />
            ) : (
              emptyNode
            )}
          </div>
        ) : (
          <Table
            label={pluralText(collection)}
            columns={columns}
            rows={paged.rows}
            sort={params.sort ?? { key: "updated", dir: "desc" }}
            onSort={onSort}
            getKey={(e) => e.docId || e.id}
            rowActions={phoneFrame.phone ? undefined : actions}
            phoneRow={(e) => ({ title: labelOf(e), status: statusCell(e), line: !missing(e) && formatDateTime(e.updatedAt), to: `/c/${type}/${idOf(e)}` })}
            rowLabel={labelOf}
            rowClass={(e) => (!missing(e) && selection.has(e.id) ? lib.trOn : undefined)}
            loading={entries.isPending}
            empty={emptyNode}
            flush
          />
        )
      )}
      {entries.data && !isEmpty && (
        <footer className={styles.footer}>
          <span className={styles.showing}>{t("list.showing", { from: paged.from, to: paged.to, total: paged.total })}</span>
          {paged.total > PAGE_SIZES[0] && <Pager page={paged.page} pages={pages} size={size} onPage={state.setPage} onSize={setSize} />}
          <span className={styles.grow} />
          {multilingual && !phoneFrame.phone && <Legend />}
        </footer>
      )}
      {adding && (
        <AddTranslationDialog
          locale={adding.locale}
          title={labelOf(adding.row)}
          source={{
            locale: missing(adding.row) ? (adding.row.languages?.find((l) => l.id !== "")?.locale ?? "") : adding.row.locale,
            version: !missing(adding.row) && adding.row.status === "published" ? adding.row.publishedVersion : 0,
          }}
          onClose={() => setAdding(null)}
          onCreate={addTranslation}
        />
      )}
      {dialog}
      {inUse && <InUseDialog pages={inUse} onClose={() => setInUse(null)} />}
      {sheet && sheetOf(sheet)}
      {details && <DetailsSheet title={details.title} items={details.items} onClose={() => setDetails(null)} />}
      {deleting && (
        <DeleteEntryDialog
          entry={deleting}
          title={labelOf(deleting)}
          onClose={() => setDeleting(null)}
          onDelete={async (all) => {
            const e = deleting;
            setDeleting(null);
            await trashIt(e, all);
          }}
        />
      )}
    </div>
  );
}
