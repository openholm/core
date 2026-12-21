import { ChevronDown, ChevronUp } from "lucide-react";
import type { InputHTMLAttributes, ReactNode } from "react";
import { useId, useState } from "react";
import styles from "./Combobox.module.css";
import control from "./control.module.css";
import { Field } from "./Field";

export interface ComboboxProps extends Omit<InputHTMLAttributes<HTMLInputElement>, "id" | "className" | "onChange" | "value"> {
  label: string;
  // The values to pick from, in the order shown.
  options: string[];
  value: string;
  onChange: (value: string) => void;
  // The line shown when nothing matches the typed text.
  nothing: (query: string) => string;
  hint?: string;
  error?: string;
}

// Spaces count as underscores ("new york" finds America/New_York); case does not matter.
const fold = (s: string) => s.toLowerCase().replaceAll(" ", "_");

// The option with the matched part marked.
function marked(option: string, query: string): ReactNode {
  const at = query === "" ? -1 : fold(option).indexOf(fold(query));
  if (at < 0) return option;
  return (
    <>
      {option.slice(0, at)}
      <mark className={styles.mark}>{option.slice(at, at + query.length)}</mark>
      {option.slice(at + query.length)}
    </>
  );
}

// A searchable select: typing filters the list (any part of the value), ↑↓ move, Enter picks,
// Esc closes and keeps the old value; leaving the field without picking keeps it too.
export function Combobox({ label, options, value, onChange, nothing, hint, error, required, disabled, ...rest }: ComboboxProps) {
  const uid = useId();
  const listId = `${uid}-list`;
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState<string | null>(null);
  const [active, setActive] = useState(0);

  const shown = query === null ? options : options.filter((o) => fold(o).includes(fold(query)));
  const at = Math.min(active, shown.length - 1);
  const optionId = (i: number) => `${uid}-opt-${i}`;

  function show(next: boolean) {
    setOpen(next);
    if (next) setActive(Math.max(0, query === null ? options.indexOf(value) : 0));
  }
  function close() {
    setOpen(false);
    setQuery(null);
  }
  function pick(v: string) {
    onChange(v);
    close();
  }
  function move(by: number) {
    if (!open) return show(true);
    if (shown.length === 0) return;
    const next = (at + by + shown.length) % shown.length;
    setActive(next);
    document.getElementById(optionId(next))?.scrollIntoView?.({ block: "nearest" });
  }

  return (
    <Field label={label} hint={hint} error={error} required={required}>
      {(c) => (
        <span className={styles.wrap}>
          <input
            {...rest}
            {...c}
            type="text"
            role="combobox"
            aria-expanded={open}
            aria-controls={listId}
            aria-autocomplete="list"
            aria-activedescendant={open && at >= 0 ? optionId(at) : undefined}
            autoComplete="off"
            spellCheck={false}
            disabled={disabled}
            className={`${control.control} ${styles.input}`}
            value={query ?? value}
            onChange={(e) => {
              setQuery(e.target.value);
              setActive(0);
              setOpen(true);
            }}
            onClick={() => show(!open)}
            onBlur={close}
            onKeyDown={(e) => {
              switch (e.key) {
                case "ArrowDown":
                  e.preventDefault();
                  move(1);
                  break;
                case "ArrowUp":
                  e.preventDefault();
                  move(-1);
                  break;
                case "Enter": {
                  const v = open ? shown[at] : undefined;
                  if (v === undefined) return;
                  e.preventDefault();
                  pick(v);
                  break;
                }
                case "Escape":
                  if (!open && query === null) return;
                  e.preventDefault();
                  close();
                  break;
              }
            }}
          />
          {open ? <ChevronUp className={styles.chevron} size={16} aria-hidden="true" /> : <ChevronDown className={styles.chevron} size={16} aria-hidden="true" />}
          {open && (
            <div id={listId} role="listbox" aria-label={label} className={styles.menu}>
              {shown.length === 0 && <p className={styles.nothing}>{nothing(query ?? "")}</p>}
              {shown.map((o, i) => (
                <div
                  key={o}
                  id={optionId(i)}
                  role="option"
                  aria-selected={o === value}
                  className={`${styles.option} ${i === at ? styles.active : ""}`}
                  // Keep the focus in the input, so blur does not close the list before the pick.
                  onMouseDown={(e) => e.preventDefault()}
                  onMouseEnter={() => setActive(i)}
                  onClick={() => pick(o)}
                >
                  {marked(o, query ?? "")}
                </div>
              ))}
            </div>
          )}
        </span>
      )}
    </Field>
  );
}
