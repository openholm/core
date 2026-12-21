import { X } from "lucide-react";
import { useRef, useState } from "react";
import { t } from "../i18n/t";
import { Field } from "../ui";
import styles from "./TagsField.module.css";

export interface TagsFieldProps {
  label: string;
  hint?: string;
  error?: string;
  required: boolean;
  value: unknown;
  // undefined removes the value; an emptied list is reported as [] (the form drops an optional one).
  onChange: (value: unknown) => void;
  pointer: string;
  // From the schema: the most items and the longest item (in characters).
  maxItems?: number;
  maxLength?: number;
}

// "x-openholm-widget": "tags" (a list of short strings): chips with a remove button and a text input. Enter or a comma
// adds the typed text, Backspace on an empty input removes the last chip. A tag already in the list (compared as
// written) is not added twice. The list limits show as a message at once; the typed text stays for the author to fix.
export function TagsField({ label, hint, error, required, value, onChange, pointer, maxItems, maxLength }: TagsFieldProps) {
  const tags = Array.isArray(value) ? value.filter((v): v is string => typeof v === "string") : [];
  const [draft, setDraft] = useState("");
  const [problem, setProblem] = useState<string>();
  const input = useRef<HTMLInputElement>(null);

  // Adds the texts in order; stops at the first one that cannot be added and says why. Returns how many texts
  // were dealt with (blank ones too), so the caller keeps the rest in the input.
  const add = (texts: string[]): number => {
    const next = [...tags];
    let message: string | undefined;
    let done = 0;
    for (const raw of texts) {
      const text = raw.trim();
      if (text === "") {
        done++;
        continue;
      }
      if (next.includes(text)) message = t("forms.tags.duplicate", { tag: text });
      else if (maxLength !== undefined && [...text].length > maxLength) message = t("forms.error.maxLength", { max: maxLength });
      else if (maxItems !== undefined && next.length >= maxItems) message = t("forms.error.maxItems", { max: maxItems });
      else {
        next.push(text);
        done++;
        continue;
      }
      break;
    }
    if (next.length !== tags.length) onChange(next);
    setProblem(message);
    return done;
  };

  const edit = (text: string) => {
    setProblem(undefined);
    if (!text.includes(",")) {
      setDraft(text);
      return;
    }
    // A comma ends a tag, also inside pasted text; what follows the last comma stays in the input.
    const parts = text.split(",");
    const rest = parts.pop() ?? "";
    setDraft([...parts.slice(add(parts)), rest].join(","));
  };

  const shown = problem ?? error;
  return (
    <Field label={label} hint={hint} error={shown} required={required}>
      {(c) => (
        <div
          className={[styles.box, tags.length === 0 ? styles.empty : "", shown ? styles.invalid : ""].filter(Boolean).join(" ")}
          onClick={(e) => {
            if (e.target === e.currentTarget) input.current?.focus();
          }}
        >
          {tags.map((tag) => (
            <span key={tag} className={styles.tag}>
              {tag}
              <button
                type="button"
                className={styles.remove}
                aria-label={t("forms.tags.remove", { tag })}
                onClick={() => {
                  setProblem(undefined);
                  onChange(tags.filter((x) => x !== tag));
                  input.current?.focus();
                }}
              >
                <X size={14} aria-hidden="true" />
              </button>
            </span>
          ))}
          <input
            {...c}
            ref={input}
            type="text"
            className={styles.input}
            data-pointer={pointer}
            placeholder={tags.length === 0 ? t("forms.tags.placeholder") : undefined}
            value={draft}
            onChange={(e) => edit(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                // Enter adds the tag; it never submits the surrounding form.
                e.preventDefault();
                if (add([draft]) === 1) setDraft("");
              } else if (e.key === "Backspace" && draft === "" && tags.length > 0) {
                setProblem(undefined);
                onChange(tags.slice(0, -1));
              }
            }}
            onBlur={() => {
              // A tag left typed is not lost on save.
              if (draft.trim() !== "" && add([draft]) === 1) setDraft("");
            }}
          />
        </div>
      )}
    </Field>
  );
}
