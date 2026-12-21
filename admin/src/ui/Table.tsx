import { ArrowDown, ArrowUp } from "lucide-react";
import type { ReactNode } from "react";
import { t } from "../i18n/t";
import { Menu } from "./Menu";
import type { MenuItem } from "./Menu";
import { Skeleton } from "./Skeleton";
import styles from "./Table.module.css";

export interface TableColumn<T> {
  key: string;
  // Text, or a control (the selection's header box).
  header: ReactNode;
  render: (row: T) => ReactNode;
  width?: string;
  align?: "start" | "end";
  // The sort key a click on the header asks for; none: the header does not sort.
  sort?: string;
}

export interface TableProps<T> {
  // Accessible name of the table.
  label: string;
  columns: TableColumn<T>[];
  rows: T[];
  getKey: (row: T) => string | number;
  // Menu items for a row; the menu has its own last column. A row without items has no menu.
  rowActions?: (row: T) => MenuItem[];
  // Names the row in its menu's aria-label.
  rowLabel?: (row: T) => string;
  loading?: boolean;
  // Rendered below the header when there are no rows.
  empty?: ReactNode;
  // A class for a row (a selected one).
  rowClass?: (row: T) => string | undefined;
  // The sort shown on the headers, and what a click on a sortable header does.
  sort?: { key: string; dir: "asc" | "desc" } | null;
  onSort?: (key: string) => void;
  // Edge to edge on a list screen, not a card.
  flush?: boolean;
}

const SKELETON_ROWS = 4;

export function Table<T>({ label, columns, rows, getKey, rowActions, rowLabel, loading, empty, rowClass, sort, onSort, flush }: TableProps<T>) {
  const span = columns.length + (rowActions ? 1 : 0);
  return (
    <div className={`${styles.wrap} ${flush ? styles.flush : ""}`}>
      <table className={styles.table} aria-label={label} aria-busy={loading || undefined}>
        <thead>
          <tr>
            {columns.map((c) => {
              const on = c.sort !== undefined && sort?.key === c.sort ? sort.dir : null;
              return (
                <th
                  key={c.key}
                  scope="col"
                  className={c.align === "end" ? styles.end : undefined}
                  style={{ width: c.width }}
                  aria-sort={c.sort !== undefined && onSort ? (on === "asc" ? "ascending" : on === "desc" ? "descending" : "none") : undefined}
                >
                  {c.sort !== undefined && onSort ? (
                    <button type="button" className={`${styles.sortButton} ${on ? styles.sorted : ""}`} onClick={() => onSort(c.sort!)}>
                      {c.header}
                      {on === "asc" && <ArrowUp size={12} aria-hidden="true" />}
                      {on === "desc" && <ArrowDown size={12} aria-hidden="true" />}
                    </button>
                  ) : (
                    c.header
                  )}
                </th>
              );
            })}
            {rowActions && (
              <th scope="col" className={styles.actions}>
                <span className={styles.visuallyHidden}>{t("ui.table.actionsColumn")}</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {loading &&
            Array.from({ length: SKELETON_ROWS }, (_, n) => (
              <tr key={`sk-${n}`}>
                <td colSpan={span}>
                  <Skeleton height={16} />
                </td>
              </tr>
            ))}
          {!loading &&
            rows.map((row) => {
              const name = rowLabel?.(row);
              const items = rowActions?.(row) ?? [];
              return (
                <tr key={getKey(row)} className={`${styles.row} ${rowClass?.(row) ?? ""}`}>
                  {columns.map((c) => (
                    <td key={c.key} className={c.align === "end" ? styles.end : undefined}>
                      {c.render(row)}
                    </td>
                  ))}
                  {rowActions && (
                    <td className={styles.actions}>
                      {items.length > 0 && (
                        <Menu label={name ? t("ui.table.rowActionsFor", { name }) : t("ui.table.rowActions")} items={items} />
                      )}
                    </td>
                  )}
                </tr>
              );
            })}
          {!loading && rows.length === 0 && empty && (
            <tr>
              <td colSpan={span}>{empty}</td>
            </tr>
          )}
        </tbody>
      </table>
    </div>
  );
}
