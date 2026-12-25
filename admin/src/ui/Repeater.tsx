import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-react";
import type { ReactNode } from "react";
import { useRef } from "react";
import { t } from "../i18n/t";
import { Button, IconButton } from "./Button";
import { useConfirm } from "./ConfirmDialog";
import styles from "./Repeater.module.css";
import { usePhone } from "./usePhone";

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

// Controlled list of rows; reordering is by buttons, so it needs no pointer drag. On a phone
// deleting an item asks first: a thumb slips.
export function Repeater<T>({ items, getKey, getLabel, renderItem, onChange, onAdd, addLabel, max, empty }: RepeaterProps<T>) {
  const phone = usePhone();
  const { confirm, dialog } = useConfirm();
  const latest = useRef(items);
  latest.current = items;
  const full = max !== undefined && items.length >= max;

  async function remove(key: string | number, name: string) {
    if (phone && !(await confirm({ title: t("ui.repeater.confirmTitle", { item: name }), message: null, confirmLabel: t("ui.repeater.confirmDelete"), destructive: true }))) return;
    // The list may have changed while the question was open.
    onChange(latest.current.filter((it) => getKey(it) !== key));
  }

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
                    onClick={() => void remove(getKey(item), name)}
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
      {dialog}
    </div>
  );
}
