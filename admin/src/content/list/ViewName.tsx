import { useState } from "react";
import { ApiError } from "../../api/errors";
import { t } from "../../i18n/t";
import { Button } from "../../ui";
import styles from "./FilterBar.module.css";

// The name field of a saved view (Save view, Rename…): Save keeps it; a taken name is said under the field.
export function ViewName({ start = "", onSave, onDone }: { start?: string; onSave: (name: string) => Promise<void>; onDone: () => void }) {
  const [name, setName] = useState(start);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function save() {
    if (name.trim() === "") return;
    setBusy(true);
    try {
      await onSave(name.trim());
      onDone();
    } catch (err) {
      setError(err instanceof ApiError && err.status === 409 ? t("views.taken") : t("list.failed"));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form
      className={styles.viewName}
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <input aria-label={t("views.name")} value={name} maxLength={80} onChange={(e) => setName(e.target.value)} />
      {error && <span className={styles.viewError}>{error}</span>}
      <Button size="sm" variant="primary" type="submit" disabled={busy || name.trim() === ""}>
        {t("views.save")}
      </Button>
    </form>
  );
}
