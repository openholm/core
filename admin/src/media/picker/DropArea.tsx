import { Upload as UploadIcon } from "lucide-react";
import type { ChangeEvent, DragEvent } from "react";
import { useRef, useState } from "react";
import { t } from "../../i18n/t";
import { Button } from "../../ui";
import type { MediaKind, Refusal } from "../api";
import { ACCEPT, splitFiles } from "../api";
import { carriesFiles } from "../drag";
import { Refusals } from "../Refusal";
import styles from "../picker.module.css";

// A drop area for files from the computer: "Release to upload 3 files · They go to Media · <site>" while files are
// over it; it names the files it refuses.
export function DropArea({ onFiles, gallery, disabled, siteName, types }: { onFiles: (files: File[]) => void; gallery: boolean; disabled: boolean; siteName: string; types: MediaKind[] }) {
  const input = useRef<HTMLInputElement>(null);
  // Files dragged over it (0: none).
  const [over, setOver] = useState(0);
  const [refused, setRefused] = useState<Refusal[]>([]);
  const take = (files: File[]) => {
    const { good, refused: bad } = splitFiles(files, types);
    setRefused(bad);
    if (good.length > 0) onFiles(good);
  };
  const onDrop = (e: DragEvent) => {
    e.preventDefault();
    setOver(0);
    if (!disabled) take(Array.from(e.dataTransfer.files));
  };
  return (
    <div
      className={`${styles.dropArea} ${over > 0 ? styles.dropOver : ""} ${refused.length > 0 ? styles.dropBad : ""}`}
      onDragOver={(e) => {
        if (!carriesFiles(e.dataTransfer) || disabled) return;
        e.preventDefault();
        // Only the count is readable while dragging.
        const n = Array.from(e.dataTransfer.items ?? []).filter((it) => it.kind === "file").length;
        setOver(Math.max(1, n));
      }}
      onDragLeave={(e) => {
        // Moving onto a child of the area is not leaving it.
        if (!(e.relatedTarget instanceof Node && e.currentTarget.contains(e.relatedTarget))) setOver(0);
      }}
      onDrop={onDrop}
    >
      <span className={styles.dropIcon} aria-hidden="true">
        <UploadIcon size={22} />
      </span>
      {over > 0 ? (
        <>
          <strong className={styles.dropTitle}>{t(over === 1 ? "media.drop.overOne" : "media.drop.over", { n: over })}</strong>
          <p className={styles.dropText}>{t("media.drop.site", { site: siteName })}</p>
        </>
      ) : (
        <>
          <strong className={styles.dropTitle}>{t("media.picker.dropTitle")}</strong>
          <p className={styles.dropText}>{t(gallery ? "media.picker.dropBodyGallery" : "media.picker.dropBody")}</p>
        </>
      )}
      <Refusals list={refused} onClose={() => setRefused([])} />
      <Button variant="primary" disabled={disabled} onClick={() => input.current?.click()}>
        {t("media.picker.choose")}
      </Button>
      <input
        ref={input}
        type="file"
        multiple={gallery}
        accept={ACCEPT}
        hidden
        onChange={(e: ChangeEvent<HTMLInputElement>) => {
          take(Array.from(e.target.files ?? []));
          e.target.value = "";
        }}
      />
    </div>
  );
}
