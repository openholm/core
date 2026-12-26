import { CircleSlash, Download, LoaderCircle, Trash2 } from "lucide-react";
import type { KeyboardEvent } from "react";
import { useEffect, useState } from "react";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import { PhoneTitle, usePhoneFrame } from "../shell/phoneFrame";
import { Button, EmptyState, Menu } from "../ui";
import type { MenuItem } from "../ui";
import type { CsvSep, Folder, MessageRow } from "./api";
import styles from "./inbox.module.css";

interface MessageListProps {
  folder: Folder;
  rows: MessageRow[];
  // Messages of this folder (and form) in all, from the folder counts; undefined until they are known.
  total: number | undefined;
  unread: number;
  // Spam of today that was counted but not stored.
  blocked: number;
  // Open message.
  selected: number;
  hasMore: boolean;
  loadingMore: boolean;
  onLoadMore: () => void;
  onOpen: (id: number) => void;
  onMarkUnread: (row: MessageRow) => void;
  // The rows name their form (in the folders of all forms; a form's own folder already says it).
  showForm: boolean;
  empty: boolean;
  emptyAction?: { label: string; onClick: () => void };
  loading: boolean;
  error: boolean;
  onRetry: () => void;
  host: string;
  // "Empty spam" in the header, when set.
  onEmptySpam?: () => void;
  // The Export menu in the header, when set; off while the folder holds nothing.
  onExport?: (sep: CsvSep) => void;
}

// The list pane: the rows of a folder, newest first. The list takes these keys: arrows move, Enter
// opens, U marks the message unread.
export function MessageList(p: MessageListProps) {
  const { phone } = usePhoneFrame();
  const [active, setActive] = useState(0);
  const cursor = p.rows.some((r) => r.id === active) ? active : p.rows.some((r) => r.id === p.selected) ? p.selected : (p.rows[0]?.id ?? 0);

  useEffect(() => {
    document.getElementById(`inbox-row-${cursor}`)?.scrollIntoView?.({ block: "nearest" });
  }, [cursor]);

  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    if (e.altKey || e.ctrlKey || e.metaKey || p.rows.length === 0) return;
    const at = p.rows.findIndex((r) => r.id === cursor);
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const next = Math.min(p.rows.length - 1, Math.max(0, at + (e.key === "ArrowDown" ? 1 : -1)));
      setActive(p.rows[next]!.id);
    } else if (e.key === "Enter") {
      e.preventDefault();
      if (cursor !== 0) p.onOpen(cursor);
    } else if (e.key === "u" || e.key === "U") {
      e.preventDefault();
      const row = p.rows[at];
      if (row) p.onMarkUnread(row);
    }
  }

  const remaining = p.total === undefined ? 0 : p.total - p.rows.length;
  const loadLabel = remaining > 1 ? t("inbox.list.loadOlder", { n: remaining }) : remaining === 1 ? t("inbox.list.loadOlderOne") : t("inbox.list.loadMore");

  // On a phone the header's actions share one ⋯ menu.
  const more: MenuItem[] = !phone
    ? []
    : [
        ...(p.onExport
          ? (["comma", "semicolon"] as const).map((sep) => ({
              id: sep,
              label: `${t("inbox.export.label")} · ${t(`inbox.export.${sep}`)}`,
              disabled: !p.total,
              onSelect: () => p.onExport?.(sep),
            }))
          : []),
        ...(p.onEmptySpam ? [{ id: "empty", label: t("inbox.spam.empty"), danger: true, onSelect: p.onEmptySpam }] : []),
      ];

  return (
    <section className={styles.list} aria-label={t("inbox.list.label")}>
      <header className={styles.listHead}>
        <h2 className={styles.listTitle}>
          <PhoneTitle>{t(`inbox.folder.${p.folder}`)}</PhoneTitle>
        </h2>
        {p.folder === "inbox" && p.unread > 0 && <span className={styles.listSub}>{t("inbox.list.unread", { n: p.unread })}</span>}
        {p.folder !== "inbox" && p.total !== undefined && p.total > 0 && (
          <span className={styles.listSub}>{t("inbox.list.shown", { total: p.total, shown: p.rows.length })}</span>
        )}
        <span className={styles.spacer} />
        {!phone && p.folder === "inbox" && <span className={styles.listSort}>{t("inbox.list.newest")}</span>}
        {more.length > 0 && <Menu items={more} />}
        {!phone && p.onEmptySpam && (
          <Button variant="ghost" size="sm" icon={<Trash2 size={16} />} onClick={p.onEmptySpam}>
            {t("inbox.spam.empty")}
          </Button>
        )}
        {!phone && p.onExport && (
          <Menu
            label={t("inbox.export.label")}
            trigger={
              <>
                <Download size={14} aria-hidden="true" />
                {t("inbox.export.label")}
              </>
            }
            triggerProps={{ disabled: !p.total, className: styles.headAction }}
            items={[
              { id: "comma", label: t("inbox.export.comma"), onSelect: () => p.onExport?.("comma") },
              { id: "semicolon", label: t("inbox.export.semicolon"), onSelect: () => p.onExport?.("semicolon") },
            ]}
          />
        )}
      </header>
      {p.folder === "spam" && p.blocked > 0 && <p className={styles.blocked}>{t("inbox.list.blocked", { n: p.blocked })}</p>}
      {p.loading ? (
        <p role="status" className={styles.loading}>
          <LoaderCircle size={16} className={styles.spin} aria-hidden="true" />
          {t("inbox.list.loading")}
        </p>
      ) : p.error ? (
        <EmptyState
          icon={<CircleSlash size={24} />}
          title={t("inbox.failed.title")}
          description={t("inbox.failed.body")}
          action={<Button onClick={p.onRetry}>{t("common.retry")}</Button>}
        />
      ) : p.empty ? (
        <EmptyState
          icon={<CircleSlash size={24} />}
          title={p.folder === "inbox" ? t("inbox.empty.title") : t(`inbox.empty.${p.folder}Title`)}
          description={p.folder === "inbox" ? t("inbox.empty.body", { host: p.host }) : t(`inbox.empty.${p.folder}Body`)}
          action={p.emptyAction && <Button onClick={p.emptyAction.onClick}>{p.emptyAction.label}</Button>}
        />
      ) : (
        <div className={styles.rows}>
          <div
            role="listbox"
            tabIndex={0}
            aria-label={t(`inbox.folder.${p.folder}`)}
            aria-activedescendant={cursor === 0 ? undefined : `inbox-row-${cursor}`}
            className={styles.listbox}
            onKeyDown={onKeyDown}
          >
            {p.rows.map((r) => (
              <div
                key={r.id}
                id={`inbox-row-${r.id}`}
                role="option"
                aria-selected={r.id === p.selected}
                className={`${styles.row} ${r.id === p.selected ? styles.rowOn : ""} ${r.id === cursor ? styles.rowCursor : ""} ${r.read ? "" : styles.rowUnread}`}
                onClick={() => {
                  setActive(r.id);
                  p.onOpen(r.id);
                }}
              >
                {r.read ? <span className={styles.dotRead} /> : <span role="img" aria-label={t("inbox.list.unreadDot")} className={styles.dot} />}
                <div className={styles.rowBody}>
                  <div className={styles.rowTop}>
                    <b className={styles.sender}>{r.sender}</b>
                    <span className={styles.when}>{formatDateTime(r.createdAt)}</span>
                  </div>
                  {p.showForm && <span className={styles.chip}>{r.formName}</span>}
                  {r.spamReason !== "" ? <div className={styles.reason}>{r.spamReason}</div> : r.snippet !== "" && <div className={styles.snippet}>{r.snippet}</div>}
                </div>
              </div>
            ))}
          </div>
          {p.hasMore && (
            <div className={styles.more}>
              <Button onClick={p.onLoadMore} loading={p.loadingMore}>
                {loadLabel}
              </Button>
            </div>
          )}
        </div>
      )}
    </section>
  );
}
