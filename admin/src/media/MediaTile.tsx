import { Check, FileText, Film, TriangleAlert } from "lucide-react";
import type { DragEvent, KeyboardEvent } from "react";
import { t } from "../i18n/t";
import type { MediaItem } from "./api";
import { formatDims, formatSize, isPicture, thumbUrl } from "./api";
import fieldCss from "./field.module.css";
import tileCss from "./tile.module.css";

// The preview of a file: its thumbnail, a video's poster, or a type label (PDF, video, SVG).
export function Thumb({ site, item, className }: { site: number; item: MediaItem; className?: string }) {
  if (item.kind === "pdf") {
    return (
      <span className={`${tileCss.ftype} ${className ?? ""}`}>
        <FileText size={20} aria-hidden="true" />
        {t("media.tile.pdf")}
      </span>
    );
  }
  if (item.kind === "video" && !item.poster) {
    return (
      <span className={`${tileCss.ftype} ${className ?? ""}`}>
        <Film size={20} aria-hidden="true" />
        {t("media.tile.mp4")}
      </span>
    );
  }
  // A video shows its poster, which has a version of its own.
  const poster = item.kind === "video" ? item.poster : undefined;
  const src = poster ? thumbUrl(site, poster, item.posterVersion) : thumbUrl(site, item.pid, item.version);
  return <img className={`${fieldCss.thumbImg} ${className ?? ""}`} src={src} alt="" loading="lazy" draggable={false} />;
}

// One line about a file: "1600 × 900 · 412 KB", "4 pages · 310 KB", "Vector · 4 KB",
// a video's "Poster frame set".
export function metaOf(item: MediaItem): string {
  const size = formatSize(item.size);
  if (item.kind === "pdf") return item.pages > 0 ? `${t("media.tile.pages", { n: item.pages })} · ${size}` : size;
  if (item.kind === "svg") return `${t("media.tile.vector")} · ${size}`;
  if (item.kind === "video") return item.poster ? t("media.tile.posterSet") : size;
  const dims = formatDims(item);
  return dims ? `${dims} · ${size}` : size;
}

// "Alt · uk, en" or "No alt · en": the languages with a default alt, or the entry's language without one.
export function altLine(item: MediaItem, locale: string): { text: string; missing: boolean } {
  const withAlt = Object.entries(item.text)
    .filter(([, v]) => v.alt !== "")
    .map(([code]) => code)
    .sort((a, b) => (a === locale ? -1 : b === locale ? 1 : a.localeCompare(b)));
  if (withAlt.includes(locale)) return { text: t("media.tile.alt", { langs: withAlt.join(", ") }), missing: false };
  return { text: t("media.tile.noAlt", { langs: locale }), missing: true };
}

export interface MediaTileProps {
  site: number;
  item: MediaItem;
  locale: string;
  // Picker: the place in the selection (1, 2, …), 0 when not picked.
  order?: number;
  // Picker: the meta line of a picked tile, "Selected · 2 of 18".
  selected?: string;
  inGallery?: boolean;
  // Picker: a click or Space picks, Enter picks and adds.
  onToggle?: () => void;
  onAdd?: () => void;
  // Drawer: the tile drags into the text or onto a field.
  onDragStart?: (e: DragEvent<HTMLElement>) => void;
  onDragEnd?: () => void;
  // Drawer: shown half-faded while it is dragged.
  dim?: boolean;
  // Drawer: the narrow column, the image and a small name only.
  compact?: boolean;
}

// A file in a grid (the library, the picker and the editor's drawer): image area, name, one meta line, badges.
export function MediaTile({ site, item, locale, order = 0, selected, inGallery, onToggle, onAdd, onDragStart, onDragEnd, dim, compact }: MediaTileProps) {
  const extra = `${dim ? tileCss.tileDim : ""} ${compact ? tileCss.tileCompact : ""}`;
  const picked = order > 0;
  const alt = isPicture(item.kind) ? altLine(item, locale) : null;
  const body = (
    <>
      <span className={tileCss.tileImage}>
        <Thumb site={site} item={item} />
        {onToggle && (
          <span className={`${tileCss.check} ${picked ? tileCss.checkOn : ""}`} aria-hidden="true">
            {picked && <Check size={12} />}
          </span>
        )}
        {picked && (
          <span className={tileCss.order} aria-hidden="true">
            {order}
          </span>
        )}
      </span>
      <span className={tileCss.tileText}>
        <span className={tileCss.tileName}>{item.name}</span>
        <span className={tileCss.tileMeta}>{selected ?? metaOf(item)}</span>
        {(inGallery || alt || item.uses === 0) && (
          <span className={tileCss.tileBadges}>
            {inGallery && <span className={tileCss.pill}>{t("media.picker.inGallery")}</span>}
            {alt && (
              <span className={alt.missing ? tileCss.altMissing : tileCss.tileMeta}>
                {alt.missing && <TriangleAlert size={12} aria-hidden="true" />}
                {alt.text}
              </span>
            )}
            {item.uses === 0 && <span className={tileCss.tileMeta}>{t("media.tile.notUsed")}</span>}
          </span>
        )}
      </span>
    </>
  );

  if (onToggle) {
    const onKeyDown = (e: KeyboardEvent<HTMLButtonElement>) => {
      // Enter adds what is picked (picking this one first); Space stays the button's own click: it picks.
      if (e.key === "Enter") {
        e.preventDefault();
        if (!picked) onToggle();
        onAdd?.();
      }
    };
    return (
      <button
        type="button"
        className={`${tileCss.tile} ${picked ? tileCss.tileOn : ""} ${extra}`}
        aria-pressed={picked}
        draggable={onDragStart !== undefined}
        onDragStart={onDragStart}
        onDragEnd={onDragEnd}
        onClick={onToggle}
        onKeyDown={onKeyDown}
      >
        {body}
        <span className={tileCss.tileFocus}>{t("media.tile.keys")}</span>
      </button>
    );
  }
  return (
    <div className={`${tileCss.tile} ${extra}`} draggable={onDragStart !== undefined} onDragStart={onDragStart} title={item.name}>
      {body}
    </div>
  );
}
