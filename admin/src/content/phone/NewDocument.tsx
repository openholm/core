import type { ReactNode } from "react";
import { useId } from "react";
import { t, tOr } from "../../i18n/t";
import { Button, InlineAlert } from "../../ui";
import controls from "../../ui/control.module.css";
import { Field } from "../../ui/Field";
import type { StarterDef } from "../draft";
import { LayerScreen } from "./LayerScreen";
import styles from "./new.module.css";

export interface NewDocumentProps {
  // "New page".
  heading: string;
  onBack: () => void;
  // The save state, when there is something to tell (no connection, a failed save).
  status?: ReactNode;
  // What to know before starting, e.g. the language.
  notice?: string;
  // Problems that belong to neither field.
  problems: string[];
  title: string;
  titlePointer: string;
  titleError?: string;
  onTitle: (title: string) => void;
  slug: string;
  // What the address starts with, shown in front of the URL.
  slugPrefix: string;
  slugError?: string;
  onSlug: (slug: string) => void;
  // Empty: nothing to start from.
  starters: StarterDef[];
  // The chosen starter's id; null: the empty page.
  starter: string | null;
  onStarter: (id: string | null) => void;
  creating: boolean;
  onCreate: () => void;
}

// The first screen of a new document on a phone: only what a draft needs. Create saves it at once, so nothing is lost
// when the phone switches apps.
export function NewDocument(p: NewDocumentProps) {
  const id = useId();
  const choice = (key: string | null, label: string) => (
    <label key={key ?? ""} className={styles.choice}>
      <input type="radio" name={id} checked={p.starter === key} onChange={() => p.onStarter(key)} />
      {label}
    </label>
  );
  return (
    <LayerScreen title={p.heading} status={p.status} onBack={p.onBack}>
      <form
        className={styles.form}
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          p.onCreate();
        }}
      >
        {p.notice && <InlineAlert tone="info">{p.notice}</InlineAlert>}
        {p.problems.length > 0 && <InlineAlert tone="error">{p.problems.join(" ")}</InlineAlert>}
        <Field label={t("editor.title.label")} error={p.titleError}>
          {(c) => <input type="text" {...c} aria-required className={controls.control} data-pointer={p.titlePointer} value={p.title} onChange={(e) => p.onTitle(e.target.value)} />}
        </Field>
        <Field label={t("doc.url")} error={p.slugError}>
          {(c) => (
            <span className={styles.url}>
              <span className={styles.prefix} aria-hidden="true">
                {p.slugPrefix}
              </span>
              <input
                type="text"
                {...c}
                aria-required
                autoCapitalize="none"
                autoCorrect="off"
                spellCheck={false}
                className={controls.control}
                data-pointer="/slug"
                value={p.slug}
                onChange={(e) => p.onSlug(e.target.value)}
              />
            </span>
          )}
        </Field>
        {p.starters.length > 0 && (
          <fieldset className={styles.choices} disabled={p.creating}>
            <legend>{t("editor.phone.startFrom")}</legend>
            {choice(null, t("editor.phone.emptyDocument"))}
            {p.starters.map((s) => choice(s.id, tOr(s.label, s.label)))}
          </fieldset>
        )}
        <Button type="submit" variant="primary" loading={p.creating} className={styles.create}>
          {t("editor.phone.create")}
        </Button>
      </form>
    </LayerScreen>
  );
}
