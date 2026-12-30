import { useQueryClient } from "@tanstack/react-query";
import { ImageUp, Trash2, Upload } from "lucide-react";
import type { DragEvent } from "react";
import { useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { PhoneTitle } from "../shell/phoneFrame";
import { Button, InlineAlert } from "../ui";
import type { ListParams, MediaItem, Refusal } from "./api";
import { ACCEPT, formatSize, splitFiles, useMediaPages } from "./api";
import { BulkBar } from "./BulkBar";
import { FileDrawer } from "./FileDrawer";
import type { LibraryFilters } from "./libraryFilters";
import { isFiltered, listParamsOf, useFileParam, useLibraryFilters, useOpenFile } from "./libraryFilters";
import type { Uploader } from "./Filters";
import { Filters } from "./Filters";
import type { MediaStats } from "./libraryApi";
import { useMediaStats } from "./libraryApi";
import { LibraryGrid } from "./LibraryGrid";
import { LibraryList } from "./LibraryList";
import { LoadFailed, LoadingFiles, NoFiles, NoMatch } from "./LibraryStates";
import { MoreOnScroll } from "./MoreOnScroll";
import { Refusals } from "./Refusal";
import { useSelection } from "./useSelection";
import { uploadQueue } from "./useUpload";
import styles from "./library.module.css";

const hasFiles = (e: DragEvent) => Array.from(e.dataTransfer?.types ?? []).includes("Files");

// How many files the list holds when that is known: the library's own numbers for one of its counted filters,
// else what is loaded once there is no next page.
function knownCount(f: LibraryFilters, stats: MediaStats | undefined, loaded: number, complete: boolean): number | undefined {
  if (!isFiltered(f)) return stats?.files;
  if (!isFiltered({ ...f, missingAlt: false }) && stats) return stats.missingAlt;
  if (!isFiltered({ ...f, unused: false }) && stats) return stats.unused;
  return complete ? loaded : undefined;
}

// "248 files · 1.4 GB · stored locally", "0 files", or "9 of 248 files" when filtered.
function countLine(f: LibraryFilters, stats: MediaStats | undefined, shown: number | undefined): string {
  if (!stats) return "";
  if (isFiltered(f) && shown !== undefined) return t("media.lib.countOf", { n: shown, total: stats.files });
  if (stats.files === 0) return t("media.lib.countNone");
  const files = stats.files === 1 ? t("media.lib.countOne", { size: formatSize(stats.bytes) }) : t("media.lib.count", { n: stats.files, size: formatSize(stats.bytes) });
  return t("media.lib.countDriver", { files, driver: t(`media.lib.driver.${stats.driver}`) });
}

// The media library: every file of the site, its filters in the address, uploads by drop or button, and the bulk
// actions for media.manage.
export function Library() {
  const { me, site, manifest } = useShell();
  const canUpload = manifest.permissions.includes("media.upload");
  const canManage = manifest.permissions.includes("media.manage");
  const locale = manifest.site.defaultLocale;
  const client = useQueryClient();
  const { filters, set, clear } = useLibraryFilters();
  const stats = useMediaStats(site.id);
  // Keyed by value: opening a file (?file=) changes the address but not the list.
  const paramsKey = JSON.stringify(listParamsOf(filters));
  const params = useMemo(() => JSON.parse(paramsKey) as ListParams, [paramsKey]);
  const pages = useMediaPages(site.id, params);
  const items = pages.items;
  const selection = useSelection();
  const openFile = useOpenFile();
  const opened = useFileParam();
  const [refused, setRefused] = useState<Refusal[]>([]);
  const [dropping, setDropping] = useState<number | null>(null);
  const depth = useRef(0);
  const chooser = useRef<HTMLInputElement>(null);
  const body = useRef<HTMLDivElement>(null);

  // The menu's "Missing alt" badge follows the library's numbers.
  const badge = manifest.sections.flatMap((s) => s.items).find((i) => i.id === "media")?.badge?.count ?? 0;
  const missing = stats.data?.missingAlt;
  useEffect(() => {
    if (missing !== undefined && missing !== badge) void client.invalidateQueries({ queryKey: ["manifest", site.id] });
  }, [missing, badge, client, site.id]);

  // Another set of files: the selection starts over.
  const clearSelection = selection.clear;
  useEffect(() => clearSelection(), [params, clearSelection]);

  const complete = pages.isSuccess && !pages.hasNextPage;
  const known = knownCount(filters, stats.data, items.length, complete);

  const uploaders = useMemo<Uploader[]>(() => {
    const out: Uploader[] = [{ id: me.id, name: t("media.lib.me") }];
    for (const it of items) {
      if (it.createdBy > 0 && !out.some((u) => u.id === it.createdBy)) out.push({ id: it.createdBy, name: it.createdByName || String(it.createdBy) });
    }
    return out;
  }, [items, me.id]);

  function upload(files: File[]) {
    const { good, refused: bad } = splitFiles(files);
    setRefused(bad);
    if (good.length > 0) uploadQueue().add(site.id, good);
  }

  // Select all: every page is loaded first, so "all" is all of them. A page that fails selects nothing more; the
  // list's error says so.
  const [selectingAll, setSelectingAll] = useState(false);
  async function selectAll() {
    if (selectingAll) return;
    setSelectingAll(true);
    try {
      let pids = items.map((i) => i.pid);
      let more = pages.hasNextPage;
      while (more) {
        const r = await pages.fetchNextPage();
        if (r.isError) return;
        pids = r.data?.pages.flatMap((p) => p.items.map((i: MediaItem) => i.pid)) ?? pids;
        more = r.hasNextPage;
      }
      selection.set(pids);
    } finally {
      setSelectingAll(false);
    }
  }

  // Focus left the bar with the selection: it goes back to the files.
  function focusFiles() {
    body.current?.querySelector<HTMLElement>('[role=option][tabindex="0"], [role=table] input, [role=table] button')?.focus();
  }

  const drag = {
    onDragEnter: (e: DragEvent) => {
      if (!canUpload || !hasFiles(e)) return;
      e.preventDefault();
      depth.current++;
      setDropping(Array.from(e.dataTransfer.items ?? []).filter((i) => i.kind === "file").length);
    },
    onDragOver: (e: DragEvent) => {
      if (canUpload && hasFiles(e)) e.preventDefault();
    },
    onDragLeave: () => {
      if (depth.current === 0) return;
      depth.current--;
      if (depth.current === 0) setDropping(null);
    },
    onDrop: (e: DragEvent) => {
      if (!canUpload || !hasFiles(e)) return;
      e.preventDefault();
      depth.current = 0;
      setDropping(null);
      upload(Array.from(e.dataTransfer.files));
    },
  };

  const filtered = isFiltered(filters);
  let content;
  if (items.length === 0 && pages.isError && !pages.isFetching) {
    content = <LoadFailed error={pages.error} onRetry={() => void pages.refetch()} />;
  } else if (items.length === 0 && (pages.isPending || pages.isFetching)) {
    content = <LoadingFiles />;
  } else if (items.length === 0) {
    content = filtered ? (
      <NoMatch q={filters.q} kinds={filters.kind} onClear={clear} onAllTypes={() => set({ kind: [] })} />
    ) : (
      <NoFiles site={site.name} onUpload={canUpload ? () => chooser.current?.click() : undefined} />
    );
  } else {
    const view =
      filters.view === "list" ? (
        <LibraryList site={site.id} items={items} locale={locale} selectable={canManage} selection={selection} onOpen={openFile} />
      ) : (
        <LibraryGrid
          site={site.id}
          items={items}
          byMonth={filters.sort === "newest" || filters.sort === "oldest"}
          selectable={canManage}
          selection={selection}
          onOpen={openFile}
        />
      );
    content = (
      <>
        {view}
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
            text={
              filtered && known === undefined
                ? t("media.lib.moreAny", { n: items.length })
                : t("media.lib.more", { n: items.length, total: known ?? stats.data?.files ?? items.length })
            }
          />
        )}
      </>
    );
  }

  return (
    <section className={styles.library} aria-label={t("media.lib.label")} {...drag}>
      <header className={styles.head}>
        <h1 className={styles.title}>
          <PhoneTitle>{t("media.lib.title")}</PhoneTitle>
        </h1>
        <span className={styles.count}>{countLine(filters, stats.data, known)}</span>
        <span className={styles.grow} />
        {canManage && (
          <Link to="/media/trash" className={styles.trashLink}>
            <Trash2 size={16} aria-hidden="true" />
            {stats.data?.trashed ? t("media.trash.linkCount", { n: stats.data.trashed }) : t("media.trash.title")}
          </Link>
        )}
        {canUpload && (
          <>
            <span className={styles.hint}>{t("media.lib.dropHint")}</span>
            <Button variant="primary" icon={<Upload size={16} />} onClick={() => chooser.current?.click()}>
              {t("media.lib.upload")}
            </Button>
            <input
              ref={chooser}
              type="file"
              multiple
              accept={ACCEPT}
              hidden
              onChange={(e) => {
                upload(Array.from(e.target.files ?? []));
                e.target.value = "";
              }}
            />
          </>
        )}
      </header>
      <div className={styles.tools}>
        {canManage && selection.pids.length > 0 ? (
          <BulkBar
            site={site.id}
            selection={selection}
            items={items}
            total={filtered ? (complete ? items.length : undefined) : stats.data?.files}
            onSelectAll={() => void selectAll()}
            selectingAll={selectingAll}
            onEmpty={focusFiles}
          />
        ) : (
          <Filters site={site.id} filters={filters} set={set} clear={clear} stats={stats.data} uploaders={uploaders} canManage={canManage} />
        )}
      </div>
      <div ref={body} className={styles.body}>
        {!canUpload && <InlineAlert tone="info">{t("media.lib.readOnly", { site: site.name })}</InlineAlert>}
        {filters.missingAlt && (stats.data?.missingAlt ?? 0) > 0 && (
          <InlineAlert tone="warning">
            <b>{stats.data!.missingAlt === 1 ? t("media.lib.missing.titleOne") : t("media.lib.missing.title", { n: stats.data!.missingAlt })}</b>{" "}
            <span>{t("media.lib.missing.body")}</span>
          </InlineAlert>
        )}
        <Refusals list={refused} onClose={() => setRefused([])} />
        {content}
      </div>
      {opened.pid && (
        <FileDrawer
          pid={opened.pid}
          list={{
            items,
            total: known,
            filtered,
            hasMore: pages.hasNextPage,
            loadMore: async () => (await pages.fetchNextPage()).data?.pages.flatMap((p) => p.items) ?? items,
          }}
          onOpen={(pid) => openFile(pid, true)}
          onClose={opened.close}
        />
      )}
      {dropping !== null && (
        <div className={styles.dropOverlay} aria-hidden="true">
          <div className={styles.dropBox}>
            <span className={styles.dropIcon}>
              <ImageUp size={22} />
            </span>
            <h2>{dropping === 1 ? t("media.lib.drop.titleOne", { site: site.name }) : t("media.lib.drop.title", { n: dropping, site: site.name })}</h2>
            <p>{t("media.lib.drop.body")}</p>
            <p className={styles.types}>{t("media.lib.types")}</p>
          </div>
        </div>
      )}
    </section>
  );
}
