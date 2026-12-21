import { ChevronDown } from "lucide-react";
import type { SelectHTMLAttributes } from "react";
import { t } from "../i18n/t";
import { Field } from "./Field";
import control from "./control.module.css";
import styles from "./Select.module.css";

export interface SelectOption {
  value: string;
  label: string;
  disabled?: boolean;
}

export interface SelectProps
  extends Omit<SelectHTMLAttributes<HTMLSelectElement>, "id" | "className" | "onChange" | "value"> {
  label: string;
  options: SelectOption[];
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  hint?: string;
  error?: string;
}

// Native select: free keyboard and screen-reader behaviour, styled to the design.
export function Select({ label, options, value, onChange, placeholder, hint, error, required, ...rest }: SelectProps) {
  return (
    <Field label={label} hint={hint} error={error} required={required}>
      {(c) => (
        <span className={styles.wrap}>
          <select {...rest} {...c} value={value} onChange={(e) => onChange(e.target.value)} className={`${control.control} ${styles.select}`}>
            <option value="" disabled={required}>
              {placeholder ?? t("ui.select.placeholder")}
            </option>
            {options.map((o) => (
              <option key={o.value} value={o.value} disabled={o.disabled}>
                {o.label}
              </option>
            ))}
          </select>
          <ChevronDown className={styles.chevron} size={16} aria-hidden="true" />
        </span>
      )}
    </Field>
  );
}
