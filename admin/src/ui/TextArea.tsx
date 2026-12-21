import type { ChangeEvent, TextareaHTMLAttributes } from "react";
import { useState } from "react";
import { t } from "../i18n/t";
import { Field } from "./Field";
import control from "./control.module.css";
import styles from "./TextArea.module.css";

export interface TextAreaProps extends Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, "id" | "className"> {
  label: string;
  hint?: string;
  error?: string;
}

const charCount = (s: string) => Array.from(s).length;

export function TextArea({ label, hint, error, required, maxLength, onChange, value, defaultValue, ...rest }: TextAreaProps) {
  // A counter needs the length for both controlled and uncontrolled use. It counts characters (code points) as the
  // server does, so an emoji is one, not two UTF-16 units.
  const [own, setOwn] = useState(charCount(String(defaultValue ?? "")));
  const length = value !== undefined ? charCount(String(value)) : own;

  function handleChange(e: ChangeEvent<HTMLTextAreaElement>) {
    setOwn(charCount(e.target.value));
    onChange?.(e);
  }

  // The counter stays soft: typing past the limit is allowed, validation reports it.
  const counter =
    maxLength !== undefined ? (
      <span className={length > maxLength ? styles.over : styles.count}>
        {t("ui.textarea.count", { count: length, max: maxLength })}
      </span>
    ) : undefined;

  return (
    <Field label={label} hint={hint} error={error} required={required} aside={counter}>
      {(c) => (
        <textarea
          rows={3}
          {...rest}
          {...c}
          value={value}
          defaultValue={defaultValue}
          onChange={handleChange}
          className={`${control.control} ${styles.area}`}
        />
      )}
    </Field>
  );
}
