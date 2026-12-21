import { useId } from "react";
import styles from "./Switch.module.css";

export interface SwitchProps {
  label: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
  // The accessible name when the visible label is the same on many rows ("seo on for this site").
  ariaLabel?: string;
  // Extra class for the row (layout and text size where the switch sits).
  className?: string;
  // Id of the element that says more about the switch (why it is locked).
  describedBy?: string;
}

// A switch takes effect at once (settings); inside forms use Checkbox.
export function Switch({ label, checked, onChange, disabled, ariaLabel, className, describedBy }: SwitchProps) {
  const labelId = useId();
  return (
    <div className={className ? `${styles.row} ${className}` : styles.row}>
      <button
        type="button"
        role="switch"
        aria-checked={checked}
        aria-labelledby={ariaLabel ? undefined : labelId}
        aria-label={ariaLabel}
        aria-describedby={describedBy}
        disabled={disabled}
        className={styles.track}
        onClick={() => onChange(!checked)}
      >
        <span className={styles.thumb} />
      </button>
      <span id={labelId} className={styles.label}>
        {label}
      </span>
    </div>
  );
}
