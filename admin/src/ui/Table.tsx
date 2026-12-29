import { ArrowDown, ArrowUp } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { t } from "../i18n/t";
import { Menu } from "./Menu";
import type { MenuItem } from "./Menu";
import { Skeleton } from "./Skeleton";
import styles from "./Table.module.css";
import { usePhone } from "./usePhone";

// A row on a phone: the title with its status, a quiet line under them. The whole row is one link (to) or button.
// line is cut at the row's end; with lines the title and every line wrap, for values that are shown nowhere else.
export interface PhoneRow {
  title: ReactNode;
  status?: ReactNode;
  line?: ReactNode;
  lines?: ReactNode[];
  to?: string;
  onSelect?: () => void;
}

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
  // How a row reads on a phone; without it the table scrolls sideways inside its box there.
  phoneRow?: (row: T) => PhoneRow;
}

const SKELETON_ROWS = 4;

function PhoneRowView({ row }: { row: PhoneRow }) {
  const body = (
    <>
      <span className={row.lines ? `${styles.phoneTop} ${styles.phoneWrap}` : styles.phoneTop}>
        <span className={styles.phoneTitle}>{row.title}</span>
        {row.status}
      </span>
      {row.line && <span className={styles.phoneLine}>{row.line}</span>}
      {row.lines && (
        <span className={styles.phoneLines}>
          {row.lines.map((line, i) => (
            <span key={i}>{line}</span>
          ))}
        </span>
      )}
    </>
  );
  if (row.to !== undefined) {
    return (
      <Link to={row.to} className={styles.phoneMain}>
        {body}
      </Link>
    );
  }
  if (row.onSelect) {
    return (
      <button type="button" className={styles.phoneMain} onClick={row.onSelect}>
        {body}
      </button>
    );
  }
  return <div className={styles.phoneMain}>{body}</div>;
}

export function Table<T>({ label, columns, rows, getKey, rowActions, rowLabel, loading, empty, rowClass, sort, onSort, flush, phoneRow }: TableProps<T>) {
  const phone = usePhone();
  const span = columns.length + (rowActions ? 1 : 0);
  const menuOf = (row: T) => {
    const name = rowLabel?.(row);
    const items = rowActions?.(row) ?? [];
    return items.length > 0 && <Menu label={name ? t("ui.table.rowActionsFor", { name }) : t("ui.table.rowActions")} items={items} />;
  };

  // The empty state would stand in the middle of a table wider than the phone.
  if (phone && !loading && rows.length === 0 && empty) return empty;
  if (phone && phoneRow) {
    return (
      <ul aria-label={label} aria-busy={loading || undefined} className={`${styles.phoneList} ${flush ? styles.flush : ""}`}>
        {loading
          ? Array.from({ length: SKELETON_ROWS }, (_, n) => (
              <li key={`sk-${n}`} className={styles.phoneSkeleton}>
                <Skeleton height={16} />
              </li>
            ))
          : rows.map((row) => (
              <li key={getKey(row)} className={styles.phoneItem}>
                <PhoneRowView row={phoneRow(row)} />
                {menuOf(row)}
              </li>
            ))}
      </ul>
    );
  }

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
              return (
                <tr key={getKey(row)} className={`${styles.row} ${rowClass?.(row) ?? ""}`}>
                  {columns.map((c) => (
                    <td key={c.key} className={c.align === "end" ? styles.end : undefined}>
                      {c.render(row)}
                    </td>
                  ))}
                  {rowActions && (
                    <td className={styles.actions}>{menuOf(row)}</td>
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
