import { useQueries } from "@tanstack/react-query";
import { useState } from "react";
import type { DocRef } from "../../forms/inline/spans";
import { t } from "../../i18n/t";
import { useShell } from "../../shell/context";
import { Button, Modal, TextField } from "../../ui";
import { entriesQuery } from "../useEntry";
import styles from "./canvas.module.css";

const MAX_RESULTS = 20;

export interface DocrefPickerProps {
  open: boolean;
  // The document the selection links to now, if any: the dialog then offers to remove the link.
  current?: DocRef;
  onClose: () => void;
  // title: the entry's, for showing the pick before it is saved.
  onPick: (ref: DocRef, title: string) => void;
  onRemove: () => void;
  // The dialog's title; "Link to a page" by default.
  title?: string;
}

// "Link to a page": search the site's entries by title; the link stores the content type and the document id.
export function DocrefPicker({ open, title, ...rest }: DocrefPickerProps) {
  return (
    <Modal open={open} title={title ?? t("editor.docref.title")} onClose={rest.onClose}>
      <PickerBody {...rest} />
    </Modal>
  );
}

// Mounted only while the dialog is open, so the search starts empty each time.
function PickerBody({ current, onClose, onPick, onRemove }: Omit<DocrefPickerProps, "open">) {
  const { site, manifest } = useShell();
  const [query, setQuery] = useState("");
  const types = Object.keys(manifest.collections);
  const lists = useQueries({ queries: types.map((type) => entriesQuery(site.id, type)) });
  const loading = lists.some((l) => l.isPending);
  const q = query.trim().toLowerCase();
  const found = types
    .flatMap((type, i) => (lists[i]?.data ?? []).map((entry) => ({ type, entry })))
    .filter(({ entry }) => q === "" || entry.title.toLowerCase().includes(q))
    .slice(0, MAX_RESULTS);

  return (
    <div className={styles.picker}>
      <TextField label={t("editor.docref.search")} value={query} onChange={(e) => setQuery(e.target.value)} />
      {loading ? (
        <p className={styles.pickerNote}>{t("ui.loading")}</p>
      ) : found.length === 0 ? (
        <p className={styles.pickerNote}>{t("editor.docref.none")}</p>
      ) : (
        <ul className={styles.pickerList} aria-label={t("editor.docref.results")}>
          {found.map(({ type, entry }) => {
            const isCurrent = current?.type === type && current.doc === entry.docId;
            return (
              <li key={`${type}:${entry.docId}`}>
                <button type="button" className={styles.pickerItem} aria-current={isCurrent || undefined} onClick={() => onPick({ type, doc: entry.docId }, entry.title)}>
                  <span>{entry.title || t("list.untitled")}</span>
                  <span className={styles.pickerMeta}>
                    {manifest.collections[type]?.label}
                    {entry.slug && ` · /${entry.slug}`}
                  </span>
                </button>
              </li>
            );
          })}
        </ul>
      )}
      <div className={styles.pickerActions}>
        {current && (
          <Button variant="ghost" onClick={onRemove}>
            {t("forms.link.remove")}
          </Button>
        )}
        <Button onClick={onClose}>{t("ui.cancel")}</Button>
      </div>
    </div>
  );
}
