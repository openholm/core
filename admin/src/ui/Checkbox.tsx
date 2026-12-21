import { Check, Minus } from "lucide-react";
import { useEffect, useRef } from "react";
import styles from "./Checkbox.module.css";

export interface CheckboxProps {
  label: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
  indeterminate?: boolean;
  disabled?: boolean;
  // -1 takes it out of the tab order (a list that keeps the focus elsewhere).
  tabIndex?: number;
}

// Real input underneath (native keyboard and forms); the box is drawn beside it.
export function Checkbox({ label, checked, onChange, indeterminate = false, disabled, tabIndex }: CheckboxProps) {
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (ref.current) ref.current.indeterminate = indeterminate;
  }, [indeterminate]);

  return (
    <label className={styles.row}>
      <input
        ref={ref}
        type="checkbox"
        className={styles.input}
        checked={checked}
        disabled={disabled}
        tabIndex={tabIndex}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span className={styles.box} aria-hidden="true">
        {indeterminate ? <Minus size={12} strokeWidth={3} /> : checked ? <Check size={12} strokeWidth={3} /> : null}
      </span>
      <span className={styles.label}>{label}</span>
    </label>
  );
}
