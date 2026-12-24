import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { Navigate, useLocation } from "react-router";
import { t } from "../i18n/t";
import { Button, InlineAlert, Skeleton } from "../ui";
import { AuthLayout } from "./AuthLayout";
import { ForgotForm } from "./ForgotForm";
import { ForgotHelp } from "./ForgotHelp";
import { NoUsers } from "./NoUsers";
import { SignInForm } from "./SignInForm";
import styles from "./auth.module.css";
import { forgetAccount, useAuthState } from "./useSession";

// Only a same-app path may be the place to return to.
function returnPath(state: unknown): string {
  const from = (state as { from?: unknown } | null)?.from;
  return typeof from === "string" && from.startsWith("/") && !from.startsWith("//") && !from.startsWith("/sign-in") ? from : "/";
}

export function SignIn() {
  const client = useQueryClient();
  const state = useAuthState();
  const location = useLocation();
  // Set while the forgot-password screen is open: the address typed on the sign-in form.
  const [forgot, setForgot] = useState<string | null>(null);

  // Nothing cached may outlive the account that fetched it.
  useEffect(() => forgetAccount(client), [client]);

  if (state.isPending) {
    return (
      <AuthLayout>
        <Skeleton height={20} width="40%" />
        <Skeleton height={36} />
        <Skeleton height={36} />
      </AuthLayout>
    );
  }
  if (state.isError) {
    return (
      <AuthLayout>
        <InlineAlert tone="error" action={<Button size="sm" onClick={() => void state.refetch()}>{t("common.retry")}</Button>}>
          {t("auth.unreachable")}
        </InlineAlert>
      </AuthLayout>
    );
  }
  if (!state.data.hasUsers) return <NoUsers />;
  if (state.data.signedIn) return <Navigate to={returnPath(location.state)} replace />;

  return (
    <AuthLayout>
      {forgot !== null ? (
        state.data.mail ? (
          <ForgotForm initialEmail={forgot} onBack={() => setForgot(null)} />
        ) : (
          <ForgotHelp onBack={() => setForgot(null)} />
        )
      ) : (
        <>
          <h1 className={styles.title}>{t("signIn.title")}</h1>
          <SignInForm onForgot={setForgot} note={state.data.brand?.signInNote} />
        </>
      )}
    </AuthLayout>
  );
}
