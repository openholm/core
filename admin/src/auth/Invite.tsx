import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { FormEvent } from "react";
import { useState } from "react";
import { Link, Navigate, useSearchParams } from "react-router";
import { api } from "../api/client";
import { ApiError, expectOk, unwrap } from "../api/errors";
import { t } from "../i18n/t";
import { Button, InlineAlert, Skeleton, TextField } from "../ui";
import { AuthLayout } from "./AuthLayout";
import styles from "./auth.module.css";
import { MIN_PASSWORD_CHARS, passwordProblem } from "./password";
import { completeSignIn } from "./useSession";

function inviteMessage(err: unknown): string {
  switch (err instanceof ApiError ? err.code : undefined) {
    case "token_invalid":
      return t("invite.invalid");
    case "invite_revoked":
      return t("invite.revoked");
    case "role_gone":
      return t("invite.roleGone");
    case "email_taken":
      return t("invite.emailTaken");
    default:
      return t("invite.failed");
  }
}

export function Invite() {
  const client = useQueryClient();
  const [params] = useSearchParams();
  const token = params.get("token") ?? "";
  const [done, setDone] = useState(false);
  const info = useQuery({
    queryKey: ["invite", token],
    queryFn: async () => unwrap(await api.GET("/auth/invite", { params: { query: { token } } })),
    enabled: token !== "" && !done,
  });
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  const [nameError, setNameError] = useState<string>();
  const [passwordError, setPasswordError] = useState<string>();
  const [alert, setAlert] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    const nameProblem = name.trim() ? null : t("invite.nameRequired");
    const pwProblem = passwordProblem(password);
    setAlert(undefined);
    setNameError(nameProblem ?? undefined);
    setPasswordError(pwProblem ?? undefined);
    if (nameProblem || pwProblem) return;
    setBusy(true);
    try {
      expectOk(await api.POST("/auth/invite", { body: { token, name: name.trim(), password } }));
      // The link is spent: drop its query so a refetch never shows "invalid link" before the redirect.
      client.removeQueries({ queryKey: ["invite", token] });
      setDone(true);
      await completeSignIn(client);
    } catch (err) {
      if (err instanceof ApiError && (err.code === "weak_password" || err.hasField("/password"))) {
        setPasswordError(passwordProblem(password) ?? t("password.rejected"));
      } else {
        setAlert(inviteMessage(err));
      }
      setBusy(false);
    }
  }

  if (done) return <Navigate to="/" replace />;

  let body;
  if (token === "") {
    body = <InlineAlert tone="error">{t("invite.invalid")}</InlineAlert>;
  } else if (info.isPending) {
    body = (
      <>
        <Skeleton height={20} width="50%" />
        <Skeleton height={36} />
        <Skeleton height={36} />
      </>
    );
  } else if (info.isError) {
    body = <InlineAlert tone="error">{inviteMessage(info.error)}</InlineAlert>;
  } else {
    body = (
      <>
        <h1 className={styles.title}>{t("invite.title", { site: info.data.siteName })}</h1>
        <p className={styles.lead}>{t("invite.role", { role: info.data.roleName })}</p>
        {(info.data.locales ?? []).length > 0 && <p className={styles.lead}>{t("invite.locales", { locales: info.data.locales.join(", ") })}</p>}
        <form className={styles.form} onSubmit={submit} noValidate>
          {alert && <InlineAlert tone="error">{alert}</InlineAlert>}
          <TextField label={t("signIn.email")} type="email" value={info.data.email} readOnly />
          <TextField
            label={t("invite.name")}
            autoComplete="name"
            hint={t("invite.nameHint")}
            error={nameError}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <TextField
            label={t("invite.password")}
            type="password"
            autoComplete="new-password"
            hint={t("password.hint", { min: MIN_PASSWORD_CHARS })}
            error={passwordError}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
          <Button type="submit" variant="primary" size="lg" loading={busy} loadingLabel={t("invite.submitting")}>
            {t("invite.submit")}
          </Button>
          <p className={styles.note}>{t("invite.once")}</p>
        </form>
      </>
    );
  }

  return (
    <AuthLayout>
      {body}
      <Link to="/sign-in">{t("auth.backToSignIn")}</Link>
    </AuthLayout>
  );
}
