import type { ReactNode } from "react";
import { useEffect, useId, useState } from "react";
import control from "../ui/control.module.css";
import styles from "./drawer.module.css";

export interface AltRowProps {
  // The short label on the left: a language ("en-US") or "Credit".
  label: string;
  // A dot before the label: the text is there or missing (as in Where used and Default alt text).
  dot?: "full" | "none";
  // The input's accessible name: "Alt text · en-US".
  inputLabel: string;
  // The saved text.
  value: string;
  placeholder?: string;
  readOnly?: boolean;
  // Leaving the field (or Enter) with a changed text.
  onCommit?: (text: string) => void;
  // A change of it drops what was typed and shows the saved text again (after "reload").
  reset?: number;
  // Notes under the field.
  children?: ReactNode;
}

// One text of a file or of a use: a label column and a field that saves when left.
export function AltRow({ label, dot, inputLabel, value, placeholder, readOnly, onCommit, reset = 0, children }: AltRowProps) {
  const [draft, setDraft] = useState<string | null>(null);
  const noteId = useId();
  // A new saved text (its save came back, or the uses were read again) replaces what was typed.
  useEffect(() => setDraft(null), [value, reset]);

  function commit() {
    if (draft === null || readOnly) return;
    const text = draft.trim();
    if (text !== value.trim()) onCommit?.(text);
  }

  return (
    <div className={styles.altRow}>
      <span className={styles.lc}>
        {dot && <span className={`${styles.dot} ${dot === "full" ? styles.dotFull : styles.dotNone}`} aria-hidden="true" />}
        {label}
      </span>
      <div className={styles.field}>
        <input
          type="text"
          className={`${control.control} ${styles.input}`}
          aria-label={inputLabel}
          aria-describedby={children ? noteId : undefined}
          placeholder={placeholder}
          readOnly={readOnly}
          value={draft ?? value}
          onChange={(e) => setDraft(e.target.value)}
          onBlur={commit}
          onKeyDown={(e) => {
            if (e.key === "Enter") e.currentTarget.blur();
          }}
        />
        {children && (
          <div id={noteId} className={styles.notes}>
            {children}
          </div>
        )}
      </div>
    </div>
  );
}
