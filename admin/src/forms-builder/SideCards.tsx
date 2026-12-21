import { Check } from "lucide-react";
import { Link } from "react-router";
import { t } from "../i18n/t";
import type { PageRef } from "./api";
import { pageLabels } from "./api";
import styles from "./forms-builder.module.css";

// The built-in spam checks, in plain words. Always on: nothing to switch.
const CHECKS = ["hidden", "fast", "address", "links"] as const;

export function SpamCard() {
  return (
    <section className={styles.card} aria-labelledby="spam-title">
      <h2 id="spam-title" className={styles.cardTitle}>
        {t("formBuilder.spam")}
      </h2>
      <ul className={styles.checks}>
        {CHECKS.map((c) => (
          <li key={c} className={styles.check}>
            <Check size={16} aria-hidden="true" />
            <span>{t(`formBuilder.spam.${c}`)}</span>
          </li>
        ))}
      </ul>
      <p className={styles.help}>{t("formBuilder.spam.note")}</p>
    </section>
  );
}

// The published pages carrying the form.
export function UsedOnCard({ pages }: { pages: PageRef[] }) {
  return (
    <section className={styles.card} aria-labelledby="used-title">
      <h2 id="used-title" className={styles.cardTitle}>
        {t("formBuilder.usedOn")}
      </h2>
      {pages.length === 0 ? (
        <span className={`${styles.chip} ${styles.chipWarn}`}>{t("formBuilder.notOnPage")}</span>
      ) : (
        <ul className={styles.pageList}>
          {pageLabels(pages).map(({ page, label }) => (
            <li key={`${page.id}-${page.locale}`}>
              <Link to={`/c/${page.type}/${page.id}`} className={styles.link}>
                {page.title}
              </Link>{" "}
              <span className={styles.muted}>{label}</span>
            </li>
          ))}
        </ul>
      )}
      <p className={styles.help}>{t("formBuilder.usedOn.hint")}</p>
    </section>
  );
}
