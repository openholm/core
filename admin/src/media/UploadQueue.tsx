import { Check, ChevronDown, ChevronUp, FileText, TriangleAlert, X } from "lucide-react";
import type { ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import { Button, IconButton, useModalOpen } from "../ui";
import { formatMB, formatSize, thumbUrl } from "./api";
import { refreshLists } from "./libraryApi";
import dockCss from "./dock.module.css";
import fieldCss from "./field.module.css";
import uploadCss from "./upload.module.css";
import { useOpenInLibrary } from "./openInLibrary";
import type { Upload } from "./useUpload";
import { useUpload } from "./useUpload";

const pct = (u: Upload) => (u.total > 0 ? Math.min(100, Math.round((u.loaded / u.total) * 100)) : 0);

// The small square before a row: the local preview, the stored file's thumbnail, or an icon.
function RowThumb({ u }: { u: Upload }) {
  const stored = u.item ?? u.existing;
  if (u.preview) return <img className={uploadCss.rowThumb} src={u.preview} alt="" />;
  if (stored && u.type.startsWith("image/")) return <img className={uploadCss.rowThumb} src={thumbUrl(u.site, stored.pid, stored.version)} alt="" />;
  return (
    <span className={uploadCss.rowThumb}>
      <FileText size={16} aria-hidden="true" />
    </span>
  );
}

// "Open" on a finished row: the file in the library's detail drawer, on the site it was uploaded to.
function OpenFile({ u }: { u: Upload }) {
  const pid = u.item?.pid ?? "";
  const open = useOpenInLibrary(u.site, pid);
  if (pid === "") return null;
  return (
    <Button size="sm" variant="ghost" onClick={open}>
      {t("media.upload.open")}
    </Button>
  );
}

export interface UploadRowProps {
  u: Upload;
  // Text shown once the file is in (the picker: "Uploaded · selected as 3").
  doneText?: string;
  // Extra on the right of a finished row (the picker's order badge).
  doneEnd?: ReactNode;
}

// One upload: queued, uploading, done, failed, duplicate.
export function UploadRow({ u, doneText, doneEnd }: UploadRowProps) {
  const q = useUpload();
  let status: ReactNode;
  let end: ReactNode = null;
  switch (u.state) {
    case "queued":
      status = t("media.upload.waiting", { size: formatSize(u.size) });
      end = <IconButton label={t("media.upload.cancel")} icon={<X size={14} />} onClick={() => q.cancel(u.id)} />;
      break;
    case "uploading":
      status = (
        <>
          <span className={fieldCss.bar} aria-hidden="true">
            <span style={{ width: `${pct(u)}%` }} />
          </span>
          {t("media.upload.progress", { pct: pct(u), loaded: formatMB(Math.min(u.loaded, u.size)), total: formatMB(u.size) })}
        </>
      );
      end = <IconButton label={t("media.upload.cancel")} icon={<X size={14} />} onClick={() => q.cancel(u.id)} />;
      break;
    case "done":
      status = (
        <span className={uploadCss.ok}>
          <Check size={12} aria-hidden="true" />
          {doneText ?? t("media.upload.done")}
        </span>
      );
      end = doneEnd ?? <OpenFile u={u} />;
      break;
    case "failed":
      status = <span className={uploadCss.bad}>{u.error ? t(u.error.key, u.error.vars) : t("media.upload.failed")}</span>;
      end = u.retryable ? (
        <Button size="sm" onClick={() => q.retry(u.id)}>
          {t("media.upload.retry")}
        </Button>
      ) : (
        <Button size="sm" variant="ghost" onClick={() => q.dismiss(u.id)}>
          {t("media.upload.close")}
        </Button>
      );
      break;
    case "duplicate":
      status = (
        <>
          <span className={uploadCss.warn}>
            <TriangleAlert size={12} aria-hidden="true" />
            {t("media.upload.duplicate")}
          </span>{" "}
          {u.existing && t("media.upload.duplicateAs", { name: u.existing.name, date: formatDateTime(u.existing.createdAt) })}
        </>
      );
      break;
  }
  return (
    <li className={`${uploadCss.row} ${u.state === "failed" ? uploadCss.rowFail : ""} ${u.state === "duplicate" ? uploadCss.rowDup : ""}`}>
      <RowThumb u={u} />
      <div className={uploadCss.rowBody}>
        <span className={uploadCss.rowName}>{u.name}</span>
        <span className={uploadCss.rowStatus}>{status}</span>
        {u.state === "duplicate" && (
          <span className={uploadCss.rowActions}>
            <Button size="sm" variant="primary" onClick={() => q.keepExisting(u.id)}>
              {t("media.upload.useExisting")}
            </Button>
            <Button size="sm" onClick={() => q.uploadCopy(u.id)}>
              {t("media.upload.copy")}
            </Button>
          </span>
        )}
      </div>
      {end}
    </li>
  );
}

// The upload queue, docked bottom-right over every screen: it outlives the screen that started an upload. Closing
// it (once nothing is running) drops the finished rows.
export function UploadQueue() {
  const q = useUpload();
  const client = useQueryClient();
  const [collapsed, setCollapsed] = useState(false);
  // A dialog (the picker's Upload tab shows its own rows) is never covered by the dock.
  const modalOpen = useModalOpen();
  const done = q.list.filter((u) => u.state === "done").length;
  const posters = q.list.filter((u) => u.posterSet).length;
  // A file in (or a new video's poster): the lists of the library show it.
  useEffect(() => {
    if (done > 0) void refreshLists(client);
  }, [done, posters, client]);
  if (q.list.length === 0 || modalOpen) return null;
  const busy = q.list.some((u) => u.state === "queued" || u.state === "uploading" || u.state === "duplicate");
  const n = q.list.length;
  return (
    <section className={dockCss.queue} aria-label={t("media.queue.label")}>
      <div className={dockCss.queueHead}>
        <span className={dockCss.queueTitle} role="status">
          {t(n === 1 ? "media.queue.titleOne" : "media.queue.title", { n, done })}
        </span>
        <IconButton
          label={t(collapsed ? "media.queue.expand" : "media.queue.collapse")}
          icon={collapsed ? <ChevronUp size={14} /> : <ChevronDown size={14} />}
          aria-expanded={!collapsed}
          onClick={() => setCollapsed((c) => !c)}
        />
        {!busy && <IconButton label={t("media.upload.close")} icon={<X size={14} />} onClick={q.clearFinished} />}
      </div>
      {!collapsed && (
        <>
          <ul className={`${uploadCss.rows} ${dockCss.queueRows}`}>
            {q.list.map((u) => (
              <UploadRow key={u.id} u={u} />
            ))}
          </ul>
          <p className={dockCss.queueNote}>{t("media.queue.note")}</p>
        </>
      )}
    </section>
  );
}
