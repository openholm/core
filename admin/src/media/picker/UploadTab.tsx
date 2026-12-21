import { t } from "../../i18n/t";
import type { MediaKind } from "../api";
import { UploadRow } from "../UploadQueue";
import type { useUpload } from "../useUpload";
import { DropArea } from "./DropArea";
import pickerCss from "../picker.module.css";
import tileCss from "../tile.module.css";
import uploadCss from "../upload.module.css";

interface UploadTabProps {
  siteName: string;
  types: MediaKind[];
  gallery: boolean;
  rows: ReturnType<typeof useUpload>["list"];
  disabled: boolean;
  orderOf: (pid: string) => number;
  onFiles: (files: File[]) => void;
}

export function UploadTab({ siteName, types, gallery, rows, disabled, orderOf, onFiles }: UploadTabProps) {
  return (
    <div className={pickerCss.pickerPane}>
      <DropArea siteName={siteName} types={types} gallery={gallery} disabled={disabled} onFiles={onFiles} />
      {rows.length > 0 && (
        <ul className={`${uploadCss.rows} ${uploadCss.rowsBox}`}>
          {rows.map((u) => {
            const n = u.item ? orderOf(u.item.pid) : 0;
            return (
              <UploadRow
                key={u.id}
                u={u}
                doneText={n > 0 ? t("media.picker.selectedAs", { n }) : undefined}
                doneEnd={n > 0 ? <span className={`${tileCss.order} ${tileCss.orderStatic}`}>{n}</span> : <span />}
              />
            );
          })}
        </ul>
      )}
    </div>
  );
}
