import type { KeyboardEvent, ReactNode } from "react";
import { useRef } from "react";
import styles from "./Segmented.module.css";

export interface SegmentedOption {
  value: string;
  label: string;
  disabled?: boolean;
  // Shown instead of the label, which then names the option for assistive tech and the tooltip.
  icon?: ReactNode;
}

export interface SegmentedProps {
  label: string;
  options: SegmentedOption[];
  value: string;
  onChange: (value: string) => void;
  // JSON pointer of the value, on the option Tab reaches (a checklist "Go to" focuses it).
  pointer?: string;
  // Added to the group after its own class (a screen's local sizes).
  className?: string;
}

// Radio group with roving tabindex: arrows move and select, Tab leaves the group. With nothing selected Tab reaches
// the first option that is not disabled.
export function Segmented({ label, options, value, onChange, pointer, className }: SegmentedProps) {
  const refs = useRef<(HTMLButtonElement | null)[]>([]);
  const selectedAt = options.findIndex((o) => o.value === value && !o.disabled);
  const tabbable = selectedAt >= 0 ? selectedAt : options.findIndex((o) => !o.disabled);

  function onKeyDown(e: KeyboardEvent, index: number) {
    const step = e.key === "ArrowRight" || e.key === "ArrowDown" ? 1 : e.key === "ArrowLeft" || e.key === "ArrowUp" ? -1 : 0;
    if (step === 0) return;
    e.preventDefault();
    for (let n = 1; n <= options.length; n++) {
      const next = (index + step * n + options.length * n) % options.length;
      const option = options[next];
      if (option && !option.disabled) {
        onChange(option.value);
        refs.current[next]?.focus();
        return;
      }
    }
  }

  return (
    <div role="radiogroup" aria-label={label} className={[styles.group, className].filter(Boolean).join(" ")}>
      {options.map((o, i) => {
        const selected = o.value === value;
        return (
          <button
            key={o.value}
            ref={(el) => {
              refs.current[i] = el;
            }}
            type="button"
            role="radio"
            aria-checked={selected}
            tabIndex={i === tabbable ? 0 : -1}
            data-pointer={i === tabbable ? pointer : undefined}
            disabled={o.disabled}
            className={o.icon ? `${styles.option} ${styles.iconOption}` : styles.option}
            aria-label={o.icon ? o.label : undefined}
            title={o.icon ? o.label : undefined}
            onClick={() => onChange(o.value)}
            onKeyDown={(e) => onKeyDown(e, i)}
          >
            {o.icon ?? o.label}
          </button>
        );
      })}
    </div>
  );
}
