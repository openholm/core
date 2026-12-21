import { useQueryClient } from "@tanstack/react-query";
import type { FormEvent } from "react";
import { useState } from "react";
import { api } from "../api/client";
import { ApiError, expectOk, unwrap } from "../api/errors";
import { meKey } from "../auth/useSession";
import { MIN_PASSWORD_CHARS, passwordProblem } from "../auth/password";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, InlineAlert, TextField, useConfirm, useToast } from "../ui";
import styles from "./account.module.css";

// /account: for every signed-in user. Shows no email: the person knows it, and screens outside People keep it out of view.
export function Account() {
  return (
    <div className={styles.page}>
      <h1 className={styles.heading}>{t("account.title")}</h1>
      <NameCard />
      <PasswordCard />
      <SessionsCard />
    </div>
  );
}

function NameCard() {
  const { me } = useShell();
  const client = useQueryClient();
  const toast = useToast();
  const [name, setName] = useState(me.name);
  const [alert, setAlert] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setAlert(undefined);
    setBusy(true);
    try {
      const next = unwrap(await api.PUT("/me", { body: { name: name.trim() } }));
      client.setQueryData(meKey, next);
      setName(next.name);
      toast.push({ tone: "success", message: t("account.name.saved") });
    } catch {
      setAlert(t("account.name.failed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className={styles.card} onSubmit={submit} noValidate>
      {alert && <InlineAlert tone="error">{alert}</InlineAlert>}
      <TextField label={t("account.name")} hint={t("account.name.hint")} maxLength={200} autoComplete="name" value={name} onChange={(e) => setName(e.target.value)} />
      <div>
        <Button type="submit" variant="primary" loading={busy} loadingLabel={t("reset.submitting")} disabled={name.trim() === me.name}>
          {t("account.name.save")}
        </Button>
      </div>
    </form>
  );
}

function PasswordCard() {
  const toast = useToast();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [currentError, setCurrentError] = useState<string>();
  const [nextError, setNextError] = useState<string>();
  const [alert, setAlert] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setAlert(undefined);
    const missing = current === "" ? t("account.password.needCurrent") : undefined;
    const weak = passwordProblem(next) ?? undefined;
    setCurrentError(missing);
    setNextError(weak);
    if (missing || weak) return;
    setBusy(true);
    try {
      expectOk(await api.PUT("/me/password", { body: { current, password: next } }));
      setCurrent("");
      setNext("");
      toast.push({ tone: "success", message: t("account.password.done") });
    } catch (err) {
      if (err instanceof ApiError && err.status === 429) {
        setAlert(err.retryAfter === undefined ? t("account.password.throttledNoWait") : t("account.password.throttled", { seconds: err.retryAfter }));
      } else if (err instanceof ApiError && (err.code === "wrong_password" || err.hasField("/current"))) {
        setCurrentError(t("account.password.wrong"));
      } else if (err instanceof ApiError && (err.code === "weak_password" || err.hasField("/password"))) {
        setNextError(passwordProblem(next) ?? t("password.rejected"));
      } else {
        setAlert(t("account.password.failed"));
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className={styles.card} onSubmit={submit} noValidate>
      <h2 className={styles.cardTitle}>{t("account.password.title")}</h2>
      {alert && <InlineAlert tone="error">{alert}</InlineAlert>}
      <TextField
        label={t("account.password.current")}
        type="password"
        autoComplete="current-password"
        required
        value={current}
        error={currentError}
        onChange={(e) => setCurrent(e.target.value)}
      />
      <TextField
        label={t("account.password.new")}
        type="password"
        autoComplete="new-password"
        required
        hint={t("password.hint", { min: MIN_PASSWORD_CHARS })}
        value={next}
        error={nextError}
        onChange={(e) => setNext(e.target.value)}
      />
      <p className={styles.note}>{t("account.password.otherNote")}</p>
      <div>
        <Button type="submit" variant="primary" loading={busy} loadingLabel={t("account.password.changing")}>
          {t("account.password.change")}
        </Button>
      </div>
    </form>
  );
}

function SessionsCard() {
  const { confirm, dialog } = useConfirm();
  const [result, setResult] = useState<string>();
  const [alert, setAlert] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function signOutOthers() {
    const ok = await confirm({
      title: t("account.sessions.confirmTitle"),
      message: t("account.sessions.confirmBody"),
      confirmLabel: t("account.sessions.signOut"),
      destructive: true,
    });
    if (!ok) return;
    setAlert(undefined);
    setResult(undefined);
    setBusy(true);
    try {
      const { revoked } = unwrap(await api.POST("/me/sessions/revoke-others"));
      const message = revoked === 0 ? t("account.sessions.none") : t(revoked === 1 ? "account.sessions.done.one" : "account.sessions.done.many", { count: revoked });
      setResult(message);
    } catch {
      setAlert(t("account.sessions.failed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className={styles.card}>
      <h2 className={styles.cardTitle}>{t("account.sessions.title")}</h2>
      <p className={styles.note}>{t("account.sessions.body")}</p>
      {alert && <InlineAlert tone="error">{alert}</InlineAlert>}
      {result && <InlineAlert tone="success">{result}</InlineAlert>}
      <div>
        <Button loading={busy} onClick={() => void signOutOthers()}>
          {t("account.sessions.signOut")}
        </Button>
      </div>
      {dialog}
    </section>
  );
}
