import type { ReactNode } from "react";
import { useId } from "react";
import { Link } from "react-router";
import { t } from "../i18n/t";
import styles from "./forms.module.css";

export interface SharedLockProps {
  // The site's default language, where the value is edited.
  locale: string;
  // The editor of the document's row in that language; none when there is no such row.
  href?: string;
  children: ReactNode;
}

// A field marked "x-openholm-shared" in a translation: one value for every language, owned by the default
// language's row. Shown disabled with the value, what it is and where it is edited.
export function SharedLock({ locale, href, children }: SharedLockProps) {
  const noteId = useId();
  return (
    <div className={styles.part}>
      {/* The note describes the locked field: a screen reader says why it cannot be edited. */}
      <fieldset className={styles.shared} disabled aria-describedby={noteId}>
        {children}
      </fieldset>
      <p id={noteId} className={styles.hint}>
        {t("forms.shared", { locale })}
        {href && (
          <>
            {" "}
            <Link to={href} className={styles.sharedLink}>
              {t("forms.shared.edit", { locale })}
            </Link>
          </>
        )}
      </p>
    </div>
  );
}
