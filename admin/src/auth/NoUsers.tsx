import { t } from "../i18n/t";
import { Button, CodeBlock } from "../ui";
import { AuthLayout } from "./AuthLayout";
import styles from "./auth.module.css";
import { useAuthState } from "./useSession";

// A fresh install: no account exists, and the first one is made on the server.
export function NoUsers() {
  const state = useAuthState();
  return (
    <AuthLayout>
      <h1 className={styles.title}>{t("noUsers.title")}</h1>
      <p className={styles.lead}>{t("noUsers.body")}</p>
      <CodeBlock code="make user-create EMAIL=you@example.com OWNER=1" />
      <p className={styles.lead}>{t("noUsers.make")}</p>
      <CodeBlock code="openholm user create --email you@example.com --owner" />
      <p className={styles.note}>{t("noUsers.then")}</p>
      <Button variant="secondary" loading={state.isFetching} onClick={() => void state.refetch()}>
        {t("noUsers.check")}
      </Button>
    </AuthLayout>
  );
}
