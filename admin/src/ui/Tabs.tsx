import type { KeyboardEvent, ReactNode } from "react";
import { useId, useRef } from "react";
import styles from "./Tabs.module.css";

export interface TabItem {
  id: string;
  label: string;
  count?: number;
  disabled?: boolean;
  content: ReactNode;
}

export interface TabsProps {
  label: string;
  items: TabItem[];
  value: string;
  onChange: (id: string) => void;
}

// In-page tabs: arrows (and Home/End) move and activate. Every panel is rendered (inactive ones hidden) so aria-controls always resolves.
export function Tabs({ label, items, value, onChange }: TabsProps) {
  const uid = useId();
  const refs = useRef<(HTMLButtonElement | null)[]>([]);

  function onKeyDown(e: KeyboardEvent, index: number) {
    let next = -1;
    const enabled = items.map((i, n) => (i.disabled ? -1 : n)).filter((n) => n >= 0);
    const at = enabled.indexOf(index);
    if (e.key === "ArrowRight") next = enabled[(at + 1) % enabled.length] ?? -1;
    else if (e.key === "ArrowLeft") next = enabled[(at - 1 + enabled.length) % enabled.length] ?? -1;
    else if (e.key === "Home") next = enabled[0] ?? -1;
    else if (e.key === "End") next = enabled[enabled.length - 1] ?? -1;
    else return;
    e.preventDefault();
    const item = items[next];
    if (item) {
      onChange(item.id);
      refs.current[next]?.focus();
    }
  }

  return (
    <div>
      <div role="tablist" aria-label={label} className={styles.list}>
        {items.map((item, i) => {
          const selected = item.id === value;
          return (
            <button
              key={item.id}
              ref={(el) => {
                refs.current[i] = el;
              }}
              id={`${uid}-tab-${item.id}`}
              type="button"
              role="tab"
              aria-selected={selected}
              aria-controls={`${uid}-panel-${item.id}`}
              tabIndex={selected ? 0 : -1}
              disabled={item.disabled}
              className={styles.tab}
              onClick={() => onChange(item.id)}
              onKeyDown={(e) => onKeyDown(e, i)}
            >
              {item.label}
              {item.count !== undefined && <span className={styles.count}>{item.count}</span>}
            </button>
          );
        })}
      </div>
      {items.map((item) => (
        <div
          key={item.id}
          role="tabpanel"
          id={`${uid}-panel-${item.id}`}
          aria-labelledby={`${uid}-tab-${item.id}`}
          hidden={item.id !== value}
          className={styles.panel}
        >
          {item.content}
        </div>
      ))}
    </div>
  );
}
