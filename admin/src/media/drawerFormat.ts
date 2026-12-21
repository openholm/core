import { t } from "../i18n/t";
import type { PublicationStatus } from "../ui";
import type { MediaItem, MediaKind } from "./api";
import { isPicture } from "./api";
import type { MediaCrop, MediaUse } from "./drawerApi";
import { formatName } from "./libraryFormat";

// "PNG image", "PDF document", "MP4 video", "SVG vector" (the Type row).
export function typeLabel(item: MediaItem): string {
  return t(`media.file.type.${item.kind}`, { format: formatName(item) });
}

// What a use's text is called for a kind: "alt text", a PDF's "link text", a video's "description".
export function altWordOf(kind: MediaKind): string {
  return t(kind === "pdf" ? "media.file.word.pdf" : kind === "video" ? "media.file.word.video" : "media.file.word.image");
}

// The same word starting a label: "Alt text · en-US".
export const capital = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// "social" → "Social", "card-wide" → "Card wide": a preset's name as a label.
export const humanize = (name: string) => capital(name.replace(/[-_]+/g, " "));

// "02:14", "1:02:14": a video's length.
export function formatDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "";
  const s = Math.round(seconds);
  const pad = (n: number) => String(n).padStart(2, "0");
  const h = Math.floor(s / 3600);
  const mm = `${pad(Math.floor((s % 3600) / 60))}:${pad(s % 60)}`;
  return h > 0 ? `${h}:${mm}` : mm;
}

const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v));

// Where a fill crop of an iw × ih image sits, as the object-position that shows it: the crop is centred on the
// focal point and kept inside the image, as the core cuts it (media cropFor).
export function cropPosition(focal: { x: number; y: number }, iw: number, ih: number, crop: Pick<MediaCrop, "width" | "height">): string {
  if (iw <= 0 || ih <= 0) return `${Math.round(focal.x * 100)}% ${Math.round(focal.y * 100)}%`;
  const image = iw / ih;
  const box = crop.width / crop.height;
  const pct = (start: number, part: number) => (part >= 1 ? 50 : Math.round((clamp(start, 0, 1 - part) / (1 - part)) * 100));
  if (image > box) {
    const part = box / image;
    return `${pct(focal.x - part / 2, part)}% 50%`;
  }
  const part = image / box;
  return `50% ${pct(focal.y - part / 2, part)}%`;
}

// "uk-UA and en-US", "a, b, and c".
export function listOf(items: string[]): string {
  return new Intl.ListFormat("en", { type: "conjunction" }).format(items);
}

// "English", "Ukrainian": the language of a locale code, for "Describe the image in English".
export function languageName(locale: string): string {
  try {
    return new Intl.DisplayNames(["en"], { type: "language" }).of(locale.split("-")[0]!) ?? locale;
  } catch {
    return locale;
  }
}

// A use that carries its own text: not an inline link to the file and not the dark version of a pair.
// A use in a page that is in the trash has no text to edit: the page is out of reach until it is restored.
export const hasAlt = (u: MediaUse) => u.owner === "entry" && !u.restricted && !u.trashed && !u.path.endsWith("/mediaref") && !u.path.endsWith("/dark");

// The field a use is in: "Cover", "Body", a link in text, the dark version.
export function fieldOf(u: MediaUse): string {
  if (u.path.endsWith("/mediaref")) return t("media.file.linkInText");
  if (u.path.endsWith("/dark")) return t("media.field.dark");
  return u.field;
}

// A document that uses the file: its languages' entries and the uses in them.
export interface DocUses {
  key: string;
  type: string;
  doc: string;
  title: string;
  status: PublicationStatus;
  // The uses are in languages that are in the trash (a document with a language in the trash and others out of it is two).
  trashed: boolean;
  locales: string[];
  fields: string[];
  uses: MediaUse[];
  // The editor of the document, in its first language that uses the file; the trash for a document in it.
  route: string;
}

// The entry uses grouped by document, the languages in the site's order (the rows of Where used).
export function docsOf(uses: MediaUse[], locales: string[]): DocUses[] {
  const order = (l: string) => {
    const i = locales.indexOf(l);
    return i < 0 ? locales.length : i;
  };
  const docs = new Map<string, DocUses>();
  for (const u of uses) {
    if (u.owner !== "entry" || u.restricted) continue;
    const key = `${u.type}:${u.doc || u.entry}${u.trashed ? ":trash" : ""}`;
    let d = docs.get(key);
    if (!d) {
      d = { key, type: u.type, doc: u.doc, title: "", status: "draft", trashed: !!u.trashed, locales: [], fields: [], uses: [], route: "" };
      docs.set(key, d);
    }
    d.uses.push(u);
    if (!d.title && u.title) d.title = u.title;
    if (!d.locales.includes(u.locale)) d.locales.push(u.locale);
    const field = fieldOf(u);
    if (field && !d.fields.includes(field)) d.fields.push(field);
  }
  for (const d of docs.values()) {
    d.uses.sort((a, b) => order(a.locale) - order(b.locale));
    d.locales.sort((a, b) => order(a) - order(b));
    d.route = d.trashed ? "/trash" : `/c/${d.type}/${d.uses[0]!.entry}`;
    d.title ||= t("media.file.untitled");
    if (d.trashed) {
      d.status = "trashed";
      continue;
    }
    // One pill for the document: Changed when a live language has a newer draft, else Published when one is live.
    d.status = d.uses.some((u) => u.status === "published" && u.changed) ? "changed" : d.uses.some((u) => u.status === "published") ? "published" : "draft";
  }
  return [...docs.values()];
}

// "uk-UA, en-US · Cover": the languages and fields of a document's uses.
export const whereOf = (d: DocUses) => [d.locales.join(", "), d.fields.join(", ")].filter(Boolean).join(" · ");

// The uses that need text and have none, and their languages ("Missing in 1 use · en-US"). A use is a place in a
// document: its languages are one use (one gallery, both languages empty → "Missing in 1 use · uk-UA, en-US").
export function missingOf(uses: MediaUse[], locales: string[]): { n: number; locales: string[] } {
  const missing = uses.filter((u) => hasAlt(u) && u.alt.trim() === "");
  const places = new Set(missing.map((u) => `${u.type}:${u.doc || u.entry}:${fieldOf(u)}`));
  const langs = [...new Set(missing.map((u) => u.locale))].sort((a, b) => locales.indexOf(a) - locales.indexOf(b));
  return { n: places.size, locales: langs };
}

// A use that is live without the alt its next publish needs: pictures only, like the publish check.
export const liveWithoutAlt = (u: MediaUse, kind: MediaKind) => isPicture(kind) && hasAlt(u) && u.inLive && u.alt.trim() === "";
