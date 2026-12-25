import { Upload } from "lucide-react";
import { useRef, useState } from "react";
import { t } from "../../i18n/t";
import { Button } from "../../ui";
import type { MediaItem, MediaKind, Refusal } from "../api";
import { ACCEPT, splitFiles } from "../api";
import styles from "../picker.module.css";
import { Refusals } from "../Refusal";
import type { MediaScope } from "../scope";
import { LibraryGrid } from "./LibraryGrid";

interface PhonePickerProps {
  scope: MediaScope;
  multiple: boolean;
  types: MediaKind[];
  inGallery: string[];
  onPick: (items: MediaItem[]) => void;
  onFile: (file: File) => void;
}

// The picker of a phone: "Upload from phone" on top (the phone itself offers the camera or its gallery), the Library
// below. One file is picked by a tap; several keep the Add step.
export function PhonePicker({ scope, multiple, types, inGallery, onPick, onFile }: PhonePickerProps) {
  const input = useRef<HTMLInputElement>(null);
  const [refused, setRefused] = useState<Refusal[]>([]);
  const [picked, setPicked] = useState<MediaItem[]>([]);
  const toggle = (it: MediaItem) => {
    if (!multiple) return onPick([it]);
    setPicked((p) => (p.some((x) => x.pid === it.pid) ? p.filter((x) => x.pid !== it.pid) : [...p, it]));
  };
  return (
    <div className={styles.picker}>
      <div className={styles.pickerTabs}>
        {scope.canUpload && (
          <Button variant="primary" size="lg" icon={<Upload size={18} />} onClick={() => input.current?.click()}>
            {t("media.picker.fromPhone")}
          </Button>
        )}
        <input
          ref={input}
          type="file"
          accept={ACCEPT}
          multiple={multiple}
          hidden
          onChange={(e) => {
            const { good, refused: bad } = splitFiles(Array.from(e.target.files ?? []), types);
            e.target.value = "";
            setRefused(bad);
            for (const file of good) onFile(file);
          }}
        />
        <Refusals list={refused} onClose={() => setRefused([])} />
        <LibraryGrid scope={scope} params={{}} types={types} orderOf={(pid) => picked.findIndex((x) => x.pid === pid) + 1} picked={picked.length} inGallery={inGallery} onToggle={toggle} onAdd={(it) => onPick(multiple ? [...picked.filter((x) => x.pid !== it.pid), it] : [it])} withFilters />
      </div>
      {multiple && (
        <div className={styles.pickerFoot}>
          <Button variant="primary" size="lg" disabled={picked.length === 0} onClick={() => onPick(picked)}>
            {picked.length === 0 ? t("media.picker.addImages") : t(picked.length === 1 ? "media.picker.addOne" : "media.picker.addN", { n: picked.length })}
          </Button>
        </div>
      )}
    </div>
  );
}
