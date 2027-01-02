import { ArrowLeft } from "lucide-react";
import { useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { ApiError } from "../api/errors";
import type { BlockDef, UnavailableDef, UnsupportedDef } from "../content/draft";
import { formatDateTime, formatTime } from "../content/format";
import { listPathOf } from "../content/labels";
import { useEntry, useEntryCalls } from "../content/useEntry";
import { t } from "../i18n/t";
import { NotFound } from "../shell/Placeholders";
import { useShell } from "../shell/context";
import { Breadcrumbs, Button, EmptyState, InlineAlert, Skeleton, useToast } from "../ui";
import { authorName, count, hasDraft, liveVersion, sortRevisions, useHistory, viaToken } from "./api";
import type { BlockRestoreTarget, Revision } from "./api";
import { Compare, DRAFT } from "./Compare";
import styles from "./history.module.css";
import { RestoreDialog } from "./RestoreDialog";
import { RevisionView } from "./RevisionView";

const NO_UNAVAILABLE: Record<string, UnavailableDef> = {};
const NO_UNSUPPORTED: Record<string, UnsupportedDef> = {};

// Screen of /c/:type/:id/history: the versions and checkpoints of one entry, read-only, and the A/B compare (?a=&b=).
export function History() {
  const { type, id } = useParams();
  const { manifest } = useShell();
  if (!type || !id || !manifest.collections[type]) return <NotFound />;
  return <HistoryScreen type={type} id={id} />;
}

type Row = { kind: "version"; revision: Revision } | { kind: "group"; key: string; items: Revision[]; label: string };

// Newest first; the checkpoints between two versions fold into one group, named by the version they came before.
export function rowsOf(revisions: Revision[]): Row[] {
  const rows: Row[] = [];
  for (const revision of sortRevisions(revisions)) {
    const last = rows[rows.length - 1];
    if (revision.kind === "version") rows.push({ kind: "version", revision });
    else if (last?.kind === "group") last.items.push(revision);
    else rows.push({ kind: "group", key: String(revision.id), items: [revision], label: "" });
  }
  rows.forEach((row, i) => {
    if (row.kind !== "group") return;
    const above = rows.slice(0, i).reverse().find((r) => r.kind === "version");
    const below = rows.slice(i + 1).find((r) => r.kind === "version");
    if (above?.kind === "version") row.label = count("history.checkpoints.before", row.items.length, { n: above.revision.n });
    else if (below?.kind === "version") row.label = count("history.checkpoints.since", row.items.length, { n: below.revision.n });
    else row.label = count("history.checkpoints", row.items.length);
  });
  return rows;
}

function HistoryScreen({ type, id }: { type: string; id: string }) {
  const { me, site, manifest } = useShell();
  const collection = manifest.collections[type]!;
  const defs = collection.blocks as Record<string, BlockDef>;
  const unavailable = (collection.unavailableBlocks ?? NO_UNAVAILABLE) as Record<string, UnavailableDef>;
  const unsupported = (collection.unsupportedBlocks ?? NO_UNSUPPORTED) as Record<string, UnsupportedDef>;
  const entryQuery = useEntry(site.id, type, id);
  const calls = useEntryCalls(site.id, type);
  const history = useHistory(site.id, type, id);
  const navigate = useNavigate();
  const toast = useToast();
  const [params, setParams] = useSearchParams();
  const [restoring, setRestoring] = useState<Revision | null>(null);
  const [restoringBlockKey, setRestoringBlockKey] = useState<string | null>(null);
  const [blockConflict, setBlockConflict] = useState<{ name?: string; at?: string } | null>(null);

  const entry = entryQuery.data;
  if (entryQuery.isError && !entry) {
    if (entryQuery.error instanceof ApiError && entryQuery.error.status === 404) return <NotFound />;
    return <Failed onRetry={() => void entryQuery.refetch()} />;
  }
  if (!entry) return <Loading />;

  const { perms } = collection;
  const canEdit = perms.edit || (perms.editOwn && entry.createdBy === me.id);
  // The collection's list is its menu item's route (/t/ for the terms of a vocabulary).
  const listPath = listPathOf(type, collection);
  const section = manifest.sections.find((s) => s.items.some((i) => i.route === listPath));
  const titleValue = (entry.fields as Record<string, unknown> | null)?.[collection.titleField];
  const title = (typeof titleValue === "string" && titleValue) || t("list.untitled");
  const revisions = history.data ?? [];
  const compareA = params.get("a");
  const compareB = params.get("b");
  const comparing = compareA !== null && compareB !== null;

  async function restoreBlock(target: BlockRestoreTarget) {
    if (restoringBlockKey !== null || !entry) return;
    setRestoringBlockKey(target.key);
    setBlockConflict(null);
    try {
      await calls.restoreBlock(id, target.revision, { blockId: target.blockId, blockIndex: target.blockIndex }, entry.version);
      toast.push({
        message: t("history.restoreBlock.done", { block: target.label }),
        tone: "success",
        action: { label: t("history.restoreBlock.openEditor"), onClick: () => void navigate(`/c/${type}/${id}`) },
      });
    } catch (err) {
      if (err instanceof ApiError && err.status === 409 && err.code === "conflict") {
        setBlockConflict({ name: err.problem?.updatedByName, at: err.problem?.updatedAt });
      } else if (err instanceof ApiError && err.status === 403) {
        toast.push({ message: t("editor.forbidden"), tone: "error" });
      } else if (err instanceof ApiError && err.status === 422 && err.code === "unsupported_block") {
        toast.push({ message: t("history.restoreBlock.unsupported"), tone: "error" });
      } else {
        toast.push({ message: t("history.restoreBlock.failed"), tone: "error" });
      }
    } finally {
      setRestoringBlockKey(null);
    }
  }

  const conflictAt = blockConflict?.at ? new Date(blockConflict.at) : null;
  const conflictTime = conflictAt && !Number.isNaN(conflictAt.getTime()) ? formatTime(conflictAt) : "";
  const conflictText = !conflictTime
    ? t("editor.conflict.unknown")
    : blockConflict?.name
      ? t("editor.conflict.by", { name: blockConflict.name, time: conflictTime })
      : t("editor.conflict.byAnon", { time: conflictTime });

  return (
    <div className={styles.page}>
      <header className={styles.top}>
        <Breadcrumbs
          items={[
            { label: section?.label ?? t("editor.crumb.content") },
            { label: collection.label, to: listPath },
            { label: title, to: `/c/${type}/${id}` },
            { label: t("history.title") },
          ]}
        />
        <div className={styles.topActions}>
          {comparing && (
            <Link to={`/c/${type}/${id}/history`} className={styles.back}>
              {t("history.backToList")}
            </Link>
          )}
          <Link to={`/c/${type}/${id}`} className={styles.back}>
            <ArrowLeft size={14} aria-hidden="true" />
            {t("history.back")}
          </Link>
        </div>
      </header>
      <h1 className={styles.heading}>{comparing ? t("history.compare.title") : t("history.title")}</h1>
      {blockConflict && (
        <InlineAlert
          tone="warning"
          action={
            <Button
              size="sm"
              onClick={() => {
                setBlockConflict(null);
                void history.refetch();
                void entryQuery.refetch();
              }}
            >
              {t("history.restore.reload")}
            </Button>
          }
        >
          {conflictText}
        </InlineAlert>
      )}
      {history.isPending && <Loading />}
      {history.isError && <Failed onRetry={() => void history.refetch()} />}
      {history.data && comparing && (
        <Compare
          site={site.id}
          type={type}
          entry={entry}
          revisions={revisions}
          defs={defs}
          unavailable={unavailable}
          unsupported={unsupported}
          a={compareA}
          b={compareB}
          onPick={(a, b) => setParams({ a, b })}
          onRestore={canEdit ? setRestoring : undefined}
          onRestoreBlock={canEdit ? (target) => void restoreBlock(target) : undefined}
          restoringBlockKey={restoringBlockKey}
        />
      )}
      {history.data && !comparing && (
        <List
          site={site.id}
          type={type}
          entryId={id}
          entry={entry}
          revisions={revisions}
          defs={defs}
          unavailable={unavailable}
          unsupported={unsupported}
          open={params.get("v")}
          onOpen={(rev) => setParams(rev === null ? {} : { v: String(rev) })}
          onCompare={(a, b) => setParams({ a, b })}
          onRestore={canEdit ? setRestoring : undefined}
          onRestoreBlock={canEdit ? (target) => void restoreBlock(target) : undefined}
          restoringBlockKey={restoringBlockKey}
        />
      )}
      {restoring && (
        <RestoreDialog
          type={type}
          entryId={id}
          target={restoring}
          revisions={revisions}
          onClose={() => setRestoring(null)}
          onReload={() => {
            setRestoring(null);
            void history.refetch();
            void entryQuery.refetch();
          }}
        />
      )}
    </div>
  );
}

function Loading() {
  return (
    <div role="status" aria-label={t("ui.loading")} className={styles.stack}>
      <Skeleton height={28} width="30%" />
      <Skeleton height={64} />
      <Skeleton height={64} />
    </div>
  );
}

function Failed({ onRetry }: { onRetry: () => void }) {
  return (
    <EmptyState
      title={t("history.loadFailed.title")}
      description={t("history.loadFailed.body")}
      action={
        <Button onClick={onRetry}>{t("common.retry")}</Button>
      }
    />
  );
}

interface ListProps {
  site: number;
  type: string;
  entryId: string;
  entry: NonNullable<ReturnType<typeof useEntry>["data"]>;
  revisions: Revision[];
  defs: Record<string, BlockDef>;
  unavailable: Record<string, UnavailableDef>;
  unsupported: Record<string, UnsupportedDef>;
  open: string | null;
  onOpen: (rev: number | null) => void;
  onCompare: (a: string, b: string) => void;
  onRestore?: (revision: Revision) => void;
  onRestoreBlock?: (target: BlockRestoreTarget) => void;
  restoringBlockKey?: string | null;
}

// H01: the list on the left, the opened revision on the right.
function List({
  site,
  type,
  entryId,
  entry,
  revisions,
  defs,
  unavailable,
  unsupported,
  open,
  onOpen,
  onCompare,
  onRestore,
  onRestoreBlock,
  restoringBlockKey,
}: ListProps) {
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(new Set());
  const live = liveVersion(entry);
  const liveRevision = revisions.find((r) => r.kind === "version" && r.n === live);
  const draft = hasDraft(entry);
  const rows = rowsOf(revisions);
  const selected = revisions.find((r) => String(r.id) === open);

  const toggle = (key: string) =>
    setExpanded((s) => {
      const next = new Set(s);
      if (!next.delete(key)) next.add(key);
      return next;
    });

  // The live version is compared with the draft; any other revision with the live version, else with the draft.
  let compare: { label: string; a: string; b: string } | undefined;
  if (selected) {
    if (liveRevision && liveRevision.id !== selected.id) compare = { label: t("history.view.compareLive", { n: liveRevision.n }), a: String(selected.id), b: String(liveRevision.id) };
    else if (draft) compare = { label: t("history.view.compareDraft"), a: String(selected.id), b: DRAFT };
  }

  const who = (r: Revision) => [authorName(r), r.note].filter(Boolean).join(" · ");
  // A draft an agent saved names its token: "Ann via token Claude".
  const draftToken = entry.updatedByTokenName ? viaToken(entry.updatedByName, entry.updatedByTokenName) : "";

  return (
    <div className={styles.columns}>
      <div className={styles.list}>
        <h2 className={styles.sectionTitle}>{t("history.versions")}</h2>
        {draft && (
          <div className={styles.draftRow}>
            <div>
              <p className={styles.rowTitle}>{t("history.draft.title")}</p>
              <p className={styles.meta}>
                <span>{t("history.draft.autosaved", { time: formatDateTime(entry.updatedAt) })}</span> ·{" "}
                {draftToken && (
                  <>
                    <span>{draftToken}</span> ·{" "}
                  </>
                )}
                <span>{t("history.draft.notVersion")}</span> ·{" "}
                <span>{entry.changed ? t("history.draft.changes") : t("history.draft.notPublished")}</span>
              </p>
            </div>
            {entry.changed && liveRevision && (
              <Button size="sm" onClick={() => onCompare(String(liveRevision.id), DRAFT)}>
                {t("history.draft.compare", { n: liveRevision.n })}
              </Button>
            )}
          </div>
        )}
        {revisions.length === 0 ? (
          <EmptyState title={t("history.empty.title")} description={t("history.empty.body")} />
        ) : (
          <ul className={styles.rows}>
            {rows.map((row) =>
              row.kind === "version" ? (
                <li key={`v${row.revision.id}`} className={styles.row}>
                  <button type="button" className={styles.rowButton} aria-current={selected?.id === row.revision.id || undefined} onClick={() => onOpen(row.revision.id)}>
                    v{row.revision.n}
                  </button>
                  {row.revision.n === live && <span className={`${styles.badge} ${styles.badge_live}`}>{t("history.live")}</span>}
                  <span className={styles.meta}>{formatDateTime(row.revision.createdAt)}</span>
                  {who(row.revision) && <span className={styles.meta}>{who(row.revision)}</span>}
                  {row.revision.restoredFrom > 0 && <span className={styles.meta}>{t("history.restoredFrom", { m: row.revision.restoredFrom })}</span>}
                </li>
              ) : (
                <li key={`g${row.key}`} className={styles.group}>
                  <p className={styles.groupHead}>
                    <span className={styles.meta}>{row.label}</span>
                    <button type="button" className={styles.link} aria-expanded={expanded.has(row.key)} onClick={() => toggle(row.key)}>
                      {expanded.has(row.key) ? t("history.hide") : t("history.show")}
                    </button>
                  </p>
                  {expanded.has(row.key) && (
                    <ul className={styles.rows}>
                      {row.items.map((r) => (
                        <li key={r.id} className={styles.row}>
                          <button type="button" className={styles.rowButton} aria-current={selected?.id === r.id || undefined} onClick={() => onOpen(r.id)}>
                            {t("history.checkpoint")}
                          </button>
                          <span className={styles.meta}>{formatDateTime(r.createdAt)}</span>
                          {authorName(r) && <span className={styles.meta}>{authorName(r)}</span>}
                        </li>
                      ))}
                    </ul>
                  )}
                </li>
              ),
            )}
          </ul>
        )}
        <p className={styles.meta}>{t("history.note")}</p>
      </div>
      <div>
        {selected ? (
          <RevisionView
            key={selected.id}
            site={site}
            type={type}
            entryId={entryId}
            summary={selected}
            defs={defs}
            unavailable={unavailable}
            unsupported={unsupported}
            live={selected.kind === "version" && selected.n === live}
            compareLabel={compare?.label}
            onCompare={compare ? () => onCompare(compare.a, compare.b) : undefined}
            onRestore={onRestore ? () => onRestore(selected) : undefined}
            onRestoreBlock={onRestoreBlock}
            restoringBlockKey={restoringBlockKey}
          />
        ) : (
          <InlineAlert tone="info">
            <strong>{t("history.view.none")}</strong> {t("history.view.noneBody")}
          </InlineAlert>
        )}
      </div>
    </div>
  );
}
