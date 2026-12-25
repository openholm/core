import { ArrowLeft, ArrowRight, Plus, Trash2, TriangleAlert, X } from "lucide-react";
import type { DragEvent, KeyboardEvent } from "react";
import { useContext, useEffect, useId, useRef, useState } from "react";
import { t } from "../i18n/t";
import { Button, IconButton, useConfirm } from "../ui";
import control from "../ui/control.module.css";
import type { MediaItem, MediaKind, Refusal } from "./api";
import { splitFiles, thumbUrl, useMediaItem } from "./api";
import { carriesFiles, carriesMedia, defaultAlt, readMediaDrag } from "./drag";
import fieldCss from "./field.module.css";
import galleryCss from "./gallery.module.css";
import tileCss from "./tile.module.css";
import type { MediaValue } from "./MediaField";
import { isMediaValue, UploadCard } from "./MediaField";
import type { PhotoLanding } from "./landing";
import { PhotoLandingContext } from "./landing";
import { Picker } from "./Picker";
import { Refusals } from "./Refusal";
import { BlockNameContext, useMediaScope } from "./scope";
import { useAlive, useUpload } from "./useUpload";

export interface MediaGalleryProps {
  label: string;
  hint?: string;
  error?: string;
  value: unknown;
  onChange: (value: unknown) => void;
  pointer: string;
  // The kinds each item takes.
  types: MediaKind[];
  max?: number;
  readOnly?: boolean;
  errors: Record<string, string>;
}

function move<T>(list: T[], from: number, to: number): T[] {
  const next = list.slice();
  const [x] = next.splice(from, 1);
  if (x !== undefined) next.splice(to, 0, x);
  return next;
}

// "3 images · drag to reorder"; on a phone nothing is dragged.
export function galleryCount(n: number, phone: boolean): string {
  if (phone) return t(n === 1 ? "media.gallery.countOnePhone" : "media.gallery.countPhone", { n });
  return t(n === 1 ? "media.gallery.countOne" : "media.gallery.count", { n });
}

// An ordered list of media values (the gallery block): thumbnails in order with each one's alt state,
// "1 without alt", "Drop more or choose" (the picker in click order); the picked thumbnail's alt text below.
// Reorder by dragging a thumbnail, or Alt+Left/Right on it.
export function MediaGallery(p: MediaGalleryProps) {
  const scope = useMediaScope();
  const block = useContext(BlockNameContext);
  const items = Array.isArray(p.value) ? p.value.filter(isMediaValue) : [];
  const readOnly = p.readOnly === true || scope === null || !scope.canUpload;
  const locale = scope?.locale ?? "";
  const prefix = `${p.pointer}/`;
  // The thumbnail whose alt text is shown; an item with an error there is shown first.
  const errored = items.findIndex((_, i) => `${prefix}${i}/alt` in p.errors);
  const [chosen, setChosen] = useState<number | null>(null);
  const current = chosen !== null && chosen < items.length ? chosen : errored >= 0 ? errored : items.length > 0 ? 0 : null;
  const [picking, setPicking] = useState(false);
  // On a phone: uploads land through the editor, the chosen image has buttons under it, and removing asks first.
  const land = useContext(PhotoLandingContext);
  const [replacing, setReplacing] = useState(false);
  // The uploads this gallery started, or finds for its place when its screen is opened again; they follow it when a list
  // around it moves it, and are let go with it.
  const [mine, setMine] = useState<number[]>(() => land?.uploadsUnder(p.pointer) ?? []);
  const at = useRef(p.pointer);
  useEffect(() => {
    if (land) for (const id of mine) land.follow(id, at.current, p.pointer);
    at.current = p.pointer;
  });
  const release = useRef<() => void>(() => {});
  release.current = () => mine.forEach((id) => land?.release(id));
  useEffect(() => () => release.current(), []);
  const startUpload = (...args: Parameters<PhotoLanding["start"]>) => {
    if (!land) return;
    const id = land.start(...args);
    setMine((m) => [...m, id]);
  };
  const { confirm, dialog } = useConfirm();
  const [over, setOver] = useState(false);
  const [refused, setRefused] = useState<Refusal[]>([]);
  const dragFrom = useRef<number | null>(null);
  const altId = useId();
  const uploads = useUpload();
  const alive = useAlive();
  // Uploads land at the end of the newest list.
  const latest = useRef({ items, onChange: p.onChange });
  latest.current = { items, onChange: p.onChange };
  const full = p.max !== undefined && items.length >= p.max;
  const without = items.filter((v) => (v.alt ?? "").trim() === "").length;

  const append = (more: MediaValue[]) => {
    const now = latest.current.items;
    const room = p.max === undefined ? more.length : Math.max(0, p.max - now.length);
    if (room > 0) latest.current.onChange([...now, ...more.slice(0, room)]);
  };
  const fromItem = (it: MediaItem): MediaValue => ({ id: it.pid, alt: defaultAlt(it, locale) });

  function onKey(e: KeyboardEvent, i: number) {
    if (!e.altKey || (e.key !== "ArrowLeft" && e.key !== "ArrowRight") || readOnly) return;
    e.preventDefault();
    const to = i + (e.key === "ArrowLeft" ? -1 : 1);
    if (to < 0 || to >= items.length) return;
    p.onChange(move(items, i, to));
    setChosen(to);
  }

  const accepts = (dt: DataTransfer) => !readOnly && (carriesMedia(dt) || carriesFiles(dt) || dragFrom.current !== null);
  function onDrop(e: DragEvent, at: number | null) {
    if (!accepts(e.dataTransfer)) return;
    e.preventDefault();
    e.stopPropagation();
    setOver(false);
    setRefused([]);
    if (dragFrom.current !== null) {
      const from = dragFrom.current;
      dragFrom.current = null;
      if (at !== null && at !== from) {
        p.onChange(move(items, from, at));
        setChosen(at);
      }
      return;
    }
    const dragged = readMediaDrag(e.dataTransfer);
    if (dragged.length > 0) {
      append(dragged.filter((d) => p.types.includes(d.kind)).map((d) => ({ id: d.pid, alt: d.alt })));
      setRefused(dragged.filter((d) => !p.types.includes(d.kind)).map((d) => ({ name: d.name, types: p.types })));
      return;
    }
    const { good, refused: bad } = splitFiles(Array.from(e.dataTransfer.files), p.types);
    setRefused(bad);
    if (scope && good.length > 0) {
      // Each file joins the gallery when it is in, in the order it finished.
      uploads.add(scope.site, good, {
        onDone: (it) => {
          if (!alive.current) return;
          if (p.types.includes(it.kind)) append([fromItem(it)]);
          else setRefused((r) => [...r, { name: it.name, types: p.types }]);
        },
      });
    }
  }
  const zone = {
    onDragOver: (e: DragEvent) => {
      if (!accepts(e.dataTransfer)) return;
      e.preventDefault();
      if (dragFrom.current === null) setOver(true);
    },
    onDragLeave: () => setOver(false),
    "data-media-drop": "",
  };

  const cur = current === null ? undefined : items[current];
  const curItem = useMediaItem(scope?.site ?? 0, cur?.id);
  const curName = curItem.data?.name ?? cur?.id ?? "";
  const onTheirWay = land ? mine.flatMap((id) => uploads.list.filter((u) => u.id === id && u.state !== "done")) : [];
  // Swaps two neighbours; an upload for one of them goes with it.
  function swap(from: number, to: number) {
    const a = land?.uploadAt(`${prefix}${from}`) ?? null;
    const b = land?.uploadAt(`${prefix}${to}`) ?? null;
    p.onChange(move(items, from, to));
    if (a !== null) land?.move(a, `${prefix}${to}`);
    if (b !== null) land?.move(b, `${prefix}${from}`);
    setChosen(to);
  }
  async function removeAsked(index: number) {
    const v = items[index];
    if (!v || !(await confirm({ title: t("media.gallery.confirmRemove", { name: curName }), message: null, confirmLabel: t("media.gallery.confirmRemoveButton"), destructive: true }))) return;
    const now = latest.current.items;
    const at = now[index] === v ? index : now.indexOf(v);
    if (at < 0) return;
    const later = now.flatMap((_, n) => (n > at ? [{ n, id: land?.uploadAt(`${prefix}${n}`) ?? null }] : []));
    const own = land?.uploadAt(`${prefix}${at}`) ?? null;
    latest.current.onChange(now.filter((_, n) => n !== at));
    if (own !== null) land?.lose(own);
    for (const { n, id } of later) if (id !== null) land?.move(id, `${prefix}${n - 1}`);
    setChosen(null);
  }
  const altPointer = current === null ? "" : `${prefix}${current}/alt`;
  const otherErrors = Object.entries(p.errors)
    .filter(([k]) => k.startsWith(prefix) && k !== altPointer)
    .map(([k, message]) => [k, Number(k.slice(prefix.length).split("/")[0]) + 1, message] as const)
    .filter(([, n]) => Number.isFinite(n))
    .sort((a, b) => a[1] - b[1]);
  return (
    <div className={fieldCss.field} {...zone} onDrop={(e) => onDrop(e, null)}>
      <span className={galleryCss.galleryHead}>
        <span className={fieldCss.fieldLabel}>{p.label}</span>
        <span className={fieldCss.cardMeta}>{galleryCount(items.length, land !== null)}</span>
        {without > 0 && (
          <span className={fieldCss.chipWarn}>
            <TriangleAlert size={12} aria-hidden="true" />
            {t(without === 1 ? "media.gallery.withoutOne" : "media.gallery.without", { n: without })}
          </span>
        )}
      </span>
      <ul className={`${galleryCss.thumbs} ${over ? galleryCss.thumbsOver : ""}`} aria-label={p.label}>
        {items.map((v, i) => (
          <GalleryThumb
            key={`${v.id}-${i}`}
            site={scope?.site ?? 0}
            value={v}
            index={i}
            pointer={`${prefix}${i}`}
            locale={locale}
            picked={i === current}
            readOnly={readOnly}
            removable={!readOnly && !land}
            invalid={Object.keys(p.errors).some((k) => k === `${prefix}${i}` || k.startsWith(`${prefix}${i}/`))}
            onPick={() => setChosen(i)}
            onKeyDown={(e) => onKey(e, i)}
            onRemove={() => {
              p.onChange(items.filter((_, n) => n !== i));
              setChosen(null);
            }}
            onDragStart={() => {
              dragFrom.current = i;
            }}
            onDragEnd={() => {
              dragFrom.current = null;
            }}
            onDrop={(e) => onDrop(e, i)}
          />
        ))}
        {!readOnly && !full && (
          <li>
            <button type="button" className={galleryCss.galleryAdd} onClick={() => setPicking(true)}>
              <Plus size={16} aria-hidden="true" />
              {t(land ? "media.picker.addImages" : "media.gallery.more")}
            </button>
          </li>
        )}
      </ul>
      {cur && current !== null && (
        <div className={fieldCss.altRow}>
          <label className={fieldCss.altCode} htmlFor={altId}>
            {t("media.gallery.alt", { n: current + 1, lang: locale })}
          </label>
          <input
            id={altId}
            type="text"
            className={control.control}
            data-pointer={altPointer}
            aria-invalid={p.errors[altPointer] ? true : undefined}
            maxLength={300}
            disabled={readOnly}
            value={cur.alt ?? ""}
            onChange={(e) => p.onChange(items.map((v, n) => (n === current ? { ...v, alt: e.target.value } : v)))}
          />
          {p.errors[altPointer] && <p className={fieldCss.error}>{p.errors[altPointer]}</p>}
        </div>
      )}
      {land && cur && current !== null && !readOnly && (
        <div className={galleryCss.galleryTools}>
          <Button onClick={() => setReplacing(true)} aria-label={t("media.gallery.replace", { name: curName })}>
            {t("media.field.replace")}
          </Button>
          <IconButton variant="secondary" label={t("media.gallery.left", { name: curName })} icon={<ArrowLeft size={18} />} disabled={current === 0} onClick={() => swap(current, current - 1)} />
          <IconButton variant="secondary" label={t("media.gallery.right", { name: curName })} icon={<ArrowRight size={18} />} disabled={current === items.length - 1} onClick={() => swap(current, current + 1)} />
          <IconButton variant="secondary" label={t("media.gallery.remove", { name: curName })} icon={<Trash2 size={18} />} onClick={() => void removeAsked(current)} />
        </div>
      )}
      {onTheirWay.map((u) => (
        <UploadCard key={u.id} u={u} fromCanvas={false} dropProps={{}} onRemove={() => uploads.dismiss(u.id)} />
      ))}
      {dialog}
      <Refusals list={refused} onClose={() => setRefused([])} />
      {/* Every other error of an image, so none is only a red mark (the alt one shown above is not repeated). */}
      {otherErrors.length > 0 && (
        <ul className={galleryCss.itemErrors}>
          {otherErrors.map(([key, n, message]) => (
            <li key={key} className={fieldCss.error}>
              {t("media.gallery.itemError", { n, message })}
            </li>
          ))}
        </ul>
      )}
      {p.error && <p className={fieldCss.error}>{p.error}</p>}
      {p.hint && <p className={fieldCss.hint}>{p.hint}</p>}
      {scope && (
        <Picker
          open={picking}
          title={t("media.picker.titleGallery", { block: block ?? p.label })}
          multiple
          types={p.types}
          inGallery={items.map((v) => v.id)}
          onClose={() => setPicking(false)}
          onFile={
            land
              ? (file) => {
                  setPicking(false);
                  startUpload(p.pointer, file, { append: { max: p.max } });
                }
              : undefined
          }
          onPick={(picked) => {
            setPicking(false);
            append(picked.map(fromItem));
          }}
        />
      )}
      {scope && land && current !== null && (
        <Picker
          open={replacing}
          title={t("media.picker.titleOne")}
          multiple={false}
          types={p.types}
          onClose={() => setReplacing(false)}
          onFile={(file) => {
            setReplacing(false);
            startUpload(`${prefix}${current}`, file);
          }}
          onPick={(picked) => {
            setReplacing(false);
            const it = picked[0];
            if (it) p.onChange(items.map((v, n) => (n === current ? fromItem(it) : v)));
          }}
        />
      )}
    </div>
  );
}

interface ThumbProps {
  site: number;
  value: MediaValue;
  index: number;
  // The item's pointer, for "Go to" on its errors.
  pointer: string;
  locale: string;
  picked: boolean;
  readOnly: boolean;
  // The × on the image.
  removable: boolean;
  invalid: boolean;
  onPick: () => void;
  onKeyDown: (e: KeyboardEvent) => void;
  onRemove: () => void;
  onDragStart: () => void;
  onDragEnd: () => void;
  onDrop: (e: DragEvent) => void;
}

// One gallery image: "Alt ✓ uk" or "▲ No alt in en" under it.
function GalleryThumb({ site, value, index, pointer, locale, picked, readOnly, removable, invalid, onPick, onKeyDown, onRemove, onDragStart, onDragEnd, onDrop }: ThumbProps) {
  const item = useMediaItem(site, value.id);
  const name = item.data?.name ?? value.id;
  const hasAlt = (value.alt ?? "").trim() !== "";
  return (
    <li
      className={galleryCss.galleryItem}
      draggable={!readOnly}
      onDragStart={(e) => {
        e.dataTransfer.effectAllowed = "move";
        e.dataTransfer.setData("text/plain", name);
        onDragStart();
      }}
      onDragEnd={onDragEnd}
      onDrop={onDrop}
    >
      <button
        type="button"
        className={`${galleryCss.galleryImage} ${picked ? galleryCss.galleryPicked : ""} ${invalid ? fieldCss.cardInvalid : ""}`}
        aria-label={t("media.gallery.item", { n: index + 1, name })}
        // "Go to" an image's alt error lands here when its alt text is not the one shown; focus shows it.
        data-pointer={picked ? undefined : `${pointer}/alt`}
        onFocus={onPick}
        aria-pressed={picked}
        aria-keyshortcuts="Alt+ArrowLeft Alt+ArrowRight"
        onClick={onPick}
        onKeyDown={onKeyDown}
      >
        {item.data?.trashed ? (
          <span className={tileCss.ftype}>{t("media.field.deleted")}</span>
        ) : (
          // Only once the file is loaded: its version is part of the address, so no unversioned first request.
          item.data && <img className={fieldCss.thumbImg} src={thumbUrl(site, value.id, item.data.version)} alt="" draggable={false} />
        )}
      </button>
      <span className={hasAlt ? galleryCss.galleryAlt : `${galleryCss.galleryAlt} ${galleryCss.galleryAltMissing}`}>
        {hasAlt ? t("media.gallery.altOk", { lang: locale }) : t("media.gallery.altMissing", { lang: locale })}
      </span>
      {removable && <IconButton className={galleryCss.galleryRemove} label={t("media.gallery.remove", { name })} icon={<X size={12} />} onClick={onRemove} />}
    </li>
  );
}
