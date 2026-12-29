import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-react";
import type { ReactNode } from "react";
import { useLayoutEffect, useRef } from "react";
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
  // The name shown on the item's band on a phone; without it, getLabel.
  getTitle?: (item: T, index: number) => string;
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
// an item starts with a band (its name and buttons) and has no frame, and deleting it asks first: a thumb slips.
export function Repeater<T>({ items, getKey, getLabel, getTitle, renderItem, onChange, onAdd, addLabel, max, empty }: RepeaterProps<T>) {
  const phone = usePhone();
  const { confirm, dialog } = useConfirm();
  const latest = useRef(items);
  latest.current = items;
  // On a phone the focus goes along with a moved item: its arrow may have become disabled, or the browser dropped the
  // focus when the row changed its place.
  const listRef = useRef<HTMLUListElement>(null);
  const moved = useRef<{ to: number; arrow: "up" | "down" } | null>(null);
  useLayoutEffect(() => {
    const m = moved.current;
    moved.current = null;
    if (!m) return;
    const arrows = listRef.current?.children[m.to]?.firstElementChild?.querySelectorAll<HTMLButtonElement>("button");
    const [up, down] = arrows ?? [];
    const [first, second] = m.arrow === "up" ? [up, down] : [down, up];
    (first?.disabled ? second : first)?.focus();
  }, [items]);
  const full = max !== undefined && items.length >= max;

  function shift(i: number, to: number) {
    if (phone) moved.current = { to, arrow: to < i ? "up" : "down" };
    onChange(move(items, i, to));
  }

  async function remove(item: T, index: number, name: string) {
    if (phone && !(await confirm({ title: t("ui.repeater.confirmTitle", { item: name }), message: null, confirmLabel: t("ui.repeater.confirmDelete"), destructive: true }))) return;
    // The list may have changed while the question was open: the item itself, else the one that took over its key.
    const now = latest.current;
    const same = now.filter((it) => getKey(it) === getKey(item));
    const at = now[index] === item ? index : now.includes(item) ? now.indexOf(item) : same.length === 1 ? now.indexOf(same[0]!) : -1;
    if (at >= 0) onChange(now.filter((_, n) => n !== at));
  }

  return (
    <div className={styles.repeater}>
      {items.length === 0 && empty}
      {items.length > 0 && (
        <ul ref={listRef} className={styles.list}>
          {items.map((item, i) => {
            const name = getLabel(item, i);
            const buttons = (
              <div className={styles.actions}>
                <IconButton
                  label={t("ui.repeater.moveUp", { item: name })}
                  icon={<ArrowUp size={16} />}
                  disabled={i === 0}
                  onClick={() => shift(i, i - 1)}
                />
                <IconButton
                  label={t("ui.repeater.moveDown", { item: name })}
                  icon={<ArrowDown size={16} />}
                  disabled={i === items.length - 1}
                  onClick={() => shift(i, i + 1)}
                />
                <IconButton label={t("ui.repeater.delete", { item: name })} icon={<Trash2 size={16} />} onClick={() => void remove(item, i, name)} />
              </div>
            );
            return (
              <li key={getKey(item)} className={styles.row}>
                {phone && (
                  <div className={styles.band}>
                    <span className={styles.bandTitle}>{getTitle ? getTitle(item, i) : name}</span>
                    {buttons}
                  </div>
                )}
                {/* Keyed: turning the phone keeps the item's fields as they are. */}
                <div key="body" className={styles.body}>
                  {renderItem(item, i)}
                </div>
                {!phone && buttons}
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
