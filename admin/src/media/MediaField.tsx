import { ImageOff, TriangleAlert } from "lucide-react";
import type { DragEvent, ReactNode } from "react";
import { useContext, useEffect, useId, useRef, useState } from "react";
import { ApiError } from "../api/errors";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import { Button, Menu } from "../ui";
import control from "../ui/control.module.css";
import type { MediaItem, MediaKind, Refusal } from "./api";
import { formatDims, formatMB, formatSize, isPicture, splitFiles, useMediaItem } from "./api";
import { carriesFiles, carriesMedia, defaultAlt, readMediaDrag } from "./drag";
import fieldCss from "./field.module.css";
import uploadCss from "./upload.module.css";
import { Thumb } from "./MediaTile";
import { PhotoLandingContext } from "./landing";
import { useOpenInLibrary } from "./openInLibrary";
import { Picker } from "./Picker";
import { Refusals } from "./Refusal";
import type { MediaScope } from "./scope";
import { PendingUploadContext, useMediaScope } from "./scope";
import type { Upload } from "./useUpload";
import { useAlive, useUpload } from "./useUpload";

// A stored media value: {"id", "alt", "dark"?: {"id"}}.
export interface MediaValue {
  id: string;
  alt?: string;
  dark?: { id: string };
}

export function isMediaValue(v: unknown): v is MediaValue {
  return typeof v === "object" && v !== null && typeof (v as MediaValue).id === "string" && (v as MediaValue).id !== "";
}

export interface MediaFieldProps {
  label: string;
  hint?: string;
  error?: string;
  required: boolean;
  value: unknown;
  onChange: (value: unknown) => void;
  pointer: string;
  // The kinds the field takes ("x-openholm-media".types); a "Dark version" slot with pair.
  types: MediaKind[];
  pair: boolean;
  readOnly?: boolean;
  // Errors of the form, keyed by pointer: the alt text's and the dark slot's own.
  errors: Record<string, string>;
}

// A media field (an image field card): empty, filled with its menu, missing alt, uploading, drag-over, read-only;
// the alt text of the entry's language under it; with pair a second slot "Dark version".
export function MediaField(p: MediaFieldProps) {
  const scope = useMediaScope();
  const pending = useContext(PendingUploadContext);
  const value = isMediaValue(p.value) ? p.value : null;
  const altRef = useRef<HTMLInputElement>(null);
  const altId = useId();
  const altPointer = `${p.pointer}/alt`;
  const altError = p.errors[altPointer];
  const idError = p.errors[`${p.pointer}/id`];
  const readOnly = p.readOnly === true || scope === null || !scope.canUpload;
  const item = useMediaItem(scope?.site ?? 0, value?.id);
  const picture = item.data ? isPicture(item.data.kind) : p.types.some(isPicture);
  const lang = scope?.locale ?? "";

  // A new file comes with its default alt in the entry's language; the dark slot stays.
  const set = (it: Chosen) => {
    const next: MediaValue = { id: it.pid, alt: it.alt };
    if (value?.dark) next.dark = value.dark;
    p.onChange(next);
  };

  return (
    <div className={fieldCss.field}>
      <span className={fieldCss.fieldLabel}>
        {p.label}
        {p.required && (
          <span className={fieldCss.star} aria-hidden="true">
            {" *"}
          </span>
        )}
      </span>
      <Slot
        scope={scope}
        label={p.label}
        pid={value?.id}
        item={item.data}
        missing={item.error instanceof ApiError && item.error.status === 404}
        types={p.types}
        readOnly={readOnly}
        alt={picture && value ? (value.alt ?? "") : null}
        invalid={Boolean(p.error || idError)}
        pointer={`${p.pointer}/id`}
        pending={value ? null : pending}
        landing={p.pointer}
        onPick={set}
        onRemove={() => p.onChange(undefined)}
        onEditAlt={() => altRef.current?.focus()}
      />
      {value && picture && (
        <div className={fieldCss.altRow}>
          <label className={fieldCss.altCode} htmlFor={altId}>
            {t("media.field.alt", { lang })}
          </label>
          <input
            ref={altRef}
            id={altId}
            type="text"
            className={control.control}
            data-pointer={altPointer}
            aria-invalid={altError ? true : undefined}
            maxLength={300}
            disabled={readOnly}
            value={value.alt ?? ""}
            onChange={(e) => p.onChange({ ...value, alt: e.target.value })}
          />
          {altError ? (
            <p className={fieldCss.error}>{altError}</p>
          ) : (
            // A missing alt is said at once, before the publish check says it.
            (value.alt ?? "").trim() === "" && !readOnly && <p className={fieldCss.warnText}>{t("media.field.altNeeded", { lang })}</p>
          )}
        </div>
      )}
      {p.pair && value && (
        <div className={fieldCss.dark}>
          <span className={fieldCss.fieldLabel}>{t("media.field.dark")}</span>
          <DarkSlot scope={scope} value={value} types={p.types} readOnly={readOnly} pointer={`${p.pointer}/dark`} onChange={p.onChange} label={p.label} />
          {p.errors[`${p.pointer}/dark/id`] && <p className={fieldCss.error}>{p.errors[`${p.pointer}/dark/id`]}</p>}
        </div>
      )}
      {(p.error || idError) && <p className={fieldCss.error}>{p.error ?? idError}</p>}
      {p.hint && <p className={fieldCss.hint}>{p.hint}</p>}
    </div>
  );
}

function DarkSlot({ scope, value, types, readOnly, pointer, onChange, label }: { scope: MediaScope | null; value: MediaValue; types: MediaKind[]; readOnly: boolean; pointer: string; onChange: (v: unknown) => void; label: string }) {
  const item = useMediaItem(scope?.site ?? 0, value.dark?.id);
  return (
    <Slot
      scope={scope}
      label={`${label} · ${t("media.field.dark")}`}
      pid={value.dark?.id}
      item={item.data}
      missing={item.error instanceof ApiError && item.error.status === 404}
      types={types}
      readOnly={readOnly}
      alt={null}
      invalid={false}
      pointer={`${pointer}/id`}
      pending={null}
      landing={pointer}
      plain
      onPick={(it) => onChange({ ...value, dark: { id: it.pid } })}
      onRemove={() => {
        const { dark: _dark, ...rest } = value;
        onChange(rest);
      }}
    />
  );
}

// A file put into a slot, with its default alt text in the entry's language.
interface Chosen {
  pid: string;
  alt: string;
}

interface SlotProps {
  scope: MediaScope | null;
  // The field's name, for the picker title and the menu.
  label: string;
  pid?: string;
  item?: MediaItem;
  // The file is gone (deleted for good): the field shows "File deleted" like a trashed one.
  missing: boolean;
  types: MediaKind[];
  readOnly: boolean;
  // The use's alt text; null when the slot has none (the dark slot, a PDF).
  alt: string | null;
  invalid: boolean;
  pointer: string;
  // An upload a drop into the canvas started for this block.
  pending: { id: number; onRemove: () => void } | null;
  // Where an upload from a phone lands (landing.ts), and whether it brings no alt text (the dark slot).
  landing: string;
  plain?: boolean;
  onPick: (it: Chosen) => void;
  onRemove: () => void;
  onEditAlt?: () => void;
}

// One file place: the card in its states, a drop target (files from the computer, files from the media drawer)
// and the picker behind "choose".
function Slot({ scope, label, pid, item, missing, types, readOnly, alt, invalid, pointer, pending, landing, plain, onPick, onRemove, onEditAlt }: SlotProps) {
  const land = useContext(PhotoLandingContext);
  // The upload this field started on a phone; opened again after its screen was left, the one for its place. Looked up
  // only then: later the place may be another item's, while this field and its upload moved on together.
  const [started, setStarted] = useState<number | null>(() => land?.uploadAt(landing) ?? null);
  const [picking, setPicking] = useState(false);
  const [over, setOver] = useState(false);
  const [refused, setRefused] = useState<Refusal[]>([]);
  const [ownUpload, setOwnUpload] = useState<number | null>(null);
  const uploads = useUpload();
  // The upload goes on when the field goes away (another page): only a field still here takes its file.
  const alive = useAlive();
  const pickRef = useRef(onPick);
  pickRef.current = onPick;
  const openInLibrary = useOpenInLibrary(scope?.site ?? 0, pid ?? "");
  const uploadId = ownUpload ?? pending?.id ?? null;
  const upload = uploadId === null ? undefined : uploads.list.find((u) => u.id === uploadId);
  const landId = land ? started : null;
  const landed = landId === null ? undefined : uploads.list.find((u) => u.id === landId);
  const onItsWay = landed && landed.state !== "done" ? landed : undefined;
  // The list around the field may have moved it: the upload follows while the field is here.
  useEffect(() => {
    if (land && landId !== null) land.move(landId, landing);
  });
  const release = useRef<() => void>(() => {});
  release.current = () => {
    if (land && landId !== null) land.release(landId);
  };
  useEffect(() => () => release.current(), []);

  const accepts = (dt: DataTransfer) => !readOnly && scope !== null && (carriesMedia(dt) || carriesFiles(dt));
  function onDragOver(e: DragEvent) {
    if (!accepts(e.dataTransfer)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "copy";
    setOver(true);
  }
  function onDrop(e: DragEvent) {
    if (!accepts(e.dataTransfer)) return;
    e.preventDefault();
    e.stopPropagation();
    setOver(false);
    setRefused([]);
    const dragged = readMediaDrag(e.dataTransfer);
    if (dragged.length > 0) {
      const ok = dragged.find((d) => types.includes(d.kind));
      if (ok) pickRef.current({ pid: ok.pid, alt: ok.alt });
      else setRefused(dragged.slice(0, 1).map((d) => ({ name: d.name, types })));
      return;
    }
    const { good, refused: bad } = splitFiles(Array.from(e.dataTransfer.files).slice(0, 1), types);
    setRefused(bad);
    const file = good[0];
    if (!file || !scope) return;
    const [id] = uploads.add(scope.site, [file], {
      onDone: (it) => {
        if (!alive.current) return;
        setOwnUpload(null);
        if (types.includes(it.kind)) pickRef.current({ pid: it.pid, alt: defaultAlt(it, scope.locale) });
        else setRefused([{ name: it.name, types }]);
      },
    });
    setOwnUpload(id ?? null);
  }

  const dropProps = { onDragOver, onDragLeave: () => setOver(false), onDrop, "data-media-drop": "" };
  const picker = scope && (
    <Picker
      open={picking}
      title={t(types.some(isPicture) ? "media.picker.titleOne" : "media.picker.titleFile")}
      multiple={false}
      types={types}
      onClose={() => setPicking(false)}
      onFile={
        land
          ? (file) => {
              setPicking(false);
              // A second choice takes the place of the first.
              if (landId !== null) uploads.dismiss(landId);
              setStarted(land.start(landing, file, { plain }));
            }
          : undefined
      }
      onPick={(items) => {
        setPicking(false);
        const it = items[0];
        if (it) onPick({ pid: it.pid, alt: defaultAlt(it, scope.locale) });
      }}
    />
  );
  const refusal = <Refusals list={refused} onClose={() => setRefused([])} />;

  const progress = onItsWay && (
    <UploadCard
      u={onItsWay}
      fromCanvas={false}
      dropProps={{}}
      onRemove={() => {
        uploads.dismiss(onItsWay.id);
        setStarted(null);
      }}
    />
  );

  if (!pid && upload && upload.state !== "done") {
    const drop = () => {
      if (ownUpload !== null) {
        uploads.dismiss(ownUpload);
        setOwnUpload(null);
      } else pending?.onRemove();
    };
    return <UploadCard u={upload} fromCanvas={ownUpload === null} dropProps={dropProps} onRemove={drop} />;
  }

  if (!pid) {
    if (progress) return progress;
    return (
      <>
        <button
          type="button"
          className={`${fieldCss.card} ${fieldCss.cardEmpty} ${over ? fieldCss.cardOver : ""} ${invalid ? fieldCss.cardInvalid : ""}`}
          data-pointer={pointer}
          disabled={readOnly}
          aria-invalid={invalid || undefined}
          onClick={() => setPicking(true)}
          {...dropProps}
        >
          {readOnly ? t("media.field.readOnly") : land ? t(types.some(isPicture) ? "media.picker.titleOne" : "media.picker.titleFile") : t("media.field.empty")}
        </button>
        {refusal}
        {picker}
      </>
    );
  }

  const gone = missing || item?.trashed === true;
  const name = gone ? t("media.field.deleted") : (item?.name ?? "");
  if (over) {
    return (
      <div className={`${fieldCss.card} ${fieldCss.cardEmpty} ${fieldCss.cardOver}`} {...dropProps}>
        {t("media.field.over", { name })}
      </div>
    );
  }

  const altMissing = alt !== null && alt.trim() === "" && !gone;
  const lang = scope?.locale ?? "";
  let meta: ReactNode;
  if (readOnly) meta = <span className={fieldCss.cardMeta}>{t("media.field.readOnly")}</span>;
  else if (gone) meta = <span className={fieldCss.warnText}>{t("media.field.deletedHint")}</span>;
  else if (item) {
    const dims = formatDims(item);
    meta = (
      <>
        <span className={fieldCss.cardMeta}>{dims ? `${dims} · ${formatSize(item.size)}` : formatSize(item.size)}</span>
        {alt !== null && <span className={fieldCss.cardMeta}>{t("media.field.altLine", { lang, mark: altMissing ? "—" : "✓" })}</span>}
      </>
    );
  }
  const menu = !readOnly && (
    <Menu
      label={t("media.field.menu", { name: label })}
      items={[
        { id: "replace", label: t("media.field.replace"), onSelect: () => setPicking(true) },
        ...(onEditAlt && alt !== null ? [{ id: "alt", label: t("media.field.editAlt"), onSelect: onEditAlt }] : []),
        // Both open the file's drawer in the library (its focal point first, for an image) in a new tab.
        { id: "crop", label: t("media.field.crop"), disabled: missing || item?.kind !== "image", onSelect: openInLibrary },
        { id: "open", label: t("media.field.open"), disabled: missing, onSelect: openInLibrary },
        { id: "remove", label: t("media.field.remove"), danger: true, separator: true, onSelect: onRemove },
      ]}
    />
  );
  return (
    <>
      {progress}
      <div
        className={`${fieldCss.card} ${altMissing || gone ? fieldCss.cardWarn : ""} ${readOnly ? fieldCss.cardDisabled : ""} ${invalid ? fieldCss.cardInvalid : ""}`}
        data-pointer={pointer}
        tabIndex={-1}
        {...dropProps}
      >
        <span className={fieldCss.cardThumb}>{gone ? <ImageOff size={20} aria-hidden="true" /> : item && scope && <Thumb site={scope.site} item={item} />}</span>
        <span className={fieldCss.cardBody}>
          <span className={fieldCss.cardName}>{name}</span>
          {meta}
        </span>
        {altMissing && (
          <span className={fieldCss.chipWarn}>
            <TriangleAlert size={12} aria-hidden="true" />
            {t("media.field.altMissing", { lang })}
          </span>
        )}
        {menu}
      </div>
      {land && !readOnly && (
        <Button size="lg" onClick={() => setPicking(true)}>
          {t("media.field.replace")}
        </Button>
      )}
      {refusal}
      {picker}
    </>
  );
}

const pctOf = (u: Upload) => (u.total > 0 ? Math.min(100, Math.round((u.loaded / u.total) * 100)) : 0);

// A slot while its file uploads ("38% · you can keep editing"; a canvas drop: "72% · 1.4 of 1.9 MB"),
// failed (Retry, Remove) or found in the library already (Use existing, Upload copy).
export function UploadCard({ u, fromCanvas, dropProps, onRemove }: { u: Upload; fromCanvas: boolean; dropProps: object; onRemove: () => void }) {
  const q = useUpload();
  let status: ReactNode;
  let actions: ReactNode = null;
  if (u.state === "failed") {
    status = <span className={uploadCss.bad}>{u.error ? t(u.error.key, u.error.vars) : t("media.upload.failed")}</span>;
    actions = (
      <>
        {u.retryable && (
          <Button size="sm" onClick={() => q.retry(u.id)}>
            {t("media.upload.retry")}
          </Button>
        )}
        <Button size="sm" variant="ghost" onClick={onRemove}>
          {t("media.upload.remove")}
        </Button>
      </>
    );
  } else if (u.state === "duplicate") {
    status = (
      <span className={fieldCss.cardMeta}>
        <span className={uploadCss.warn}>{t("media.upload.duplicate")}</span> {u.existing && t("media.upload.duplicateAs", { name: u.existing.name, date: formatDateTime(u.existing.createdAt) })}
      </span>
    );
    actions = (
      <>
        <Button size="sm" variant="primary" onClick={() => q.keepExisting(u.id)}>
          {t("media.upload.useExisting")}
        </Button>
        <Button size="sm" onClick={() => q.uploadCopy(u.id)}>
          {t("media.upload.copy")}
        </Button>
      </>
    );
  } else {
    const pct = pctOf(u);
    status = (
      <>
        <span className={fieldCss.bar} aria-hidden="true">
          <span style={{ width: `${pct}%` }} />
        </span>
        <span className={fieldCss.cardMeta} role="status">
          {fromCanvas ? t("media.upload.progress", { pct, loaded: formatMB(Math.min(u.loaded, u.size)), total: formatMB(u.size) }) : t("media.field.uploading", { pct })}
        </span>
      </>
    );
  }
  return (
    <div className={`${fieldCss.card} ${u.state === "failed" ? fieldCss.cardInvalid : ""} ${u.state === "duplicate" ? fieldCss.cardWarn : ""}`} {...dropProps}>
      <span className={fieldCss.cardThumb}>{u.preview && <img className={fieldCss.thumbImg} src={u.preview} alt="" />}</span>
      <span className={fieldCss.cardBody}>
        <span className={fieldCss.cardName}>{u.name}</span>
        {status}
        {actions && <span className={uploadCss.rowActions}>{actions}</span>}
      </span>
    </div>
  );
}

// One line about a media value in a closed card: "cover-hello.jpg · alt ✓".
export function MediaLine({ pid, alt }: { pid: string; alt: string }) {
  const scope = useMediaScope();
  const item = useMediaItem(scope?.site ?? 0, pid);
  const name = item.data?.trashed ? t("media.field.deleted") : (item.data?.name ?? "");
  const mark = t("media.line.alt", { mark: alt.trim() === "" ? "—" : "✓" });
  return <>{name ? `${name} · ${mark}` : mark}</>;
}

// The progress of a photo from the phone, in the closed card of its block: "Uploading 38%".
export function LandingLine({ id }: { id: number }) {
  const u = useUpload().list.find((x) => x.id === id);
  if (!u || u.state === "done") return null;
  return <>{u.state === "failed" ? t("media.landing.failed") : t("media.landing.progress", { pct: pctOf(u) })}</>;
}
