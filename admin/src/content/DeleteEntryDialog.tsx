import type { ReactNode } from "react";
import { useRef, useState } from "react";
import { t } from "../i18n/t";
import type { Manifest } from "../shell/context";
import { Button, Modal, StatusPill } from "../ui";
import opt from "./AddTranslationDialog.module.css";
import styles from "./DeleteEntryDialog.module.css";
import { itemVars, pluralText } from "./labels";
import type { Entry } from "./useEntry";
import { pillOf } from "./useEntry";

type Scope = "all" | "one";
type Collection = Manifest["collections"][string];

export interface DeleteEntryDialogProps {
  // The entry the delete was asked on, with the languages of its document.
  entry: Pick<Entry, "locale" | "languages">;
  title: string;
  // The line telling where the terms right under it go (a term of a tree vocabulary: moving the whole document lifts
  // them to its parent, liftText); "" when nothing moves.
  lift?: string;
  onClose: () => void;
  onDelete: (all: boolean) => Promise<void>;
}

// The languages of a document that exist (not "missing").
export function existingLanguages(entry: Pick<Entry, "languages">) {
  return (entry.languages ?? []).filter((l) => l.id !== "" && l.status !== "missing");
}

// Whether moving the entry to the trash asks first: a document in several languages (which to move), or one with a
// live language. A single draft goes at once, with a toast that undoes it.
export function needsConfirm(entry: Pick<Entry, "status" | "languages">): boolean {
  const langs = existingLanguages(entry);
  return langs.length > 1 || entry.status === "published" || langs.some((l) => l.status === "published");
}

// Whether the move trashes a live entry: that language's own, or any language of the document (all). Undo is
// offered only when nothing live goes (live items ask first, drafts get the toast with Undo).
export function trashesLive(entry: Pick<Entry, "status" | "languages">, all: boolean): boolean {
  if (entry.status === "published") return true;
  return all && existingLanguages(entry).some((l) => l.status === "published");
}

// The line telling where the children of a term go when it moves to the trash, named by the vocabulary's labels
// (singular for one, plural for more; the collection's own label without them).
export function liftText(n: number, collection: Pick<Collection, "label" | "labels">): string {
  if (n === 1) return t("delete.liftOne", { item: itemVars(collection).item });
  return t("delete.lift", { n, items: pluralText(collection).toLowerCase() });
}

// Move a document to the trash in every language, or one language of it (scope choice: "uk-UA only" / "All
// languages"). All is the default; the list names each language and its status, so nothing goes unseen.
export function DeleteEntryDialog({ entry, title, lift = "", onClose, onDelete }: DeleteEntryDialogProps) {
  const [scope, setScope] = useState<Scope>("all");
  const [busy, setBusy] = useState(false);
  const cancel = useRef<HTMLButtonElement>(null);
  const langs = existingLanguages(entry);
  const others = langs.filter((l) => l.locale !== entry.locale).map((l) => l.locale);

  async function run() {
    setBusy(true);
    try {
      await onDelete(scope === "all");
    } finally {
      setBusy(false);
    }
  }

  const option = (value: Scope, head: ReactNode, body: ReactNode) => (
    <button type="button" role="radio" aria-checked={scope === value} className={`${opt.opt} ${scope === value ? opt.on : ""}`} onClick={() => setScope(value)}>
      <span aria-hidden="true" className={`${opt.radio} ${scope === value ? opt.radioOn : ""}`} />
      <span className={opt.optText}>
        <span className={opt.optHead}>{head}</span>
        <span className={opt.od}>{body}</span>
      </span>
    </button>
  );

  return (
    <Modal
      open
      title={t("delete.title", { title })}
      onClose={onClose}
      initialFocus={cancel}
      footer={
        <>
          <Button ref={cancel} onClick={onClose}>
            {t("ui.cancel")}
          </Button>
          <Button variant="danger" loading={busy} onClick={() => void run()}>
            {scope === "all" ? t("delete.all.confirm", { n: langs.length }) : t("delete.one.confirm", { locale: entry.locale })}
          </Button>
        </>
      }
    >
      <p className={opt.md}>{t("delete.body")}</p>
      {/* One language leaves the tree as it is. */}
      {lift !== "" && scope === "all" && <p className={opt.md}>{lift}</p>}
      <div role="radiogroup" aria-label={t("delete.scope")} className={opt.opts}>
        {option(
          "all",
          <b>{t("delete.all", { n: langs.length })}</b>,
          <span className={styles.langs}>
            {langs.map((l) => (
              <span key={l.locale} className={styles.lang}>
                <span className={styles.code}>{l.locale}</span>
                <StatusPill status={pillOf(l)} size="sm" />
              </span>
            ))}
          </span>,
        )}
        {option("one", <b>{t("delete.one", { locale: entry.locale })}</b>, t("delete.one.body", { others: others.join(", ") }))}
      </div>
    </Modal>
  );
}
