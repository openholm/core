import type { ReactNode } from "react";
import { useState } from "react";
import { t } from "../i18n/t";
import { Button, Modal } from "../ui";
import styles from "./AddTranslationDialog.module.css";

type Mode = "copy" | "empty";

export interface AddTranslationDialogProps {
  // The language to add.
  locale: string;
  // The document's title, in the language it is copied from.
  title: string;
  // The entry it is made from; version 0 when it is not live (its draft is copied).
  source: { locale: string; version: number };
  onClose: () => void;
  onCreate: (mode: Mode) => Promise<void>;
}

// Add a language to a document (no machine translation, no translation task).
export function AddTranslationDialog({ locale, title, source, onClose, onCreate }: AddTranslationDialogProps) {
  const [mode, setMode] = useState<Mode>("copy");
  const [busy, setBusy] = useState(false);
  const from = source.version > 0 ? t("lang.add.copyLive", { source: source.locale, n: source.version }) : t("lang.add.copyDraft", { source: source.locale });

  async function create() {
    setBusy(true);
    try {
      await onCreate(mode);
    } finally {
      setBusy(false);
    }
  }

  const option = (value: Mode, head: ReactNode, body: string) => (
    <button type="button" role="radio" aria-checked={mode === value} className={`${styles.opt} ${mode === value ? styles.on : ""}`} onClick={() => setMode(value)}>
      <span aria-hidden="true" className={`${styles.radio} ${mode === value ? styles.radioOn : ""}`} />
      <span className={styles.optText}>
        <span className={styles.optHead}>{head}</span>
        <span className={styles.od}>{body}</span>
      </span>
    </button>
  );

  return (
    <Modal
      open
      title={t("lang.add.title", { locale, title })}
      onClose={onClose}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {t("ui.cancel")}
          </Button>
          <Button variant="primary" loading={busy} onClick={() => void create()}>
            {t("lang.add.create", { locale })}
          </Button>
        </>
      }
    >
      <p className={styles.md}>{t("lang.add.body", { locale })}</p>
      <div role="radiogroup" aria-label={t("lang.add.how")} className={styles.opts}>
        {option(
          "copy",
          <>
            <b>{t("lang.add.copy")}</b>
            <span className={styles.selb}>{from}</span>
          </>,
          t("lang.add.copyBody"),
        )}
        {option("empty", <b>{t("lang.add.empty")}</b>, t("lang.add.emptyBody"))}
      </div>
    </Modal>
  );
}
