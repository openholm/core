import { ArrowDown, ArrowUp, Copy, Plus, Trash2, Undo2 } from "lucide-react";
import type { RefObject } from "react";
import { useLayoutEffect, useRef } from "react";
import { t } from "../../i18n/t";
import type { MenuItem } from "../../ui";
import { Button, IconButton, Menu } from "../../ui";
import type { Place } from "../canvas/insert";
import type { BlockRow } from "./blockRows";
import { LayerScreen } from "./LayerScreen";
import styles from "./blocks.module.css";

export interface BlocksScreenProps {
  rows: BlockRow[];
  canUndo: boolean;
  // Where the list is scrolled to, kept while Add block lies over it.
  scroll: RefObject<number>;
  onBack: () => void;
  // Shows the block in the document.
  onShow: (index: number) => void;
  onMove: (index: number, by: -1 | 1) => void;
  onDuplicate: (index: number) => void;
  onDelete: (index: number) => void;
  onAdd: (place: Place) => void;
  onUndo: () => void;
}

// The blocks of a document as a list on a phone: their order, and what can be done with each.
export function BlocksScreen({ rows, canUndo, scroll, onBack, onShow, onMove, onDuplicate, onDelete, onAdd, onUndo }: BlocksScreenProps) {
  const list = useRef<HTMLUListElement>(null);
  // The row just moved and the arrow used: the focus goes along, so repeated taps carry the block on.
  const moved = useRef<{ key: string; by: -1 | 1 } | null>(null);
  useLayoutEffect(() => {
    const m = moved.current;
    if (!m) return;
    moved.current = null;
    const row = Array.from(list.current?.children ?? []).find((el) => el instanceof HTMLElement && el.dataset["key"] === m.key);
    const arrow = (by: -1 | 1) => row?.querySelector<HTMLButtonElement>(`[data-by="${by}"] button:not([disabled])`);
    (arrow(m.by) ?? arrow(m.by === 1 ? -1 : 1))?.focus({ preventScroll: true });
    row?.scrollIntoView?.({ block: "nearest" });
  }, [rows]);

  function menuOf(row: BlockRow): MenuItem[] {
    const { index } = row;
    const beside = { index, ...(row.id !== undefined ? { id: row.id } : {}) };
    const del: MenuItem = { id: "delete", label: t("editor.block.delete"), icon: <Trash2 size={16} />, danger: true, onSelect: () => onDelete(index) };
    if (!row.movable) return [del];
    return [
      { id: "above", label: t("editor.phone.addAbove"), icon: <Plus size={16} />, onSelect: () => onAdd({ at: "before", ...beside }) },
      { id: "below", label: t("editor.phone.addBelow"), icon: <Plus size={16} />, onSelect: () => onAdd({ at: "after", ...beside }) },
      ...(row.duplicate ? [{ id: "duplicate", label: t("editor.block.duplicate"), icon: <Copy size={16} />, onSelect: () => onDuplicate(index) }] : []),
      del,
    ];
  }
  const arrow = (row: BlockRow, by: -1 | 1) => (
    <span data-by={by}>
      <IconButton
        label={t(by < 0 ? "editor.phone.moveUp" : "editor.phone.moveDown", { block: row.name })}
        icon={by < 0 ? <ArrowUp size={20} /> : <ArrowDown size={20} />}
        disabled={by < 0 ? !row.up : !row.down}
        onClick={() => {
          moved.current = { key: row.key, by };
          onMove(row.index, by);
        }}
      />
    </span>
  );

  return (
    <LayerScreen
      title={t("editor.phone.blocks")}
      onBack={onBack}
      scroll={scroll}
      status={
        <>
          <IconButton label={t("editor.undo")} icon={<Undo2 size={20} />} disabled={!canUndo} onClick={onUndo} />
          <IconButton label={t("editor.phone.add")} icon={<Plus size={20} />} onClick={() => onAdd({ at: "end" })} />
        </>
      }
    >
      {rows.length === 0 ? (
        <div className={styles.none}>
          <p>{t("editor.phone.noBlocks")}</p>
          <Button icon={<Plus size={18} />} onClick={() => onAdd({ at: "end" })}>
            {t("editor.phone.add")}
          </Button>
        </div>
      ) : (
        <ul ref={list} className={styles.rows}>
          {rows.map((row) => (
            <li key={row.key} data-key={row.key} className={styles.row}>
              <button type="button" className={styles.show} onClick={() => onShow(row.index)}>
                <span className={styles.name}>{row.name}</span>
                {row.onlyIn && <span className={styles.onlyIn}>{row.onlyIn}</span>}
                {row.line !== "" && row.line !== null && <span className={styles.line}>{row.line}</span>}
              </button>
              {row.movable && arrow(row, -1)}
              {row.movable && arrow(row, 1)}
              <Menu label={t("editor.block.actions", { block: row.name })} items={menuOf(row)} />
            </li>
          ))}
        </ul>
      )}
    </LayerScreen>
  );
}
