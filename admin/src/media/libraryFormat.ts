import { t } from "../i18n/t";
import type { MediaItem } from "./api";
import { formatDims, formatSize, isPicture } from "./api";
import { metaOf } from "./MediaTile";

// The tile's meta line: "2400 × 1600 · 1.2 MB", "4 pages · 310 KB", "Vector · 4 KB"; a video its size.
export function libraryMeta(item: MediaItem): string {
  if (item.kind !== "video") return metaOf(item);
  const dims = formatDims(item);
  return dims ? `${dims} · ${formatSize(item.size)}` : formatSize(item.size);
}

// "No alt · uk, en": the languages a file is used in without alt text; "" when none.
export function noAltText(item: MediaItem): string {
  return item.missingAlt.length > 0 ? t("media.tile.noAlt", { langs: item.missingAlt.join(", ") }) : "";
}

// The list's Alt text cell: what is missing, else the languages with a default alt, else a dash.
export function altCell(item: MediaItem, locale: string): { text: string; missing: boolean } {
  const missing = noAltText(item);
  if (missing) return { text: missing, missing: true };
  const langs = Object.entries(item.text)
    .filter(([, v]) => v.alt !== "")
    .map(([code]) => code)
    .sort((a, b) => (a === locale ? -1 : b === locale ? 1 : a.localeCompare(b)));
  if (isPicture(item.kind) && langs.length > 0) return { text: t("media.tile.alt", { langs: langs.join(", ") }), missing: false };
  return { text: t("media.lib.dash"), missing: false };
}

// "1 document", "2 documents", "Not used".
export function usedText(uses: number): string {
  if (uses === 0) return t("media.lib.used.none");
  return uses === 1 ? t("media.lib.used.one") : t("media.lib.used.many", { n: uses });
}

// The list's Type: "JPG", "PNG", "PDF", "MP4" from the detected type.
export function formatName(item: MediaItem): string {
  const sub = item.mime.split("/")[1] ?? "";
  return t(`media.format.${sub.replace("+xml", "")}`);
}

// The list's Size: pixels, a PDF's pages, a vector.
export function sizeCell(item: MediaItem): string {
  if (item.kind === "pdf") return item.pages > 0 ? t("media.tile.pages", { n: item.pages }) : t("media.lib.dash");
  if (item.kind === "svg") return t("media.tile.vector");
  return formatDims(item) || t("media.lib.dash");
}

// "2026-11": the month a file was uploaded, in the browser's zone.
export function monthOf(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso.slice(0, 7);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}`;
}
