import { useRef, useState } from "react";
import { t } from "../../i18n/t";
import { Button, InlineAlert, Modal, TextField } from "../../ui";

export interface SaveGlobalDialogProps {
  // The name it starts with: the first block's summary.
  name: string;
  onClose: () => void;
  // Saves the blocks under the name; a thrown error is shown and the dialog stays.
  onSave: (name: string) => Promise<void>;
}

// "Save as global block": a name, then the blocks become one global block, published at once.
export function SaveGlobalDialog({ name: initial, onClose, onSave }: SaveGlobalDialogProps) {
  const [name, setName] = useState(initial);
  const [busy, setBusy] = useState(false);
  // Set at once (state is not, between two key presses): one save at a time.
  const saving = useRef(false);
  const [error, setError] = useState<string | null>(null);
  const trimmed = name.trim();

  async function save() {
    if (trimmed === "" || saving.current) return;
    saving.current = true;
    setBusy(true);
    setError(null);
    try {
      await onSave(trimmed);
    } catch (e) {
      setError(t("editor.global.saveFailed", { reason: e instanceof Error ? e.message : String(e) }));
      setBusy(false);
      saving.current = false;
    }
  }

  return (
    <Modal
      open
      title={t("editor.global.saveTitle")}
      onClose={onClose}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {t("ui.cancel")}
          </Button>
          <Button variant="primary" loading={busy} disabled={trimmed === ""} onClick={() => void save()}>
            {t("editor.global.saveButton")}
          </Button>
        </>
      }
    >
      <TextField
        label={t("editor.global.saveName")}
        required
        maxLength={200}
        value={name}
        hint={t("editor.global.saveHint")}
        onChange={(e) => setName(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter") void save();
        }}
      />
      {error && <InlineAlert tone="error">{error}</InlineAlert>}
    </Modal>
  );
}
