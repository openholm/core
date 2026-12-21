import type { ReactNode } from "react";
import styles from "./area.module.css";

export interface PageHeadProps {
  // "Settings · {site}" above the title.
  crumb?: string;
  title: string;
  // Short text beside the title ("4 languages · uk is the default").
  sub?: ReactNode;
  actions?: ReactNode;
}

// The head of a settings-area screen: crumb, title with its short note, actions at the end.
export function PageHead({ crumb, title, sub, actions }: PageHeadProps) {
  return (
    <header className={styles.head}>
      {crumb && <div className={styles.crumb}>{crumb}</div>}
      <div className={styles.headRow}>
        <h1 className={styles.title}>{title}</h1>
        {sub && <span className={styles.sub}>{sub}</span>}
        <div className={styles.spacer} />
        {actions && <div className={styles.actions}>{actions}</div>}
      </div>
    </header>
  );
}
