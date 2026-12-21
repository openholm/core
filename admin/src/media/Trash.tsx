import { useQueryClient } from "@tanstack/react-query";
import { Check, ChevronLeft, RotateCcw, Trash2, TriangleAlert, X } from "lucide-react";
import type { KeyboardEvent } from "react";
import { useEffect, useRef, useState } from "react";
import { Link, Navigate } from "react-router";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, EmptyState, IconButton, InlineAlert, useConfirm, useToast } from "../ui";
import type { MediaItem } from "./api";
import { formatSize } from "./api";
import type { BulkResult } from "./libraryApi";
import { bulk, refreshLibrary, useTrashPages } from "./libraryApi";
import { formatName } from "./libraryFormat";
import { LoadFailed, LoadingFiles } from "./LibraryStates";
import { Thumb } from "./MediaTile";
import { MoreOnScroll } from "./MoreOnScroll";
import { useSelection } from "./useSelection";
import styles from "./library.module.css";

// The refusals the screen names; any other code reads as a failure.
const WHY = new Set(["not_found", "not_trashed", "changed", "lost", "storage_unavailable", "failed"]);
const whyText = (code: string | undefined) => t(`media.trash.why.${code && WHY.has(code) ? code : "failed"}`);

// What the last action left undone, file by file; the names are kept, the files may be gone from the list.
interface Report {
  action: "restore" | "purge";
  asked: number;
  refused: { pid: string; name: string; code?: string }[];
}

// How many of the files a confirm names.
const NAMED = 8;

// The trash of the media library (files only): what was deleted, until the daily purge 30 days later. Restore
// brings a file back; Delete forever and Empty the trash ask first. For media.manage.
export function Trash() {
  const { site, manifest } = useShell();
  const canManage = manifest.permissions.includes("media.manage");
  const client = useQueryClient();
  const toast = useToast();
  const { confirm, dialog } = useConfirm();
  const pages = useTrashPages(site.id, canManage);
  const items = pages.items;
  const selection = useSelection();
  const [busy, setBusy] = useState(false);
  const [report, setReport] = useState<Report | null>(null);
  const body = useRef<HTMLDivElement>(null);

  // Another site: the selection and the last outcome were of the other one.
  const clearSelection = selection.clear;
  useEffect(() => {
    clearSelection();
    setReport(null);
  }, [site.id, clearSelection]);

  if (!canManage) return <Navigate to="/media" replace />;

  const complete = pages.isSuccess && !pages.hasNextPage;
  const order = items.map((i) => i.pid);
  const all = items.length > 0 && items.every((i) => selection.has(i.pid));
  const some = !all && items.some((i) => selection.has(i.pid));
  const n = selection.pids.length;

  // Every file of the trash, the pages not yet shown too; undefined when a page failed (the list's error says so).
  async function loadAll(): Promise<MediaItem[] | undefined> {
    let list = items;
    let more = pages.hasNextPage;
    while (more) {
      const r = await pages.fetchNextPage();
      if (r.isError) {
        toast.push({ message: t("media.lib.error.title"), tone: "error" });
        return undefined;
      }
      list = r.data?.pages.flatMap((p) => p.items) ?? list;
      more = r.hasNextPage;
    }
    return list;
  }

  // Runs the action over files; what was done leaves the list, what was refused stays selected and is named.
  async function run(action: Report["action"], files: MediaItem[]) {
    setBusy(true);
    try {
      const results = await bulk(site.id, action, files.map((f) => f.pid));
      const refused = results.filter((r: BulkResult) => !r.ok);
      const names = new Map(files.map((f) => [f.pid, f.name]));
      setReport(refused.length > 0 ? { action, asked: files.length, refused: refused.map((r) => ({ pid: r.pid, name: names.get(r.pid) ?? r.pid, code: r.code })) } : null);
      const failed = new Set(refused.map((r) => r.pid));
      const asked = new Set(files.map((f) => f.pid));
      selection.set(selection.pids.filter((pid) => !asked.has(pid) || failed.has(pid)));
      const done = files.filter((f) => !failed.has(f.pid));
      if (done.length > 0) {
        const key = `media.trash.${action === "restore" ? "restored" : "purged"}`;
        toast.push({ message: done.length === 1 ? t(`${key}One`, { name: done[0]!.name }) : t(key, { n: done.length }), tone: "success" });
      }
      await refreshLibrary(client, site.id);
      body.current?.querySelector<HTMLElement>("[role=table] input")?.focus();
    } finally {
      setBusy(false);
    }
  }

  // The names a confirm shows, and "and 5 more".
  function nameList(files: MediaItem[]) {
    return (
      <ul className={styles.confirmList}>
        {files.slice(0, NAMED).map((f) => (
          <li key={f.pid}>{f.name}</li>
        ))}
        {files.length > NAMED && <li>{t("media.trash.confirm.more", { n: files.length - NAMED })}</li>}
      </ul>
    );
  }

  async function purge(files: MediaItem[]) {
    if (files.length === 0) return;
    const ok = await confirm({
      title: files.length === 1 ? t("media.trash.confirm.titleOne", { name: files[0]!.name }) : t("media.trash.confirm.title", { n: files.length }),
      message: (
        <>
          <p>{t("media.trash.confirm.body")}</p>
          {files.length > 1 && nameList(files)}
          <p>{t("media.trash.confirm.website")}</p>
        </>
      ),
      confirmLabel: t("media.trash.confirm.label", { n: files.length }),
      destructive: true,
    });
    if (ok) await run("purge", files);
  }

  async function empty() {
    setBusy(true);
    const files = await loadAll().finally(() => setBusy(false));
    if (!files || files.length === 0) return;
    const ok = await confirm({
      title: t("media.trash.empty.confirmTitle"),
      message: (
        <>
          <p>{files.length === 1 ? t("media.trash.empty.confirmBodyOne") : t("media.trash.empty.confirmBody", { n: files.length })}</p>
          <p>{t("media.trash.confirm.website")}</p>
        </>
      ),
      confirmLabel: t("media.trash.confirm.label", { n: files.length }),
      destructive: true,
    });
    // Only the files that were counted: one trashed meanwhile stays.
    if (ok) await run("purge", files);
  }

  const picked = items.filter((i) => selection.has(i.pid));

  // ⌘⌫ or Delete asks about the selected files, not while typing.
  function onKeyDown(e: KeyboardEvent) {
    if (busy || picked.length === 0) return;
    if (e.key === "Delete" || (e.key === "Backspace" && (e.metaKey || e.ctrlKey))) {
      e.preventDefault();
      void purge(picked);
    }
  }

  let content;
  if (items.length === 0 && pages.isError && !pages.isFetching) {
    content = <LoadFailed error={pages.error} onRetry={() => void pages.refetch()} />;
  } else if (items.length === 0 && (pages.isPending || pages.isFetching)) {
    content = <LoadingFiles />;
  } else if (items.length === 0) {
    content = <EmptyState icon={<Trash2 size={24} />} title={t("media.trash.empty.title")} description={t("media.trash.empty.body")} />;
  } else {
    content = (
      <>
        <InlineAlert tone="info">{t("media.trash.retention")}</InlineAlert>
        <div role="table" aria-label={t("media.trash.files")} className={`${styles.table} ${styles.tableTrash}`} onKeyDown={onKeyDown}>
          <div role="row" className={`${styles.tr} ${styles.th}`}>
            <span role="columnheader">
              <input
                type="checkbox"
                className={styles.box}
                aria-label={t("media.lib.selectShown")}
                checked={all}
                ref={(el) => {
                  if (el) el.indeterminate = some;
                }}
                onChange={() => selection.set(all ? [] : order)}
              />
            </span>
            <span role="columnheader" />
            <span role="columnheader">{t("media.lib.col.name")}</span>
            <span role="columnheader">{t("media.trash.col.moved")}</span>
            <span role="columnheader">{t("media.trash.col.forever")}</span>
            <span role="columnheader" />
          </div>
          {items.map((it, i) => (
            <div role="row" key={it.pid} className={`${styles.tr} ${selection.has(it.pid) ? styles.trOn : ""}`}>
              <span role="cell">
                <input
                  type="checkbox"
                  className={styles.box}
                  aria-label={t("media.lib.select", { name: it.name })}
                  checked={selection.has(it.pid)}
                  onChange={() => {}}
                  onClick={(e) => {
                    if (e.shiftKey) selection.range(it.pid, order);
                    else selection.toggle(it.pid);
                  }}
                />
              </span>
              <span role="cell" className={styles.rowThumb}>
                <Thumb site={site.id} item={it} />
              </span>
              <span role="cell" className={styles.trashName}>
                <span title={it.name}>{it.name}</span>
                <span className={styles.c3}>{`${formatName(it)} · ${formatSize(it.size)}`}</span>
              </span>
              <span role="cell" className={`${styles.c2} ${styles.date}`}>
                {it.trashedAt ? formatDateTime(it.trashedAt) : ""}
              </span>
              <span role="cell" className={`${styles.c2} ${styles.date}`}>
                {it.purgeAt ? formatDateTime(it.purgeAt) : ""}
                {complete && items.length > 1 && i === items.length - 1 && <span className={styles.unused}>{t("media.trash.next")}</span>}
              </span>
              <span role="cell" className={styles.trashAct}>
                <Button size="sm" icon={<RotateCcw size={14} />} disabled={busy} aria-label={t("media.trash.restoreNamed", { name: it.name })} onClick={() => void run("restore", [it])}>
                  {t("media.trash.restore")}
                </Button>
              </span>
            </div>
          ))}
        </div>
        {pages.isFetchNextPageError ? (
          <InlineAlert
            tone="error"
            action={
              <Button size="sm" onClick={() => void pages.fetchNextPage()}>
                {t("media.lib.error.retry")}
              </Button>
            }
          >
            {t("media.lib.error.title")}
          </InlineAlert>
        ) : (
          <MoreOnScroll
            hasMore={pages.hasNextPage}
            loading={pages.isFetchingNextPage}
            onMore={() => void pages.fetchNextPage()}
            text={t("media.lib.moreAny", { n: items.length })}
          />
        )}
        {complete && <p className={styles.trashFoot}>{items.length === 1 ? t("media.trash.footOne") : t("media.trash.foot", { n: items.length })}</p>}
      </>
    );
  }

  return (
    <section className={styles.library} aria-label={t("media.trash.title")}>
      <header className={styles.head}>
        <div>
          <Link to="/media" className={styles.trashBack}>
            <ChevronLeft size={12} aria-hidden="true" />
            {t("media.lib.title")}
          </Link>
          <div className={styles.trashHead}>
            <h1 className={styles.title}>{t("media.trash.title")}</h1>
            <span className={styles.count}>{t("media.trash.sub", { site: site.name })}</span>
          </div>
        </div>
        <span className={styles.grow} />
        <Button icon={<Trash2 size={16} />} disabled={busy || items.length === 0} onClick={() => void empty()}>
          {t("media.trash.empty.button")}
        </Button>
      </header>
      <div className={styles.tools}>
        {n > 0 ? (
          <div className={styles.bulkWrap}>
            <div role="toolbar" aria-label={t("media.lib.bulk.label")} aria-busy={busy || undefined} className={styles.bulk}>
              <span className={`${styles.check} ${styles.checkOn} ${styles.checkBar}`} aria-hidden="true">
                <Check size={12} />
              </span>
              <b className={styles.bulkN}>{t("media.lib.bulk.selected", { n })}</b>
              <span className={styles.sepv} aria-hidden="true" />
              <button type="button" className={styles.barButton} disabled={busy} onClick={() => void run("restore", picked)}>
                <RotateCcw size={14} aria-hidden="true" />
                {t("media.trash.restore")}
              </button>
              <button type="button" className={styles.barButton} disabled={busy} onClick={() => void purge(picked)}>
                <Trash2 size={14} aria-hidden="true" />
                {t("media.trash.purge")}
              </button>
              <span className={styles.grow} />
              <IconButton className={styles.barButton} label={t("media.lib.bulk.clear")} icon={<X size={14} />} onClick={selection.clear} />
            </div>
          </div>
        ) : (
          <span className={styles.c3}>{items.length > 0 ? t("media.trash.hint") : ""}</span>
        )}
      </div>
      <div ref={body} className={styles.body}>
        {report && (
          <ul className={styles.refused} aria-label={t(report.action === "restore" ? "media.trash.notRestored" : "media.trash.notPurged")}>
            <li>
              <TriangleAlert size={12} aria-hidden="true" />
              <span className={styles.refusedName}>
                {t(report.action === "restore" ? "media.trash.notRestoredN" : "media.trash.notPurgedN", { n: report.refused.length, total: report.asked })}
              </span>
            </li>
            {report.refused.map((r) => (
              <li key={r.pid}>
                <TriangleAlert size={12} aria-hidden="true" />
                <span className={styles.refusedName}>{r.name}</span>
                <span>{whyText(r.code)}</span>
              </li>
            ))}
          </ul>
        )}
        {content}
      </div>
      {dialog}
    </section>
  );
}
