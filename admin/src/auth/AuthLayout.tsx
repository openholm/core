import type { ReactNode } from "react";
import { t } from "../i18n/t";
import styles from "./auth.module.css";

// The centred card every pre-session screen sits in.
export function AuthLayout({ children }: { children: ReactNode }) {
  return (
    <main className={styles.page}>
      <div className={styles.card}>
        <header className={styles.brand}>
          <span className={styles.mark} aria-hidden="true">
            O
          </span>
          <div>
            <div className={styles.name}>{t("brand.name")}</div>
            <div className={styles.host}>{window.location.host}</div>
          </div>
        </header>
        {children}
      </div>
    </main>
  );
}
