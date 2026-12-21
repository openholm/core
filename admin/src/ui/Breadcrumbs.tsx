import { ChevronRight } from "lucide-react";
import { Link } from "react-router";
import { t } from "../i18n/t";
import styles from "./Breadcrumbs.module.css";

export interface Crumb {
  label: string;
  // Omitted on the current page.
  to?: string;
}

export function Breadcrumbs({ items }: { items: Crumb[] }) {
  return (
    <nav aria-label={t("ui.breadcrumbs.label")}>
      <ol className={styles.list}>
        {items.map((item, i) => {
          const current = i === items.length - 1;
          return (
            <li key={`${i}-${item.label}`} className={styles.item}>
              {item.to && !current ? (
                <Link to={item.to} className={styles.link}>
                  {item.label}
                </Link>
              ) : (
                <span className={styles.current} aria-current={current ? "page" : undefined}>
                  {item.label}
                </span>
              )}
              {!current && <ChevronRight size={12} className={styles.sep} aria-hidden="true" />}
            </li>
          );
        })}
      </ol>
    </nav>
  );
}
