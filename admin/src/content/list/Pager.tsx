import { ChevronLeft, ChevronRight } from "lucide-react";
import { t } from "../../i18n/t";
import styles from "./Pager.module.css";

export const PAGE_SIZES = [25, 50, 100] as const;

interface PagerProps {
  page: number;
  pages: number;
  size: number;
  onPage: (page: number) => void;
  onSize: (size: number) => void;
}

// Rows per page and the page buttons of a list footer (pages instead of endless scroll).
export function Pager({ page, pages, size, onPage, onSize }: PagerProps) {
  return (
    <span className={styles.pager}>
      <label className={styles.size}>
        <span>{t("list.pager.size")}</span>
        <select aria-label={t("list.pager.size")} value={size} onChange={(e) => onSize(Number(e.target.value))}>
          {PAGE_SIZES.map((n) => (
            <option key={n} value={n}>
              {n}
            </option>
          ))}
        </select>
      </label>
      <button type="button" className={styles.step} aria-label={t("list.pager.prev")} disabled={page <= 1} onClick={() => onPage(page - 1)}>
        <ChevronLeft size={16} aria-hidden="true" />
      </button>
      <span className={styles.of}>{t("list.pager.page", { page, pages })}</span>
      <button type="button" className={styles.step} aria-label={t("list.pager.next")} disabled={page >= pages} onClick={() => onPage(page + 1)}>
        <ChevronRight size={16} aria-hidden="true" />
      </button>
    </span>
  );
}
