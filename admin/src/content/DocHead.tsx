import { Lock } from "lucide-react";
import type { ChangeEvent, KeyboardEvent } from "react";
import { useId, useLayoutEffect, useRef } from "react";
import type { FieldErrors } from "../forms/SchemaForm";
import { t } from "../i18n/t";
import styles from "./DocHead.module.css";
import type { LeadField } from "./draft";

export interface DocHeadProps {
  host: string;
  // The entry's public address by its draft slug ("/uk/blog/hello"); null when its entries have none.
  address: string | null;
  // The address is locked while the page is live.
  live: boolean;
  fields: Record<string, unknown>;
  titleField: string;
  // What the entry is ("Page"), from the collection's labels.
  kind: string;
  // The field edited as the lead under the title (`description`, a post's summary); null for none.
  lead: LeadField | null;
  onFields: (fields: Record<string, unknown>) => void;
  errors: FieldErrors;
  readOnly: boolean;
  // Split: only the heading, at 32/40; the meta line and the lead stay in Edit.
  compact: boolean;
  // The lead in Split too: it was clicked in the preview.
  showLead: boolean;
}

const text = (v: unknown) => (typeof v === "string" ? v : "");

// A textarea that grows with its text, holds one line of content (no line breaks) and wraps like the heading it is.
function Line({ className, label, hint, placeholder, value, error, pointer, readOnly, onChange }: {
  className: string | undefined;
  label: string;
  // What the field is for, as the tooltip.
  hint: string;
  placeholder: string;
  value: string;
  error?: string | undefined;
  pointer: string;
  readOnly: boolean;
  onChange: (v: string) => void;
}) {
  const ref = useRef<HTMLTextAreaElement>(null);
  const errorId = useId();
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    if (el.scrollHeight > 0) el.style.height = `${el.scrollHeight}px`;
  }, [value, className]);
  return (
    <>
      <textarea
        ref={ref}
        rows={1}
        aria-label={label}
        title={hint}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? errorId : undefined}
        data-pointer={pointer}
        placeholder={placeholder}
        className={className}
        value={value}
        disabled={readOnly}
        onKeyDown={(e: KeyboardEvent) => {
          if (e.key === "Enter") e.preventDefault();
        }}
        onChange={(e: ChangeEvent<HTMLTextAreaElement>) => onChange(e.target.value.replace(/[\r\n]+/g, " "))}
      />
      {error && (
        <p id={errorId} className={styles.error}>
          {error}
        </p>
      )}
    </>
  );
}

// The lead under the title: a page's description, a post's summary ("Add a summary (optional)").
function Lead(p: DocHeadProps & { lead: LeadField }) {
  const { name, label, placeholder, hint } = p.lead;
  const own = name === "description" && label === "";
  const pointer = `/fields/${name}`;
  return (
    <Line
      className={styles.lead}
      label={own ? t("editor.description.label") : label}
      hint={own ? t("editor.description.hint") : hint || label}
      placeholder={own ? t("editor.description.placeholder") : placeholder || label}
      value={text(p.fields[name])}
      error={p.errors[pointer]}
      pointer={pointer}
      readOnly={p.readOnly}
      onChange={(v) => p.onFields({ ...p.fields, [name]: v })}
    />
  );
}

// The top of the canvas: kind and address, the title as the heading, the description (or the field marked as the
// lead) under it.
// Each field carries its JSON pointer (data-pointer), so a checklist "Go to" finds it.
export function DocHead(p: DocHeadProps) {
  const titlePointer = `/fields/${p.titleField}`;
  return (
    <div className={p.compact ? `${styles.head} ${styles.headCompact}` : styles.head}>
      {!p.compact && (
        <div className={styles.meta}>
          <span>{p.kind}</span>
          {p.address !== null && <span aria-hidden="true">·</span>}
          {p.address !== null && <span className={styles.mono}>{`${p.host}${p.address}`}</span>}
          {p.address !== null && p.live && (
            <span role="img" aria-label={t("doc.address.locked")} title={t("doc.address.locked")} className={styles.lock}>
              <Lock size={12} aria-hidden="true" />
            </span>
          )}
        </div>
      )}
      <h1 className={styles.titleRow}>
        <Line
          className={p.compact ? `${styles.title} ${styles.compact}` : styles.title}
          label={t("editor.title.label")}
          hint={t("editor.title.hint")}
          placeholder={t("editor.title.placeholder")}
          value={text(p.fields[p.titleField])}
          error={p.errors[titlePointer]}
          pointer={titlePointer}
          readOnly={p.readOnly}
          onChange={(v) => p.onFields({ ...p.fields, [p.titleField]: v })}
        />
      </h1>
      {p.lead && (!p.compact || p.showLead) && <Lead {...p} lead={p.lead} />}
    </div>
  );
}
