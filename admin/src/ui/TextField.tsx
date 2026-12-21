import type { InputHTMLAttributes } from "react";
import { Field } from "./Field";
import control from "./control.module.css";

export interface TextFieldProps extends Omit<InputHTMLAttributes<HTMLInputElement>, "id" | "className"> {
  label: string;
  hint?: string;
  error?: string;
}

export function TextField({ label, hint, error, required, ...rest }: TextFieldProps) {
  return (
    <Field label={label} hint={hint} error={error} required={required}>
      {(c) => <input type="text" {...rest} {...c} className={control.control} />}
    </Field>
  );
}
