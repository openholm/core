import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-react";
import type { ReactNode } from "react";
import { t } from "../i18n/t";
import { Button, IconButton } from "./Button";
import styles from "./Repeater.module.css";

export interface RepeaterProps<T> {
  items: T[];
  getKey: (item: T) => string | number;
  // Short name of an item, used in the aria labels of its buttons.
  getLabel: (item: T, index: number) => string;
  renderItem: (item: T, index: number) => ReactNode;
  onChange: (items: T[]) => void;
  onAdd: () => void;
  addLabel: string;
  max?: number;
  // Shown instead of the list when there are no items.
  empty?: ReactNode;
}

function move<T>(items: T[], from: number, to: number): T[] {
  const next = items.slice();
  const [item] = next.splice(from, 1);
  if (item !== undefined) next.splice(to, 0, item);
  return next;
}

// Controlled list of rows; reordering is by buttons, so it needs no pointer drag.
export function Repeater<T>({ items, getKey, getLabel, renderItem, onChange, onAdd, addLabel, max, empty }: RepeaterProps<T>) {
  const full = max !== undefined && items.length >= max;
  return (
    <div className={styles.repeater}>
      {items.length === 0 && empty}
      {items.length > 0 && (
        <ul className={styles.list}>
          {items.map((item, i) => {
            const name = getLabel(item, i);
            return (
              <li key={getKey(item)} className={styles.row}>
                <div className={styles.body}>{renderItem(item, i)}</div>
                <div className={styles.actions}>
                  <IconButton
                    label={t("ui.repeater.moveUp", { item: name })}
                    icon={<ArrowUp size={16} />}
                    disabled={i === 0}
                    onClick={() => onChange(move(items, i, i - 1))}
                  />
                  <IconButton
                    label={t("ui.repeater.moveDown", { item: name })}
                    icon={<ArrowDown size={16} />}
                    disabled={i === items.length - 1}
                    onClick={() => onChange(move(items, i, i + 1))}
                  />
                  <IconButton
                    label={t("ui.repeater.delete", { item: name })}
                    icon={<Trash2 size={16} />}
                    onClick={() => onChange(items.filter((_, n) => n !== i))}
                  />
                </div>
              </li>
            );
          })}
        </ul>
      )}
      <div className={styles.footer}>
        <Button icon={<Plus size={16} />} disabled={full} onClick={onAdd}>
          {addLabel}
        </Button>
        {full && <span className={styles.note}>{t("ui.repeater.max", { max: max })}</span>}
      </div>
    </div>
  );
}
