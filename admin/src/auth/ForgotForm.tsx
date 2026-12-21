import type { FormEvent } from "react";
import { useState } from "react";
import { api } from "../api/client";
import { expectOk } from "../api/errors";
import { t } from "../i18n/t";
import { Button, InlineAlert, TextField } from "../ui";
import styles from "./auth.module.css";

interface Props {
  // The address typed on the sign-in form, if any.
  initialEmail: string;
  onBack: () => void;
}

// "Forgot password?" when the installation sends mail: ask for the address, then the "Reset sent" screen.
// The answer is the same for every address, so the screen never says whether an account exists.
export function ForgotForm({ initialEmail, onBack }: Props) {
  const [email, setEmail] = useState(initialEmail);
  const [alert, setAlert] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [sentTo, setSentTo] = useState<string>();

  async function submit(e: FormEvent) {
    e.preventDefault();
    const address = email.trim();
    if (address === "") {
      setAlert(t("forgot.mail.empty"));
      return;
    }
    setAlert(undefined);
    setBusy(true);
    try {
      expectOk(await api.POST("/auth/forgot", { body: { email: address } }));
      setSentTo(address);
    } catch {
      setAlert(t("forgot.mail.failed"));
    } finally {
      setBusy(false);
    }
  }

  if (sentTo !== undefined) {
    // The address is set in bold.
    const [before, after] = t("forgot.sent.body", { email: "{email}" }).split("{email}");
    return (
      <>
        <h1 className={styles.title}>{t("forgot.sent.title")}</h1>
        <InlineAlert tone="info">
          {before}
          <b>{sentTo}</b>
          {after}
        </InlineAlert>
        <p className={styles.note}>{t("forgot.sent.help")}</p>
        <Button variant="secondary" className={styles.back} onClick={onBack}>
          {t("forgot.back")}
        </Button>
      </>
    );
  }

  return (
    <>
      <h1 className={styles.title}>{t("forgot.title")}</h1>
      <form className={styles.form} onSubmit={submit} noValidate>
        <p className={styles.lead}>{t("forgot.mail.intro")}</p>
        {alert && <InlineAlert tone="error">{alert}</InlineAlert>}
        <TextField
          label={t("signIn.email")}
          type="email"
          autoComplete="username"
          value={email}
          onChange={(e) => setEmail(e.target.value)}
        />
        <Button type="submit" variant="primary" size="lg" loading={busy} loadingLabel={t("forgot.mail.submitting")}>
          {t("forgot.mail.submit")}
        </Button>
      </form>
      <Button variant="secondary" className={styles.back} onClick={onBack}>
        {t("forgot.back")}
      </Button>
    </>
  );
}
