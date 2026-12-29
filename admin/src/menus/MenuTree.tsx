import { ArrowUpRight, GripVertical } from "lucide-react";
import type { CSSProperties, DragEvent } from "react";
import { useState } from "react";
import { t } from "../i18n/t";
import { Menu } from "../ui";
import { usePhone } from "../ui/usePhone";
import styles from "./menus.module.css";
import type { Node, Place } from "./tree";
import { flatten, move, moves } from "./tree";

// What a row shows in the chosen language.
export interface RowView {
  label: string;
  href: string;
  // A page not live in the language: the website leaves the item out there.
  live: boolean;
  external: boolean;
}

export interface MenuTreeProps {
  // Accessible name of the list (the menu's label).
  label: string;
  nodes: Node[];
  locale: string;
  view: (node: Node) => RowView;
  // Messages of a refused save, by node key.
  errors: Record<number, string>;
  onChange: (nodes: Node[]) => void;
  // A save is in flight: no drags, no menu.
  locked?: boolean;
  // A move refused because it would make a fourth level.
  onTooDeep: () => void;
  onEdit: (node: Node) => void;
  onDelete: (node: Node) => void;
}

// Where in a row the pointer is: the top third drops before it, the bottom third after it, the middle inside it.
function placeOf(e: DragEvent<HTMLElement>): Place {
  const r = e.currentTarget.getBoundingClientRect();
  const y = e.clientY - r.top;
  if (y < r.height / 3) return "before";
  if (y > (r.height * 2) / 3) return "after";
  return "inside";
}

// The menu as an indented list: drag a row to order and nest it, or use its menu (Move up / down / in / out). A finger
// cannot drag, so a phone has only the menu.
export function MenuTree({ label, nodes, locale, view, errors, onChange, locked = false, onTooDeep, onEdit, onDelete }: MenuTreeProps) {
  const phone = usePhone();
  const [dragging, setDragging] = useState<number | null>(null);
  const [over, setOver] = useState<{ key: number; place: Place } | null>(null);

  function drop(target: number, place: Place) {
    if (dragging === null || dragging === target) return;
    const next = move(nodes, dragging, target, place);
    if (next === "deep") onTooDeep();
    else if (next) onChange(next);
  }

  return (
    <ul aria-label={label} className={styles.tree}>
      {flatten(nodes).map(({ node, depth }) => {
        const v = view(node);
        const can = moves(nodes, node.key);
        const marker = over?.key === node.key && dragging !== node.key ? styles[over.place] : "";
        return (
          <li
            key={node.key}
            aria-level={depth}
            draggable={!locked && !phone}
            className={`${styles.row} ${dragging === node.key ? styles.dragging : ""} ${marker ?? ""}`}
            style={{ "--depth": depth } as CSSProperties}
            onDragStart={(e) => {
              setDragging(node.key);
              e.dataTransfer?.setData("text/plain", String(node.key)); // Firefox starts a drag only with data
              if (e.dataTransfer) e.dataTransfer.effectAllowed = "move";
            }}
            onDragOver={(e) => {
              if (dragging === null) return;
              e.preventDefault();
              const place = placeOf(e);
              if (over?.key !== node.key || over.place !== place) setOver({ key: node.key, place });
            }}
            onDragLeave={() => setOver((o) => (o?.key === node.key ? null : o))}
            onDrop={(e) => {
              e.preventDefault();
              drop(node.key, placeOf(e));
              setOver(null);
            }}
            onDragEnd={() => {
              setDragging(null);
              setOver(null);
            }}
          >
            {!phone && (
              <span className={styles.handle} aria-hidden="true">
                <GripVertical size={16} />
              </span>
            )}
            <span className={styles.main}>
              <span className={styles.labelLine}>
                <span data-label className={v.live ? styles.label : `${styles.label} ${styles.off}`}>
                  {v.label}
                </span>
                {v.external && <ArrowUpRight size={14} className={styles.muted} aria-label={t("menus.external")} />}
                {!v.live && <span className={styles.note}>{t("menus.notLive", { locale })}</span>}
              </span>
              {errors[node.key] && <span className={styles.error}>{errors[node.key]}</span>}
            </span>
            <span className={styles.href}>{v.href}</span>
            <Menu
              label={t("ui.table.rowActionsFor", { name: v.label })}
              items={[
                { id: "edit", label: t("menus.edit"), disabled: locked, onSelect: () => onEdit(node) },
                { id: "up", label: t("menus.moveUp"), disabled: locked || !can.up, onSelect: () => can.up && onChange(can.up) },
                { id: "down", label: t("menus.moveDown"), disabled: locked || !can.down, onSelect: () => can.down && onChange(can.down) },
                { id: "in", label: t("menus.moveIn"), disabled: locked || !can.in, onSelect: () => can.in && onChange(can.in) },
                { id: "out", label: t("menus.moveOut"), disabled: locked || !can.out, onSelect: () => can.out && onChange(can.out) },
                { id: "delete", label: t("menus.delete"), danger: true, disabled: locked, onSelect: () => onDelete(node) },
              ]}
            />
          </li>
        );
      })}
    </ul>
  );
}
