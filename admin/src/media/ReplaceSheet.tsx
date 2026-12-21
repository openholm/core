import { ArrowRight, FileText, Globe, Lock, RefreshCw, Settings, TriangleAlert } from "lucide-react";
import { useEffect, useId, useState } from "react";
import { t } from "../i18n/t";
import { Button, Modal, Skeleton } from "../ui";
import type { MediaItem } from "./api";
import { formatDims, formatSize, isPicture, thumbUrl } from "./api";
import type { MediaUse } from "./drawerApi";
import { capital, docsOf, listOf } from "./drawerFormat";
import styles from "./drawer.module.css";

type Dims = { width: number; height: number };

// The pixels of a picked image, read by the browser; null when it cannot tell (not a picture, not decodable).
function useImageDims(url: string | null): Dims | null {
  const [dims, setDims] = useState<Dims | null>(null);
  useEffect(() => {
    if (!url) return;
    let live = true;
    const img = new Image();
    img.onload = () => {
      if (live) setDims({ width: img.naturalWidth, height: img.naturalHeight });
    };
    img.src = url;
    return () => {
      live = false;
      img.onload = null;
    };
  }, [url]);
  return dims;
}

// "taller" / "wider" when the new picture's shape differs, "" when it is the same.
function shapeChange(now: Dims, next: Dims | null): "" | "taller" | "wider" {
  if (!next || now.width <= 0 || now.height <= 0 || next.width <= 0 || next.height <= 0) return "";
  const a = now.width / now.height;
  const b = next.width / next.height;
  if (Math.abs(a - b) / a < 0.01) return "";
  return b < a ? "taller" : "wider";
}

export interface ReplaceSheetProps {
  site: number;
  item: MediaItem;
  file: File;
  // Undefined while Where used loads: the sheet cannot say yet what changes, so it does not replace.
  uses: MediaUse[] | undefined;
  locales: string[];
  busy: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}

// The replace sheet: what changes where before new bytes go out, since a replace cannot be undone.
export function ReplaceSheet({ site, item, file, uses, locales, busy, onCancel, onConfirm }: ReplaceSheetProps) {
  const picture = isPicture(item.kind);
  const [preview, setPreview] = useState<string | null>(null);
  useEffect(() => {
    if (!picture) return;
    const url = URL.createObjectURL(file);
    setPreview(url);
    return () => URL.revokeObjectURL(url);
  }, [file, picture]);
  const outsideId = useId();
  const next = useImageDims(preview);
  const shape = item.kind === "image" ? shapeChange(item, next) : "";
  const loaded = uses !== undefined;
  const list = uses ?? [];
  const docs = docsOf(list, locales);
  const n = docs.length;
  const settings = list.filter((u) => u.owner === "setting");
  const restricted = list.filter((u) => u.restricted).length;
  const title = n === 0 ? t("media.file.replaceTitleNone", { name: item.name }) : t(n === 1 ? "media.file.replaceTitleOne" : "media.file.replaceTitle", { name: item.name, n });
  const newLine = [next ? formatDims(next) : "", formatSize(file.size)].filter(Boolean).join(" · ");

  return (
    <Modal
      open
      title={title}
      onClose={onCancel}
      dismissible={!busy}
      footer={
        <>
          <Button variant="ghost" onClick={onCancel} disabled={busy}>
            {t("ui.cancel")}
          </Button>
          <Button variant="primary" loading={busy} disabled={!loaded} onClick={onConfirm}>
            {n === 0 ? t("media.file.replaceGoNone") : t(n === 1 ? "media.file.replaceGoOne" : "media.file.replaceGo", { n })}
          </Button>
        </>
      }
    >
      <p className={styles.sheetText}>{t("media.file.replaceBody")}</p>
      <div className={styles.compare}>
        <div>
          <div className={styles.compareThumb}>{picture ? <img src={thumbUrl(site, item.pid, item.version)} alt="" /> : <FileText size={20} aria-hidden="true" />}</div>
          <div className={styles.compareCap}>
            <span>{t("media.file.now", { name: item.name })}</span>
            <span>{[formatDims(item), formatSize(item.size)].filter(Boolean).join(" · ")}</span>
          </div>
        </div>
        <ArrowRight size={16} aria-hidden="true" className={styles.compareArrow} />
        <div>
          <div className={styles.compareThumb}>{preview ? <img src={preview} alt="" /> : <FileText size={20} aria-hidden="true" />}</div>
          <div className={styles.compareCap}>
            <span>{t("media.file.new", { name: file.name })}</span>
            <span>
              {newLine}
              {shape && (
                <>
                  {" · "}
                  <b className={styles.shape}>{t(`media.file.shape.${shape}`)}</b>
                </>
              )}
            </span>
          </div>
        </div>
      </div>
      <div className={styles.outside}>
        <span className={styles.outsideLabel} id={outsideId}>
          {t("media.file.outside")}
        </span>
        <ul aria-labelledby={outsideId} aria-busy={!loaded || undefined}>
          {!loaded && (
            <li>
              <Skeleton width="70%" />
            </li>
          )}
          {docs.map((d) => {
            const live = [...new Set(d.uses.filter((u) => u.inLive).map((u) => u.locale))];
            return (
              <li key={d.key}>
                {live.length > 0 ? <Globe size={16} aria-hidden="true" /> : <FileText size={16} aria-hidden="true" />}
                <span>
                  <b>{d.title}</b>
                  {live.length > 0 ? t("media.file.outsideLive", { locales: listOf(live) }) : t("media.file.outsideDraft")}
                </span>
              </li>
            );
          })}
          {settings.map((u) => (
            <li key={u.path}>
              <Settings size={16} aria-hidden="true" />
              <span>
                <b>{t("media.file.settingsUse", { field: capital(u.field.replace(/[-_]+/g, " ")) })}</b>
                {t("media.file.outsideSettings")}
              </span>
            </li>
          ))}
          {restricted > 0 && (
            <li>
              <Lock size={16} aria-hidden="true" />
              <span>{restricted === 1 ? t("media.file.restrictedOne") : t("media.file.restricted", { n: restricted })}</span>
            </li>
          )}
          <li>
            <RefreshCw size={16} aria-hidden="true" />
            <span>{t("media.file.rebuilt")}</span>
          </li>
        </ul>
      </div>
      {shape && (
        <p className={styles.sheetNote}>
          <TriangleAlert size={16} aria-hidden="true" />
          <span>{t(`media.file.shapeNote.${shape}`)}</span>
        </p>
      )}
    </Modal>
  );
}
