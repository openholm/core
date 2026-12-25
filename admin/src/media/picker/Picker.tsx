import { useId, useRef, useState } from "react";
import { t } from "../../i18n/t";
import { Button, Modal, Tabs } from "../../ui";
import type { ListParams, MediaItem, MediaKind } from "../api";
import { isPicture } from "../api";
import type { MediaScope } from "../scope";
import { useMediaScope } from "../scope";
import { useUpload } from "../useUpload";
import { usePhone } from "../../ui/usePhone";
import { LibraryGrid } from "./LibraryGrid";
import { PhonePicker } from "./PhonePicker";
import { UploadTab } from "./UploadTab";
import { UrlTab } from "./UrlTab";
import styles from "../picker.module.css";

export interface PickerProps {
  open: boolean;
  onClose: () => void;
  // The files picked, in the order they were picked.
  onPick: (items: MediaItem[]) => void;
  // Several files (a gallery, in click order), or one (a field).
  multiple: boolean;
  // The kinds the target takes.
  types: MediaKind[];
  // The dialog's title: "Choose images for Gallery" / "Choose an image".
  title: string;
  // Files already in the gallery: marked "In this gallery".
  inGallery?: string[];
  // The add button's label instead of "Add image" / "Add file" ("Apply" for a link to a file).
  addLabel?: string;
  // Offers "Remove link" (a link to a file being edited).
  onRemove?: () => void;
  // On a phone "Upload from phone" hands the file over and the caller uploads it; without it the picker keeps its tabs.
  onFile?: (file: File) => void;
}

type Tab = "library" | "upload" | "recent" | "url";

// The media picker: Library, Upload, Recent and From URL. Hidden files are never offered.
export function Picker({ open, title, onClose, onFile, ...rest }: PickerProps) {
  const scope = useMediaScope();
  const phone = usePhone();
  return (
    <Modal open={open && scope !== null} title={title} onClose={onClose} size="wide" flush>
      {scope && phone && onFile && <PhonePicker scope={scope} multiple={rest.multiple} types={rest.types} inGallery={rest.inGallery ?? []} onPick={rest.onPick} onFile={onFile} />}
      {scope && !(phone && onFile) && <PickerBody scope={scope} onClose={onClose} {...rest} />}
    </Modal>
  );
}

function PickerBody({ scope, onClose, onPick, multiple, types, inGallery = [], addLabel: label, onRemove }: Omit<PickerProps, "open" | "title" | "onFile"> & { scope: MediaScope }) {
  const [tab, setTab] = useState<Tab>("library");
  const [picked, setPicked] = useState<MediaItem[]>([]);
  // Uploads started here, in order; their files are picked when they are in.
  const [mine, setMine] = useState<number[]>([]);
  const uploads = useUpload();
  const urlForm = useId();
  const [urlBusy, setUrlBusy] = useState(false);
  const pickedRef = useRef(picked);
  pickedRef.current = picked;

  const toggle = (it: MediaItem) => {
    setPicked((p) => {
      if (p.some((x) => x.pid === it.pid)) return p.filter((x) => x.pid !== it.pid);
      return multiple ? [...p, it] : [it];
    });
  };
  const add = (items = pickedRef.current) => {
    if (items.length === 0) return;
    onPick(items);
  };
  // Enter on a tile: it is picked first (in the same event), then everything goes.
  const addWith = (it: MediaItem) => {
    const now = pickedRef.current.some((x) => x.pid === it.pid) ? pickedRef.current : multiple ? [...pickedRef.current, it] : [it];
    add(now);
  };

  const startUploads = (files: File[]) => {
    const ids = uploads.add(scope.site, files, {
      onDone: (item) => {
        if (!types.includes(item.kind)) return;
        setPicked((p) => (p.some((x) => x.pid === item.pid) ? p : multiple ? [...p, item] : [item]));
      },
    });
    setMine((m) => [...m, ...ids]);
  };

  const rows = uploads.list.filter((u) => mine.includes(u.id));
  const waiting = rows.filter((u) => u.state === "queued" || u.state === "uploading").length;
  const orderOf = (pid: string) => picked.findIndex((x) => x.pid === pid) + 1;

  let foot: string;
  if (tab === "recent") foot = t("media.picker.recentNote");
  else if (tab === "url") foot = t("media.picker.urlFoot");
  else if (tab === "upload" && waiting > 0) foot = t("media.picker.footUploading", { n: picked.length, m: waiting });
  else if (multiple && inGallery.length > 0) foot = t("media.picker.footInGallery", { n: picked.length, m: inGallery.length });
  else foot = t("media.picker.footSelected", { n: picked.length });

  const addLabel =
    label ??
    (!multiple
      ? t(types.some(isPicture) ? "media.picker.addImage" : "media.picker.addFile")
      : picked.length === 0
        ? t("media.picker.addImages")
        : t(picked.length === 1 ? "media.picker.addOne" : "media.picker.addN", { n: picked.length }));

  const grid = (q: ListParams) => (
    <LibraryGrid scope={scope} params={q} types={types} orderOf={orderOf} picked={picked.length} inGallery={inGallery} onToggle={toggle} onAdd={addWith} withFilters={!q.recent} />
  );

  return (
    <div className={styles.picker}>
      {multiple && scope.doc && <p className={styles.pickerSub}>{t("media.picker.sub", { doc: scope.doc.title, type: scope.doc.type })}</p>}
      <div className={styles.pickerTabs}>
        <Tabs
          label={t("media.picker.tabs")}
          value={tab}
          onChange={(id) => setTab(id as Tab)}
          items={[
            { id: "library", label: t("media.picker.library"), content: tab === "library" && grid({}) },
            {
              id: "upload",
              label: t("media.picker.upload"),
              content: tab === "upload" && (
                <UploadTab
                  siteName={scope.siteName}
                  types={types}
                  gallery={multiple}
                  rows={rows}
                  disabled={!scope.canUpload}
                  orderOf={orderOf}
                  onFiles={startUploads}
                />
              ),
            },
            { id: "recent", label: t("media.picker.recent"), content: tab === "recent" && grid({ recent: true }) },
            {
              id: "url",
              label: t("media.picker.url"),
              content: tab === "url" && (
                <UrlTab formId={urlForm} scope={scope} gallery={multiple} types={types} onBusy={setUrlBusy} onCopied={(it) => add(multiple ? [...pickedRef.current, it] : [it])} />
              ),
            },
          ]}
        />
      </div>
      <div className={styles.pickerFoot}>
        <span className={styles.pickerFootText}>{foot}</span>
        {onRemove && (
          <Button variant="ghost" onClick={onRemove}>
            {t("forms.link.remove")}
          </Button>
        )}
        <Button variant="ghost" onClick={onClose}>
          {t("ui.cancel")}
        </Button>
        {tab === "url" ? (
          <Button type="submit" form={urlForm} variant="primary" loading={urlBusy} disabled={!scope.canUpload}>
            {t("media.picker.urlAdd")}
          </Button>
        ) : (
          <Button variant="primary" disabled={picked.length === 0} onClick={() => add()}>
            {addLabel}
          </Button>
        )}
      </div>
    </div>
  );
}
