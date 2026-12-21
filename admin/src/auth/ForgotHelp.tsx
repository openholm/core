import { t } from "../i18n/t";
import { Button, CodeBlock } from "../ui";
import styles from "./auth.module.css";

// Shown when the installation sends no mail: a reset link comes from an admin or from the server.
export function ForgotHelp({ onBack }: { onBack: () => void }) {
  return (
    <>
      <h1 className={styles.title}>{t("forgot.title")}</h1>
      <p className={styles.lead}>{t("forgot.admin")}</p>
      <p className={styles.lead}>{t("forgot.server")}</p>
      <CodeBlock code="make user-reset EMAIL=you@example.com" />
      <p className={styles.note}>{t("forgot.expiry")}</p>
      <Button variant="secondary" className={styles.back} onClick={onBack}>
        {t("forgot.back")}
      </Button>
    </>
  );
}
