import { useQueryClient } from "@tanstack/react-query";
import { Check, Clock, RotateCcw, Trash2, TriangleAlert, X } from "lucide-react";
import type { KeyboardEvent } from "react";
import { useEffect, useRef, useState } from "react";
import { addressOf, prefixOf } from "../content/address";
import { formatDateTime } from "../content/format";
import { t, tOr } from "../i18n/t";
import { useSelection } from "../media/useSelection";
import { useShell } from "../shell/context";
import { Button, EmptyState, IconButton, InlineAlert, Skeleton, useConfirm, useToast } from "../ui";
import type { RestoreRow, TrashItem, TrashResult } from "./api";
import { purgeRows, refreshTrash, restoreRows, useTrash } from "./api";
import { RestoreConflictDialog } from "./RestoreConflictDialog";
import lib from "../media/library.module.css";
import styles from "./trash.module.css";

// A row in the last report: what was left undone, with the reason.
interface Refused {
  key: string;
  title: string;
  reason: string;
}

interface Report {
  action: "restore" | "purge";
  asked: number;
  refused: Refused[];
  // Rows left by Empty the trash: counted, not named.
  note?: string;
}

// The refusals the screen names; any other code reads as a failure.
const WHY = new Set(["conflict", "forbidden", "not_found", "invalid", "failed"]);
const whyText = (r: TrashResult) => {
  if (r.code === "conflict" && (r.localesTaken?.length ?? 0) > 0) return t("trash.conflict.locales", { locale: r.localesTaken!.join(", ") });
  if (r.code === "invalid" && r.errors?.[0]?.message) return r.errors[0].message;
  return t(`trash.why.${r.code && WHY.has(r.code) ? r.code : "failed"}`);
};

// The dialog of a refused restore: what the row needs, and the answer to the last try.
interface Conflict {
  item: TrashItem;
  result: TrashResult;
  errors: Record<string, string>;
  message: string;
  // Remounts the dialog when the server proposes new addresses.
  attempt: number;
}

// How many items a confirm names.
const NAMED = 8;
// A row goes in this many days: the list marks it.
const SOON_DAYS = 3;

const keyOf = (it: TrashItem) => `${it.type}/${it.trashId}`;
const rowOf = (it: TrashItem): RestoreRow => ({ type: it.type, trashId: it.trashId });
// A row is named by its entry in the site's default language, else by the first language that has a title.
const titleIn = (it: TrashItem, defaultLocale: string) =>
  it.entries.find((e) => e.locale === defaultLocale && e.title)?.title || it.entries.find((e) => e.title)?.title || t("list.untitled");

// The status a row had before the delete: each one that its languages had, once.
function beforeOf(it: TrashItem): string[] {
  const seen = new Set(it.entries.map((e) => e.before));
  return (["published", "changed", "draft"] as const).filter((b) => seen.has(b)).map((b) => t(`trash.before.${b}`));
}

// The trash of the documents: everything deleted in the last 30 days, of every type the person may delete.
// Restore brings a document back as a draft; Delete forever and Empty the trash ask first.
export function Trash() {
  const { site, manifest } = useShell();
  const defaultLocale = manifest.site.defaultLocale;
  const urlMode = manifest.site.urlMode;
  const titleOf = (it: TrashItem) => titleIn(it, defaultLocale);
  const client = useQueryClient();
  const toast = useToast();
  const { confirm, dialog } = useConfirm();
  const trash = useTrash(site.id);
  const items = trash.data ?? [];
  const selection = useSelection();
  const [busy, setBusy] = useState(false);
  const [report, setReport] = useState<Report | null>(null);
  const [conflict, setConflict] = useState<Conflict | null>(null);
  const body = useRef<HTMLDivElement>(null);

  // Another site: the selection and the last outcome were of the other one.
  const clearSelection = selection.clear;
  useEffect(() => {
    clearSelection();
    setReport(null);
    setConflict(null);
  }, [site.id, clearSelection]);

  const order = items.map(keyOf);
  const all = items.length > 0 && items.every((i) => selection.has(keyOf(i)));
  const some = !all && items.some((i) => selection.has(keyOf(i)));
  const picked = items.filter((i) => selection.has(keyOf(i)));
  const n = picked.length;

  // What was done leaves the selection; what was refused stays selected and is named.
  function settle(action: Report["action"], rows: TrashItem[], results: TrashResult[], reported: (r: TrashResult, row: TrashItem) => boolean) {
    const byId = new Map(results.map((r) => [r.trashId, r]));
    const done: TrashItem[] = [];
    const refused: Refused[] = [];
    for (const row of rows) {
      const r = byId.get(row.trashId) ?? { trashId: row.trashId, ok: false, code: "failed" as const };
      if (r.ok) done.push(row);
      else if (reported(r, row)) refused.push({ key: keyOf(row), title: titleOf(row), reason: whyText(r) });
    }
    setReport(refused.length > 0 ? { action, asked: rows.length, refused } : null);
    const gone = new Set(done.map(keyOf));
    selection.set(selection.pids.filter((k) => !gone.has(k)));
    if (done.length > 0) {
      const key = action === "restore" ? "trash.restored" : "trash.purged";
      toast.push({ message: done.length === 1 ? t(`${key}One`, { title: titleOf(done[0]!) }) : t(key, { n: done.length }), tone: "success" });
    }
  }

  // The lists are read again. Focus goes back to the table unless a dialog is open: it is on the dialog then.
  async function after(refocus = true) {
    await refreshTrash(client, site.id);
    if (refocus) body.current?.querySelector<HTMLElement>("[role=table] input")?.focus();
  }

  // Restores rows as drafts. One row alone that is refused for its addresses opens the dialog (or, with slugs sent,
  // keeps it open with what the server said); in a bulk the row stays selected with its reason.
  async function restore(rows: TrashItem[], slugs?: Record<string, string>) {
    if (rows.length === 0) return;
    setBusy(true);
    try {
      const results = await restoreRows(site.id, rows.map((r) => ({ ...rowOf(r), ...(slugs ? { slugs } : {}) })));
      // The dialog after this answer: a refusal the person can fix there keeps the row out of the report.
      const open: { next: Conflict | null } = { next: null };
      const direct = rows.length === 1;
      settle("restore", rows, results, (r, row) => {
        if (direct && r.code === "conflict") {
          open.next = { item: row, result: r, errors: {}, message: "", attempt: (conflict?.attempt ?? 0) + 1 };
          return false;
        }
        if (direct && slugs && r.code === "invalid" && conflict) {
          const errors: Record<string, string> = {};
          const other: string[] = [];
          for (const e of r.errors ?? []) {
            const id = /^\/slugs\/(.+)$/.exec(e.pointer ?? "")?.[1];
            if (id) errors[id] = e.message;
            else other.push(e.message);
          }
          open.next = { ...conflict, errors, message: other.join(" ") };
          return false;
        }
        return true;
      });
      setConflict(open.next);
      await after(open.next === null);
    } catch {
      toast.push({ message: t("trash.restoreFailed"), tone: "error" });
    } finally {
      setBusy(false);
    }
  }

  // The names a confirm shows, and "and 5 more".
  function nameList(rows: TrashItem[]) {
    return (
      <ul className={lib.confirmList}>
        {rows.slice(0, NAMED).map((r) => (
          <li key={keyOf(r)}>
            <span>{titleOf(r)}</span>
            <span className={styles.confirmSub}> · {tOr(r.typeLabel, r.typeLabel)} · {beforeOf(r).join(", ").toLowerCase()}</span>
          </li>
        ))}
        {rows.length > NAMED && <li>{t("trash.confirm.more", { n: rows.length - NAMED })}</li>}
      </ul>
    );
  }

  async function purge(rows: TrashItem[]) {
    if (rows.length === 0) return;
    const ok = await confirm({
      title: rows.length === 1 ? t("trash.confirm.titleOne", { title: titleOf(rows[0]!) }) : t("trash.confirm.title", { n: rows.length }),
      message: (
        <>
          <p>{rows.length === 1 ? t("trash.confirm.bodyOne") : t("trash.confirm.body")}</p>
          {rows.length > 1 && nameList(rows)}
          <p>{t("trash.confirm.website")}</p>
        </>
      ),
      confirmLabel: t("trash.confirm.label", { n: rows.length }),
      destructive: true,
    });
    if (!ok) return;
    setBusy(true);
    try {
      const results = await purgeRows(site.id, rows.map(rowOf));
      settle("purge", rows, results, () => true);
      await after();
    } finally {
      setBusy(false);
    }
  }

  // Deletes forever exactly the rows the confirm counted: a row moved to the trash after the count stays.
  async function empty() {
    setBusy(true);
    // The count the confirm names is the trash as it is now.
    const fresh = await trash.refetch().finally(() => setBusy(false));
    const rows = fresh.data ?? [];
    const count = rows.length;
    if (count === 0) return;
    const ok = await confirm({
      title: t("trash.empty.confirmTitle"),
      message: (
        <>
          <p>{count === 1 ? t("trash.empty.confirmBodyOne") : t("trash.empty.confirmBody", { n: count })}</p>
          <p>{t("trash.confirm.website")}</p>
        </>
      ),
      confirmLabel: t("trash.confirm.label", { n: count }),
      destructive: true,
    });
    if (!ok) return;
    setBusy(true);
    try {
      const results = await purgeRows(site.id, rows.map(rowOf));
      const purged = results.filter((r) => r.ok).length;
      // forbidden: a row that was live, and the person may not publish; not_found: gone meanwhile.
      const skipped = results.filter((r) => r.code === "forbidden").length;
      const failed = results.filter((r) => !r.ok && r.code !== "forbidden" && r.code !== "not_found").length;
      setReport(skipped > 0 ? { action: "purge", asked: purged + skipped, refused: [], note: t("trash.skipped", { n: skipped, total: purged + skipped }) } : null);
      selection.clear();
      if (purged > 0) toast.push({ message: t("trash.purged", { n: purged }), tone: "success" });
      if (failed > 0) toast.push({ message: t("trash.emptyFailed"), tone: "error" });
      await after();
    } finally {
      setBusy(false);
    }
  }

  function focusRow(index: number) {
    body.current?.querySelector<HTMLElement>(`[data-row="${index}"]`)?.focus();
  }

  // ↑↓ move between rows, ⇧↑↓ extend the selection; Delete or ⌘⌫ asks about the selected rows.
  function onKeyDown(e: KeyboardEvent) {
    if (busy) return;
    if (picked.length > 0 && (e.key === "Delete" || (e.key === "Backspace" && (e.metaKey || e.ctrlKey)))) {
      e.preventDefault();
      void purge(picked);
      return;
    }
    const at = Number((e.target as HTMLElement).dataset.row ?? NaN);
    if (Number.isNaN(at) || (e.key !== "ArrowDown" && e.key !== "ArrowUp")) return;
    e.preventDefault();
    const to = at + (e.key === "ArrowDown" ? 1 : -1);
    if (to < 0 || to >= items.length) return;
    if (e.shiftKey) {
      const from = order[at]!;
      const next = order[to]!;
      // Moving back over a selected row takes the row left behind out again.
      selection.set(selection.has(next) ? selection.pids.filter((k) => k !== from) : [...new Set([...selection.pids, from, next])]);
    }
    focusRow(to);
  }

  // Esc clears the selection, from the table or the bar; a dialog's own Esc (a portal) is not ours.
  function onSectionKeyDown(e: KeyboardEvent<HTMLElement>) {
    if (e.key !== "Escape" || busy || n === 0 || e.defaultPrevented || !e.currentTarget.contains(e.target as Node)) return;
    selection.clear();
  }

  let content;
  if (items.length === 0 && trash.isError && !trash.isFetching) {
    content = (
      <InlineAlert
        tone="error"
        action={
          <Button size="sm" onClick={() => void trash.refetch()}>
            {t("media.lib.error.retry")}
          </Button>
        }
      >
        {t("trash.error")}
      </InlineAlert>
    );
  } else if (items.length === 0 && (trash.isPending || trash.isFetching)) {
    content = (
      <div role="status" aria-busy="true" aria-label={t("trash.loading")} className={styles.loading}>
        {Array.from({ length: 4 }, (_, i) => (
          <Skeleton key={i} height={40} />
        ))}
      </div>
    );
  } else if (items.length === 0) {
    content = <EmptyState icon={<Trash2 size={24} />} title={t("trash.empty.title")} description={t("trash.empty.body")} />;
  } else {
    const now = Date.now();
    content = (
      <>
        <InlineAlert tone="info">{t("trash.note")}</InlineAlert>
        <div role="table" aria-label={t("trash.table")} className={styles.table} onKeyDown={onKeyDown}>
          <div role="row" className={`${styles.row} ${styles.head}`}>
            <span role="columnheader">
              <input
                type="checkbox"
                className={lib.box}
                aria-label={t("media.lib.selectShown")}
                checked={all}
                ref={(el) => {
                  if (el) el.indeterminate = some;
                }}
                onChange={() => selection.set(all ? [] : order)}
              />
            </span>
            <span role="columnheader">{t("trash.col.title")}</span>
            <span role="columnheader">{t("trash.col.before")}</span>
            <span role="columnheader">{t("trash.col.moved")}</span>
            <span role="columnheader">{t("trash.col.forever")}</span>
            <span role="columnheader" />
          </div>
          {items.map((it, i) => {
            const on = selection.has(keyOf(it));
            const soon = new Date(it.purgeAt).getTime() - now <= SOON_DAYS * 24 * 60 * 60 * 1000;
            return (
              <div role="row" key={keyOf(it)} className={`${styles.row} ${on ? lib.trOn : ""}`}>
                <span role="cell">
                  <input
                    type="checkbox"
                    className={lib.box}
                    data-row={i}
                    aria-label={t("trash.select", { title: titleOf(it) })}
                    checked={on}
                    onChange={() => {}}
                    onClick={(e) => {
                      if (e.shiftKey) selection.range(keyOf(it), order);
                      else selection.toggle(keyOf(it));
                    }}
                  />
                </span>
                <span role="cell" className={styles.name}>
                  <span className={styles.titleLine}>
                    <span className={styles.title} title={titleOf(it)}>
                      {titleOf(it)}
                    </span>
                    {it.entries.map((e) => (
                      <span key={e.id} className={styles.locale}>
                        {e.locale}
                      </span>
                    ))}
                  </span>
                  <span className={lib.c3}>
                    {`${tOr(it.typeLabel, it.typeLabel)} · ${it.entries.map((e) => e.address ?? addressOf(e.slug, prefixOf(e.locale, defaultLocale, urlMode))).join(", ")}`}
                  </span>
                </span>
                <span role="cell" className={styles.before}>
                  {beforeOf(it).map((b) => (
                    <span key={b}>{b}</span>
                  ))}
                </span>
                <span role="cell" className={styles.name}>
                  {it.trashedByName && <span>{it.trashedByName}</span>}
                  <span className={`${lib.c3} ${lib.date}`}>{formatDateTime(it.trashedAt)}</span>
                </span>
                <span role="cell" className={`${lib.c2} ${lib.date}`}>
                  <span>{formatDateTime(it.purgeAt)}</span>
                  {soon && (
                    <span className={styles.soon}>
                      <Clock size={12} aria-hidden="true" />
                      {t("trash.soon")}
                    </span>
                  )}
                </span>
                <span role="cell" className={styles.act}>
                  <Button size="sm" icon={<RotateCcw size={14} />} disabled={busy} aria-label={t("trash.restoreNamed", { title: titleOf(it) })} onClick={() => void restore([it])}>
                    {t("trash.restore")}
                  </Button>
                </span>
              </div>
            );
          })}
        </div>
        <p className={`${lib.trashFoot} ${styles.foot}`}>
          <span>{items.length === 1 ? t("trash.footOne") : t("trash.foot", { n: items.length })}</span>
          <span className={styles.keys}>
            <kbd>↑</kbd>
            <kbd>↓</kbd> {t("trash.keys.move")} · <kbd>Space</kbd> {t("trash.keys.select")} · <kbd>⇧</kbd>
            <kbd>↓</kbd> {t("trash.keys.extend")}
          </span>
        </p>
      </>
    );
  }

  return (
    <section className={lib.library} aria-label={t("trash.title")} onKeyDown={onSectionKeyDown}>
      <header className={lib.head}>
        <div className={lib.trashHead}>
          <h1 className={lib.title}>{t("trash.title")}</h1>
          <span className={lib.count}>{t("trash.sub", { site: site.name })}</span>
        </div>
        <span className={lib.grow} />
        <Button icon={<Trash2 size={16} />} disabled={busy || items.length === 0} onClick={() => void empty()}>
          {t("trash.empty.button")}
        </Button>
      </header>
      {/* The bar's place is kept (the hint stands in for it), so choosing a row never moves the table. */}
      <div className={lib.tools}>
        {n > 0 ? (
          <div className={lib.bulkWrap}>
            <div role="toolbar" aria-label={t("media.lib.bulk.label")} aria-busy={busy || undefined} className={lib.bulk}>
              <span className={`${lib.check} ${lib.checkOn} ${lib.checkBar}`} aria-hidden="true">
                <Check size={12} />
              </span>
              <b className={lib.bulkN}>{t("media.lib.bulk.selected", { n })}</b>
              <span className={lib.sepv} aria-hidden="true" />
              <button type="button" className={lib.barButton} disabled={busy} onClick={() => void restore(picked)}>
                <RotateCcw size={14} aria-hidden="true" />
                {t("trash.restoreDrafts")}
              </button>
              <button type="button" className={lib.barButton} disabled={busy} onClick={() => void purge(picked)}>
                <Trash2 size={14} aria-hidden="true" />
                {t("trash.purge")}
              </button>
              <span className={lib.grow} />
              <IconButton className={lib.barButton} label={t("media.lib.bulk.clear")} icon={<X size={14} />} onClick={selection.clear} />
            </div>
          </div>
        ) : (
          <span />
        )}
      </div>
      <div ref={body} className={lib.body}>
        {report && (
          <ul className={lib.refused} aria-label={t(report.action === "restore" ? "trash.notRestored" : "trash.notPurged")}>
            <li>
              <TriangleAlert size={12} aria-hidden="true" />
              <span className={lib.refusedName}>
                {report.note ?? t(report.action === "restore" ? "trash.notRestoredN" : "trash.notPurgedN", { n: report.refused.length, total: report.asked })}
              </span>
            </li>
            {report.refused.map((r) => (
              <li key={r.key}>
                <TriangleAlert size={12} aria-hidden="true" />
                <span className={lib.refusedName}>{r.title}</span>
                <span>{r.reason}</span>
              </li>
            ))}
          </ul>
        )}
        {content}
      </div>
      {dialog}
      {conflict && (
        <RestoreConflictDialog
          key={conflict.attempt}
          title={titleOf(conflict.item)}
          result={conflict.result}
          entries={conflict.item.entries}
          defaultLocale={defaultLocale}
          urlMode={urlMode}
          busy={busy}
          errors={conflict.errors}
          message={conflict.message}
          onRestore={(slugs) => void restore([conflict.item], slugs)}
          onClose={() => setConflict(null)}
        />
      )}
    </section>
  );
}
