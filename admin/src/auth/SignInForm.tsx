import type { FormEvent } from "react";
import { useState } from "react";
import { t } from "../i18n/t";
import { Button, InlineAlert, TextField } from "../ui";
import styles from "./auth.module.css";
import type { SignInResult } from "./useSession";
import { useSignIn } from "./useSession";

type Failure = Exclude<SignInResult, { ok: true }> | { ok: false; kind: "empty" };

interface Props {
  // Re-authenticates this account only: the email is shown read-only and is what gets sent.
  fixedEmail?: string;
  // Shown under the password field as "Forgot password?" when given.
  onForgot?: (email: string) => void;
  // Runs after the session exists and the cached data is refreshed.
  onSignedIn?: () => void;
  // The installation's line for this screen, plain text; line breaks stay.
  note?: string;
}

export function SignInForm({ fixedEmail, onForgot, onSignedIn, note }: Props) {
  const signIn = useSignIn();
  const [typedEmail, setEmail] = useState("");
  const email = fixedEmail ?? typedEmail;
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!email.trim() || !password) {
      setFailure({ ok: false, kind: "empty" });
      return;
    }
    setBusy(true);
    setFailure(null);
    const result = await signIn(email, password);
    setBusy(false);
    if (result.ok) onSignedIn?.();
    else setFailure(result);
  }

  return (
    <form className={styles.form} onSubmit={submit} noValidate>
      {failure && <FailureAlert failure={failure} />}
      <TextField
        label={t("signIn.email")}
        type="email"
        autoComplete="username"
        value={email}
        readOnly={fixedEmail !== undefined}
        onChange={(e) => setEmail(e.target.value)}
      />
      <div>
        <TextField
          label={t("signIn.password")}
          type="password"
          autoComplete="current-password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
        {onForgot && (
          <button type="button" className={styles.linkButton} onClick={() => onForgot(email.trim())}>
            {t("signIn.forgot")}
          </button>
        )}
      </div>
      <Button type="submit" variant="primary" size="lg" loading={busy} loadingLabel={t("signIn.submitting")}>
        {t("signIn.submit")}
      </Button>
      <p className={styles.note}>{t("signIn.stays")}</p>
      {note && <p className={`${styles.note} ${styles.noteLines}`}>{note}</p>}
    </form>
  );
}

function FailureAlert({ failure }: { failure: Failure }) {
  switch (failure.kind) {
    case "credentials":
      return <InlineAlert tone="error">{t("signIn.bad")}</InlineAlert>;
    case "throttled":
      return (
        <InlineAlert tone="warning">
          {failure.retryAfter !== undefined ? t("signIn.throttled", { seconds: failure.retryAfter }) : t("signIn.throttledNoWait")}
        </InlineAlert>
      );
    case "empty":
      return <InlineAlert tone="error">{t("signIn.empty")}</InlineAlert>;
    default:
      return <InlineAlert tone="error">{t("signIn.failed")}</InlineAlert>;
  }
}
