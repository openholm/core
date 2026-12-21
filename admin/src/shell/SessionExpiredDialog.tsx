import { SignInForm } from "../auth/SignInForm";
import { useMe } from "../auth/useSession";
import { t } from "../i18n/t";
import { Button, Modal } from "../ui";

interface Props {
  open: boolean;
  onClose: () => void;
}

// A modal sign-in for the SAME account: the page behind stays mounted, so an open editor keeps what was typed,
// and a different account must never act on that page. Switching account is a full reload through /sign-in.
// SignInForm refetches the cached queries on success, which retries what the 401 interrupted.
export function SessionExpiredDialog({ open, onClose }: Props) {
  const me = useMe();
  return (
    <Modal open={open} title={t("session.title")} onClose={onClose}>
      <p>{t("session.body")}</p>
      <SignInForm fixedEmail={me.data?.email} onSignedIn={onClose} />
      <Button variant="ghost" onClick={() => window.location.assign("/sign-in")}>
        {t("session.switch")}
      </Button>
    </Modal>
  );
}
