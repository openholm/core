import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { InlineAlert, Select, useToast } from "../ui";
import { Section } from "../content/DocPanel";
import { itemVars } from "../content/labels";
import styles from "../content/MenuPanel.module.css";
import type { PanelState } from "../content/usePanel";
import type { TreeTerm } from "./api";
import { moveError, useMoveTerm, useVocabularyTree, vocabOf } from "./api";

// The terms doc may go under: all but doc itself and the terms below it, in tree order.
export function parentChoices(terms: TreeTerm[], doc: string): TreeTerm[] {
  const out: TreeTerm[] = [];
  let skipBelow = -1;
  for (const x of terms) {
    if (skipBelow >= 0 && x.depth > skipBelow) continue;
    skipBelow = -1;
    if (x.doc === doc) {
      skipBelow = x.depth;
      continue;
    }
    out.push(x);
  }
  return out;
}

export interface TermParentPanelProps {
  // The vocabulary's content type ("taxonomy.blog_categories").
  type: string;
  // The term's document id.
  doc: string;
  // The entry's language: titles are read in it.
  locale: string;
  state: PanelState;
  // After a move: the term's address follows its new parent in nested mode, so the editor reads it again.
  onMoved?: () => void;
}

// "Parent" of a term in a tree vocabulary, a Document panel section like Menu.
// The tree has no drafts: a change goes live at once, outside the entry's draft, like a drag in the term list.
export function TermParentPanel({ type, doc, locale, state, onMoved }: TermParentPanelProps) {
  const { site, manifest } = useShell();
  const collection = manifest.collections[type]!;
  const vocab = vocabOf(type);
  const tree = useVocabularyTree(site.id, vocab, locale);
  const move = useMoveTerm(site.id, vocab);
  const toast = useToast();
  const terms = tree.data?.terms ?? [];
  const term = terms.find((x) => x.doc === doc);
  const parent = term ? terms.find((x) => x.doc === term.parent) : undefined;
  // Moving needs Edit and Publish of the vocabulary (the server checks both).
  const canMove = collection.perms.edit && (tree.data?.vocabulary.publish ?? false);

  async function change(next: string) {
    try {
      await move.mutateAsync({ doc, parent: next });
      toast.push({ message: t("doc.parent.changed"), tone: "success" });
      onMoved?.();
    } catch (err) {
      toast.push({ message: moveError(err, itemVars(collection)), tone: "error" });
    }
  }

  const meta = term && <span className={styles.meta}>{parent ? parent.title : t("doc.parent.top")}</span>;
  return (
    <Section id="parent" title={t("doc.parent")} meta={meta} state={state}>
      {tree.isError && <InlineAlert tone="error">{t("doc.parent.loadFailed")}</InlineAlert>}
      {term && (
        <div className={styles.form}>
          <Select
            label={t("doc.parent")}
            placeholder={t("doc.parent.top")}
            options={parentChoices(terms, doc).map((x) => ({ value: x.doc, label: `${"— ".repeat(x.depth)}${x.title || t("list.untitled")}` }))}
            value={term.parent}
            disabled={!canMove || move.isPending}
            onChange={(v) => void change(v)}
          />
          <p className={styles.note}>{canMove ? t("doc.parent.note") : t("doc.parent.readOnly")}</p>
        </div>
      )}
    </Section>
  );
}
