import { ChevronLeft, ChevronRight } from "lucide-react";
import { useState } from "react";
import { t } from "../i18n/t";
import { IconButton } from "../ui";
import type { MediaItem } from "./api";
import type { MediaCrop } from "./drawerApi";
import { rawUrl } from "./drawerApi";
import { FocalPoint } from "./FocalPoint";
import type { VideoMeta } from "./VideoPreview";
import { VideoPreview } from "./VideoPreview";
import styles from "./drawer.module.css";

export interface FilePreviewProps {
  site: number;
  item: MediaItem;
  crops: MediaCrop[];
  canManage: boolean;
  canPoster: boolean;
  onFocal: (focal: { x: number; y: number }) => Promise<boolean>;
  onVideoMeta: (meta: VideoMeta) => void;
  onSaved: () => void;
}

// The drawer's left column: the file as it is, by kind.
export function FilePreview({ site, item, crops, canManage, canPoster, onFocal, onVideoMeta, onSaved }: FilePreviewProps) {
  switch (item.kind) {
    case "image":
      return <FocalPoint key={item.pid} site={site} item={item} crops={crops} canEdit={canManage} onSave={onFocal} />;
    case "video":
      return <VideoPreview key={item.pid} site={site} item={item} canPoster={canPoster} onMeta={onVideoMeta} onSaved={onSaved} />;
    case "pdf":
      return <PdfPreview key={item.pid} site={site} item={item} />;
    case "svg":
      return (
        <>
          <div className={`${styles.preview} ${styles.checker}`}>
            <img src={rawUrl(site, item.pid, item.version)} alt="" className={styles.contain} />
          </div>
          <p className={styles.help}>{t("media.file.svgHelp")}</p>
        </>
      );
    default:
      return (
        <div className={`${styles.preview} ${styles.checker}`}>
          <img src={rawUrl(site, item.pid, item.version)} alt="" className={styles.contain} />
        </div>
      );
  }
}

// A PDF in the browser's own viewer, a page at a time, through the admin's route (its CSP allows frame-src 'self').
function PdfPreview({ site, item }: { site: number; item: MediaItem }) {
  const [page, setPage] = useState(1);
  return (
    <>
      <div className={`${styles.preview} ${styles.tall}`}>
        {/* A new page is a new frame: the viewer reads #page only when it loads. */}
        <iframe key={page} className={styles.pdf} title={item.name} src={`${rawUrl(site, item.pid, item.version)}#page=${page}`} />
      </div>
      {item.pages > 0 && (
        <div className={styles.pager}>
          <IconButton label={t("media.file.prevPage")} icon={<ChevronLeft size={16} />} disabled={page <= 1} onClick={() => setPage((p) => p - 1)} />
          <span aria-live="polite">{t("media.file.page", { n: page, total: item.pages })}</span>
          <IconButton label={t("media.file.nextPage")} icon={<ChevronRight size={16} />} disabled={page >= item.pages} onClick={() => setPage((p) => p + 1)} />
        </div>
      )}
      <p className={styles.help}>{t("media.file.pdfHelp")}</p>
    </>
  );
}
