import type { FileRef } from "../../forms/inline/spans";
import { t } from "../../i18n/t";
import type { MediaKind } from "../../media/api";
import { Picker } from "../../media/Picker";

// A link may point at a file of any kind; a hidden file is not offered, but a link to one keeps working.
const FILE_KINDS: MediaKind[] = ["image", "gif", "svg", "pdf", "video"];

export interface FileLinkPickerProps {
  open: boolean;
  // The file the selection links to now, if any: the dialog then offers to remove the link.
  current?: FileRef;
  onClose: () => void;
  onPick: (ref: FileRef) => void;
  onRemove: () => void;
}

// "Link to a file" (the link popover's "File" choice): the media picker, one file of any kind.
export function FileLinkPicker({ open, current, onClose, onPick, onRemove }: FileLinkPickerProps) {
  return (
    <Picker
      open={open}
      title={t("editor.fileLink.title")}
      multiple={false}
      types={FILE_KINDS}
      addLabel={t("forms.link.apply")}
      onClose={onClose}
      onPick={(items) => {
        const it = items[0];
        if (it) onPick({ id: it.pid });
      }}
      onRemove={current ? onRemove : undefined}
    />
  );
}
