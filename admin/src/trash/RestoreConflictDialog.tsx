import { useRef, useState } from "react";
import { addressOf, headOf, prefixOf } from "../content/address";
import type { UrlMode } from "../content/address";
import { t } from "../i18n/t";
import { Button, InlineAlert, Modal, TextField } from "../ui";
import type { TrashResult } from "./api";
import styles from "./trash.module.css";

export interface RestoreConflictDialogProps {
  title: string;
  // The refusal that opened the dialog: addresses taken (each with a proposed one), or languages taken again.
  result: TrashResult;
  // The row's languages as the trash lists them: their addresses there, for the address taken.
  entries?: { id: string; slug: string; address?: string }[];
  defaultLocale: string;
  // How the site writes the language in addresses.
  urlMode?: UrlMode;
  busy: boolean;
  // The last answer to the addresses sent: the refusal of each by entry id, and what belongs to no address.
  errors: Record<string, string>;
  message: string;
  onRestore: (slugs: Record<string, string>) => void;
  onClose: () => void;
}

// A restore conflict: the address of a language of the row is used by another page now, so it comes back with a new one
// the person may edit; the row restores with all of them or not at all. A language of the row that the document has
// again is not fixable here: the dialog says which, and has no restore button.
export function RestoreConflictDialog({ title, result, entries = [], defaultLocale, urlMode, busy, errors, message, onRestore, onClose }: RestoreConflictDialogProps) {
  // The public address of a slug taken: the entry's address in the trash with that slug, else the old guess.
  const addressAt = (x: { entryId: string; locale: string; slug: string }) => {
    const e = entries.find((y) => y.id === x.entryId);
    if (e?.address) return headOf(e.address, e.slug) === null ? e.address : `${headOf(e.address, e.slug)}${x.slug}`;
    return addressOf(x.slug, prefixOf(x.locale, defaultLocale, urlMode));
  };
  const taken = result.taken ?? [];
  const locales = result.localesTaken ?? [];
  const [slugs, setSlugs] = useState<Record<string, string>>(() => Object.fromEntries(taken.map((x) => [x.entryId, x.proposed])));
  const cancel = useRef<HTMLButtonElement>(null);
  const blocked = locales.length > 0;

  return (
    <Modal
      open
      title={t("trash.conflict.title", { title })}
      onClose={onClose}
      initialFocus={blocked ? cancel : undefined}
      footer={
        <>
          <Button ref={cancel} onClick={onClose}>
            {t("ui.cancel")}
          </Button>
          {!blocked && (
            <Button variant="primary" loading={busy} onClick={() => onRestore(slugs)}>
              {t("trash.conflict.confirm")}
            </Button>
          )}
        </>
      }
    >
      {blocked ? (
        <p className={styles.dialogText}>{t("trash.conflict.locales", { locale: locales.join(", ") })}</p>
      ) : (
        <div className={styles.dialogBody}>
          <p className={styles.dialogText}>{t("trash.conflict.body")}</p>
          {message && <InlineAlert tone="error">{message}</InlineAlert>}
          {taken.map((x) => (
            <TextField
              key={x.entryId}
              label={t("trash.conflict.url", { locale: x.locale })}
              hint={t("trash.conflict.taken", { address: addressAt(x) })}
              error={errors[x.entryId]}
              value={slugs[x.entryId] ?? ""}
              spellCheck={false}
              autoComplete="off"
              onChange={(e) => setSlugs((cur) => ({ ...cur, [x.entryId]: e.target.value }))}
            />
          ))}
          <p className={styles.help}>{t("trash.conflict.help")}</p>
        </div>
      )}
    </Modal>
  );
}
