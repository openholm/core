import { useQueryClient } from "@tanstack/react-query";
import { Check, Download, FolderInput, Tag, Trash2, TriangleAlert, X } from "lucide-react";
import type { KeyboardEvent, ReactNode } from "react";
import { useState } from "react";
import { t } from "../i18n/t";
import { IconButton, useToast } from "../ui";
import { Sheet } from "../ui/Sheet";
import { usePhone } from "../ui/usePhone";
import type { MediaItem } from "./api";
import { undoFailureText } from "./failure";
import { GroupMenu } from "./GroupMenu";
import type { BulkAction, BulkResult } from "./libraryApi";
import { bulk, createFolder, downloadUrls, refreshLibrary, restore } from "./libraryApi";
import { Popover } from "./Popover";
import type { Selection } from "./useSelection";
import styles from "./library.module.css";

export interface BulkBarProps {
  site: number;
  selection: Selection;
  // The files shown, for their names.
  items: MediaItem[];
  // How many files "Select all" takes; undefined when not known yet (more pages, filters).
  total?: number;
  onSelectAll: () => void;
  // Select all is loading the pages it needs.
  selectingAll: boolean;
  // The selection became empty while focus was in the bar: the screen puts focus back on the files.
  onEmpty: () => void;
}

// What the last action left undone, file by file.
interface Report {
  action: BulkAction;
  asked: number;
  refused: BulkResult[];
}

// Add tag and Move to folder: a panel under the button; on a phone, where the button stands at the bottom, a sheet.
function Panel({ label, icon, children }: { label: string; icon: ReactNode; children: (close: () => void) => ReactNode }) {
  const phone = usePhone();
  const [open, setOpen] = useState(false);
  const trigger = (
    <>
      {icon}
      {label}
    </>
  );
  if (!phone) {
    return (
      <Popover label={label} triggerClass={styles.barButton ?? ""} trigger={trigger}>
        {children}
      </Popover>
    );
  }
  const close = () => setOpen(false);
  return (
    <>
      <button type="button" className={styles.barButton} aria-expanded={open} onClick={() => setOpen(true)}>
        {trigger}
      </button>
      {open && (
        <Sheet label={label} onClose={close}>
          <b className={styles.sheetTitle}>{label}</b>
          {children(close)}
        </Sheet>
      )}
    </>
  );
}

// The selection bar: Select all · Add tag · Move to folder · Download · Delete…, for media.manage. A phone keeps the
// count on top and puts the actions at the bottom, over the section bar.
export function BulkBar({ site, selection, items, total, onSelectAll, selectingAll, onEmpty }: BulkBarProps) {
  const client = useQueryClient();
  const toast = useToast();
  const phone = usePhone();
  const [busy, setBusy] = useState(false);
  const [report, setReport] = useState<Report | null>(null);
  const n = selection.pids.length;
  const nameOf = (pid: string) => items.find((i) => i.pid === pid)?.name ?? pid;
  const bar = `${styles.barButton}`;

  async function run(action: BulkAction, value?: string): Promise<BulkResult[] | undefined> {
    const pids = selection.pids;
    setBusy(true);
    try {
      const results = await bulk(site, action, pids, value);
      const refused = results.filter((r) => !r.ok);
      setReport(refused.length > 0 ? { action, asked: pids.length, refused } : null);
      if (refused.length === results.length && refused.every((r) => r.code === "failed")) toast.push({ message: t("media.lib.bulk.failed"), tone: "error" });
      await refreshLibrary(client, site);
      return results;
    } catch {
      toast.push({ message: t("media.lib.bulk.failed"), tone: "error" });
      return undefined;
    } finally {
      setBusy(false);
    }
  }

  async function tag(name: string) {
    const done = (await run("tag", name))?.filter((x) => x.ok).length ?? 0;
    if (done > 0) toast.push({ message: done === 1 ? t("media.lib.bulk.taggedOne", { name }) : t("media.lib.bulk.tagged", { n: done, name }), tone: "success" });
  }

  async function move(folder: string, name: string) {
    const done = (await run("move", folder))?.filter((x) => x.ok).length ?? 0;
    if (done === 0) return;
    const key = folder === "" ? "media.lib.bulk.movedOut" : "media.lib.bulk.moved";
    toast.push({ message: t(done === 1 ? `${key}One` : key, { n: done, name }), tone: "success" });
  }

  async function moveToNew(name: string) {
    try {
      const f = await createFolder(site, name);
      await move(String(f.id), f.name);
    } catch {
      toast.push({ message: t("media.lib.groupFailed"), tone: "error" });
    }
  }

  async function remove() {
    const r = await run("delete");
    if (!r) return;
    const gone = r.filter((x) => x.ok).map((x) => x.pid);
    const left = r.filter((x) => !x.ok).map((x) => x.pid);
    selection.set(left);
    if (left.length === 0) onEmpty();
    if (gone.length === 0) return;
    // Undo holds longer than other toasts.
    const id = toast.push({
      message: gone.length === 1 ? t("media.lib.bulk.trashedOne", { name: nameOf(gone[0]!) }) : t("media.lib.bulk.trashed", { n: gone.length }),
      tone: "success",
      timeout: 8000,
      action: {
        label: t("media.lib.bulk.undo"),
        onClick: () => {
          toast.dismiss(id);
          void restore(site, gone)
            .catch((err: unknown) => toast.push({ message: undoFailureText(err, gone.length), tone: "error" }))
            .then(() => refreshLibrary(client, site));
        },
      },
    });
  }

  function download() {
    for (const href of downloadUrls(site, selection.pids)) {
      const a = document.createElement("a");
      a.href = href;
      a.download = "";
      a.click();
    }
  }

  // Arrows move between the bar's buttons (toolbar pattern); Tab leaves.
  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
    const buttons = Array.from(e.currentTarget.querySelectorAll<HTMLButtonElement>(`.${styles.barButton}`));
    const at = buttons.indexOf(e.target as HTMLButtonElement);
    if (at < 0) return;
    e.preventDefault();
    buttons[(at + (e.key === "ArrowRight" ? 1 : -1) + buttons.length) % buttons.length]?.focus();
  }

  const inUse = report?.refused.filter((r) => r.code === "in_use").length ?? 0;
  const note = !report
    ? ""
    : report.action === "delete" && inUse === report.refused.length
      ? t("media.lib.bulk.inUse", { n: inUse, total: report.asked })
      : t("media.lib.bulk.notDone", { n: report.refused.length, total: report.asked });

  const actions = (
    <>
      <Panel label={t("media.lib.bulk.addTag")} icon={<Tag size={14} aria-hidden="true" />}>
        {(close) => (
          <GroupMenu
            site={site}
            kind="tags"
            onPick={(_, g) => {
              close();
              if (g) void tag(g.name);
            }}
            onCreate={(name) => {
              close();
              void tag(name);
            }}
          />
        )}
      </Panel>
      <Panel label={t("media.lib.bulk.move")} icon={<FolderInput size={14} aria-hidden="true" />}>
        {(close) => (
          <GroupMenu
            site={site}
            kind="folders"
            extra={[{ value: "none", label: t("media.lib.noFolder") }]}
            onPick={(value, g) => {
              close();
              void move(value === "none" ? "" : value, g?.name ?? "");
            }}
            onCreate={(name) => {
              close();
              void moveToNew(name);
            }}
          />
        )}
      </Panel>
      <button type="button" className={bar} onClick={download}>
        <Download size={14} aria-hidden="true" />
        {t("media.lib.bulk.download")}
      </button>
      <button type="button" className={bar} onClick={() => void remove()}>
        <Trash2 size={14} aria-hidden="true" />
        {t("media.lib.bulk.delete")}
      </button>
    </>
  );

  const clear = (
    <IconButton
      className={bar}
      label={t("media.lib.bulk.clear")}
      icon={<X size={14} />}
      onClick={() => {
        selection.clear();
        onEmpty();
      }}
    />
  );

  return (
    <div className={styles.bulkWrap}>
      <div role="toolbar" aria-label={t("media.lib.bulk.label")} aria-busy={busy || undefined} className={styles.bulk} onKeyDown={onKeyDown}>
        {phone ? (
          clear
        ) : (
          <span className={`${styles.check} ${styles.checkOn} ${styles.checkBar}`} aria-hidden="true">
            <Check size={12} />
          </span>
        )}
        <b className={styles.bulkN}>{t("media.lib.bulk.selected", { n })}</b>
        {(total === undefined || n < total) && (
          <button type="button" className={bar} disabled={selectingAll} aria-busy={selectingAll || undefined} onClick={onSelectAll}>
            {total === undefined ? t("media.lib.bulk.selectAllAny") : t("media.lib.bulk.selectAll", { n: total })}
          </button>
        )}
        {!phone && <span className={styles.sepv} aria-hidden="true" />}
        {phone ? <div className={styles.bulkActions}>{actions}</div> : actions}
        <span className={styles.grow} />
        {note && <span className={styles.bulkNote}>{note}</span>}
        {!phone && clear}
      </div>
      {report && (
        <ul className={styles.refused} aria-label={t(report.action === "delete" ? "media.lib.bulk.notDeleted" : "media.lib.bulk.notChanged")}>
          {report.refused.map((r) => (
            <li key={r.pid}>
              <TriangleAlert size={12} aria-hidden="true" />
              <span className={styles.refusedName}>{nameOf(r.pid)}</span>
              <span>{r.code === "in_use" ? usesLine(r) : t(`media.lib.bulk.why.${WHY.has(r.code ?? "") ? r.code : "failed"}`)}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

// The refusals the bar names; any other code reads as a failure.
const WHY = new Set(["in_use", "trashed", "not_found", "no_folder", "storage_unavailable", "failed"]);

// "Used in 2 places": why a file was not deleted.
function usesLine(r: BulkResult): string {
  const n = r.uses?.length ?? 0;
  return n === 1 ? t("media.lib.bulk.usedOne") : n > 1 ? t("media.lib.bulk.usedMany", { n }) : t("media.lib.bulk.why.in_use");
}
