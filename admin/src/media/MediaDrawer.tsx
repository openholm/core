import { X } from "lucide-react";
import type { DragEvent } from "react";
import { useRef, useState } from "react";
import { t } from "../i18n/t";
import { Button, IconButton } from "../ui";
import control from "../ui/control.module.css";
import type { ListParams, MediaItem, Refusal } from "./api";
import { ACCEPT, PICTURE_KINDS, splitFiles, useMediaPages } from "./api";
import type { DraggedMedia } from "./drag";
import { draggedOf, setMediaDrag } from "./drag";
import drawerCss from "./editordrawer.module.css";
import fieldCss from "./field.module.css";
import tileCss from "./tile.module.css";
import { MediaTile } from "./MediaTile";
import { Refusals } from "./Refusal";
import { useMediaScope } from "./scope";
import { useUpload } from "./useUpload";

type Filter = "images" | "recent" | "pdf";

const QUERY: Record<Filter, ListParams> = {
  images: { kind: [...PICTURE_KINDS] as ListParams["kind"] },
  recent: { recent: true },
  pdf: { kind: ["pdf"] },
};

export interface MediaDrawerProps {
  onClose: () => void;
  // Enter on a tile (or on picked tiles): the files go in as image blocks at the caret.
  onInsert: (files: DraggedMedia[]) => void;
}

// The editor's media drawer: search, Images / Recent / PDF, tiles to drag into the text or onto a media field. A
// click picks a tile; dragging a picked tile drags every picked one.
export function MediaDrawer({ onClose, onInsert }: MediaDrawerProps) {
  const scope = useMediaScope();
  const uploads = useUpload();
  const input = useRef<HTMLInputElement>(null);
  const [q, setQ] = useState("");
  const [filter, setFilter] = useState<Filter>("images");
  const [picked, setPicked] = useState<MediaItem[]>([]);
  // Enter reads the picks of the same event.
  const pickedRef = useRef(picked);
  pickedRef.current = picked;
  const [dragging, setDragging] = useState<string[]>([]);
  const [refused, setRefused] = useState<Refusal[]>([]);
  const site = scope?.site ?? 0;
  const locale = scope?.locale ?? "";
  const query: ListParams = { ...QUERY[filter], q: q.trim() || undefined };
  const list = useMediaPages(site, query, scope !== null);
  const items = list.items;

  const toggle = (it: MediaItem) => setPicked((p) => (p.some((x) => x.pid === it.pid) ? p.filter((x) => x.pid !== it.pid) : [...p, it]));
  const orderOf = (pid: string) => picked.findIndex((x) => x.pid === pid) + 1;
  function onDragStart(e: DragEvent<HTMLElement>, it: MediaItem) {
    const group = orderOf(it.pid) > 0 ? picked : [it];
    setMediaDrag(e.dataTransfer, group.map((x) => draggedOf(x, locale)));
    setDragging(group.map((x) => x.pid));
  }
  function insert(it: MediaItem) {
    const now = pickedRef.current;
    const group = now.some((x) => x.pid === it.pid) ? now : [it];
    onInsert(group.map((x) => draggedOf(x, locale)));
    setPicked([]);
  }

  const chip = (id: Filter, label: string) => (
    <button type="button" className={`${tileCss.chip} ${drawerCss.drawerChip} ${filter === id ? tileCss.chipOn : ""}`} aria-pressed={filter === id} onClick={() => setFilter(id)}>
      {label}
    </button>
  );

  return (
    <aside className={drawerCss.drawer} aria-label={t("media.drawer.title")}>
      <div className={drawerCss.drawerHead}>
        <strong className={drawerCss.drawerTitle}>{t("media.drawer.title")}</strong>
        {scope?.canUpload && (
          <Button size="sm" variant="ghost" onClick={() => input.current?.click()}>
            {t("media.drawer.upload")}
          </Button>
        )}
        <IconButton label={t("media.drawer.close")} icon={<X size={14} />} onClick={onClose} />
        <input
          ref={input}
          type="file"
          multiple
          accept={ACCEPT}
          hidden
          onChange={(e) => {
            const { good, refused: bad } = splitFiles(Array.from(e.target.files ?? []));
            setRefused(bad);
            if (scope && good.length > 0) uploads.add(scope.site, good);
            e.target.value = "";
          }}
        />
      </div>
      <div className={drawerCss.drawerTools}>
        <input
          type="search"
          className={`${control.control} ${tileCss.search}`}
          aria-label={t("media.drawer.search")}
          placeholder={t("media.drawer.search")}
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
        <div className={tileCss.chips}>
          {chip("images", t("media.picker.images"))}
          {chip("recent", t("media.picker.recent"))}
          {chip("pdf", t("media.tile.pdf"))}
        </div>
        <Refusals list={refused} className={drawerCss.drawerRefusals} onClose={() => setRefused([])} />
      </div>
      <div className={drawerCss.drawerGrid}>
        {list.isPending ? (
          <p className={fieldCss.note}>{t("ui.loading")}</p>
        ) : list.isError ? (
          <p className={fieldCss.note}>{t("shell.loadFailed")}</p>
        ) : items.length === 0 ? (
          <p className={fieldCss.note}>{t("media.picker.none")}</p>
        ) : (
          items.map((it) => (
            <MediaTile
              key={it.pid}
              site={site}
              item={it}
              locale={locale}
              order={orderOf(it.pid)}
              dim={dragging.includes(it.pid)}
              compact
              onToggle={() => toggle(it)}
              onAdd={() => insert(it)}
              onDragStart={(e) => onDragStart(e, it)}
              onDragEnd={() => setDragging([])}
            />
          ))
        )}
        {list.hasNextPage && (
          <Button size="sm" loading={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()}>
            {t("media.picker.more")}
          </Button>
        )}
      </div>
      <p className={drawerCss.drawerHelp}>{t("media.drawer.help")}</p>
    </aside>
  );
}

// The drawer's open state for the editor, and the drawer itself while open (none while read-only).
export function useMediaDrawer(onInsert: (files: DraggedMedia[]) => void, enabled: boolean) {
  const [open, setOpen] = useState(false);
  const shown = open && enabled;
  return {
    open: shown,
    toggle: () => setOpen((o) => !o),
    element: shown ? <MediaDrawer onClose={() => setOpen(false)} onInsert={onInsert} /> : null,
  };
}
