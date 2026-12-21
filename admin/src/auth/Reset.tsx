import { useQueryClient } from "@tanstack/react-query";
import type { FormEvent } from "react";
import { useState } from "react";
import { Link, Navigate, useSearchParams } from "react-router";
import { api } from "../api/client";
import { ApiError, expectOk } from "../api/errors";
import { t } from "../i18n/t";
import { Button, InlineAlert, TextField } from "../ui";
import { AuthLayout } from "./AuthLayout";
import styles from "./auth.module.css";
import { MIN_PASSWORD_CHARS, passwordProblem } from "./password";
import { completeSignIn } from "./useSession";

export function Reset() {
  const client = useQueryClient();
  const [params] = useSearchParams();
  const token = params.get("token") ?? "";
  const [password, setPassword] = useState("");
  const [fieldError, setFieldError] = useState<string>();
  const [alert, setAlert] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    const local = passwordProblem(password);
    setAlert(undefined);
    setFieldError(local ?? undefined);
    if (local) return;
    setBusy(true);
    try {
      expectOk(await api.POST("/auth/reset", { body: { token, password } }));
      await completeSignIn(client);
      setDone(true);
    } catch (err) {
      if (err instanceof ApiError && (err.code === "weak_password" || err.hasField("/password"))) {
        setFieldError(passwordProblem(password) ?? t("password.rejected"));
      } else if (err instanceof ApiError && err.code === "token_invalid") {
        setAlert(t("reset.invalid"));
      } else {
        setAlert(t("reset.failed"));
      }
      setBusy(false);
    }
  }

  if (done) return <Navigate to="/" replace />;

  return (
    <AuthLayout>
      <h1 className={styles.title}>{t("reset.title")}</h1>
      {token === "" ? (
        <InlineAlert tone="error">{t("reset.invalid")}</InlineAlert>
      ) : (
        <form className={styles.form} onSubmit={submit} noValidate>
          {alert && <InlineAlert tone="error">{alert}</InlineAlert>}
          <TextField
            label={t("reset.password")}
            type="password"
            autoComplete="new-password"
            hint={t("password.hint", { min: MIN_PASSWORD_CHARS })}
            error={fieldError}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
          <Button type="submit" variant="primary" size="lg" loading={busy} loadingLabel={t("reset.submitting")}>
            {t("reset.submit")}
          </Button>
        </form>
      )}
      <Link to="/sign-in">{t("auth.backToSignIn")}</Link>
    </AuthLayout>
  );
}
