import { useState } from "react";
import { api } from "../api/client";
import { ApiError, unwrap } from "../api/errors";
import { useAuthState } from "../auth/useSession";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, InlineAlert, Modal, Select, TextField, useToast } from "../ui";
import type { SelectOption } from "../ui";
import { CopyLink } from "./CopyLink";
import { LocalePicker } from "./LocalePicker";
import { problemText, useRefresh } from "./api";
import styles from "./settings.module.css";
import { useLocales } from "./useLocales";

// Invite links stay valid this long (the server's InviteTTL).
const INVITE_DAYS = 7;

interface Props {
  open: boolean;
  onClose: () => void;
  siteId: number;
  roles: SelectOption[];
}

export function InviteDialog(props: Props) {
  // Mounted only while open, so every opening starts with an empty form.
  return props.open ? <Form {...props} /> : null;
}

function Form({ onClose, siteId, roles }: Props) {
  const toast = useToast();
  const refresh = useRefresh();
  const [email, setEmail] = useState("");
  const [roleId, setRoleId] = useState("");
  const [emailError, setEmailError] = useState<string>();
  const [roleError, setRoleError] = useState<string>();
  const [alert, setAlert] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [link, setLink] = useState<{ url: string; until: string; email: string; mailed: boolean }>();
  const mailOn = useAuthState().data?.mail === true;
  const { site, manifest } = useShell();
  const siteLocales = useLocales(siteId).data;
  const [locales, setLocales] = useState<string[]>([]);
  // A limited manager who picks nothing leaves it out, so the server gives the invite their own languages.
  const callerLimited = (manifest.site.editLocales ?? []).length > 0;

  async function submit() {
    if (busy) return;
    const trimmed = email.trim();
    setAlert(undefined);
    setEmailError(trimmed === "" ? t("people.invite.invalidEmail") : undefined);
    setRoleError(roleId === "" ? t("people.role.none") : undefined);
    if (trimmed === "" || roleId === "") return;
    setBusy(true);
    try {
      const res = unwrap(await api.POST("/sites/{site}/people", { params: { path: { site: siteId } }, body: { email: trimmed, roleId: Number(roleId), ...(siteLocales && (locales.length > 0 || !callerLimited) ? { locales } : {}) } }));
      void refresh.people();
      if (res.inviteUrl) {
        const until = formatDateTime(new Date(Date.now() + INVITE_DAYS * 24 * 3600 * 1000).toISOString());
        setLink({ url: res.inviteUrl, until, email: trimmed, mailed: res.mailed === true });
      } else {
        toast.push({ tone: "success", message: t("people.invite.added") });
        onClose();
      }
    } catch (err) {
      if (err instanceof ApiError && err.code === "invalid_email") setEmailError(t("people.invite.invalidEmail"));
      else if (err instanceof ApiError && err.code === "unknown_role") setRoleError(t("people.invite.unknownRole"));
      else setAlert(problemText(err));
    } finally {
      setBusy(false);
    }
  }

  if (link) {
    return (
      <Modal
        open
        title={t("people.invite.title")}
        onClose={onClose}
        dismissible={false} // the link is shown once: only Done or the close button may end this view
        footer={
          <Button variant="primary" onClick={onClose}>
            {t("people.invite.done")}
          </Button>
        }
      >
        <div className={styles.stack}>
          {link.mailed && <InlineAlert tone="success">{t("people.mailed", { email: link.email })}</InlineAlert>}
          {!link.mailed && mailOn && <InlineAlert tone="warning">{t("people.mailFailed")}</InlineAlert>}
          <CopyLink label={t("people.invite.link")} url={link.url} />
          <p className={styles.note}>{t(mailOn ? "people.invite.expires" : "people.invite.sendIt", { date: link.until })}</p>
        </div>
      </Modal>
    );
  }

  return (
    <Modal
      open
      title={t("people.invite.title")}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>{t("people.invite.cancel")}</Button>
          <Button variant="primary" loading={busy} loadingLabel={t("people.invite.submitting")} onClick={() => void submit()}>
            {t("people.invite.submit")}
          </Button>
        </>
      }
    >
      <form
        className={styles.stack}
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        <p className={styles.note}>{t("people.invite.intro")}</p>
        {alert && <InlineAlert tone="error">{alert}</InlineAlert>}
        <TextField
          label={t("people.invite.email")}
          type="email"
          autoComplete="off"
          required
          value={email}
          error={emailError}
          onChange={(e) => setEmail(e.target.value)}
        />
        <Select
          label={t("people.invite.role")}
          required
          options={roles}
          value={roleId}
          error={roleError}
          placeholder={t("people.role.none")}
          onChange={setRoleId}
        />
        {siteLocales && <LocalePicker locales={siteLocales} value={locales} onChange={setLocales} name={t("people.locales.they")} />}
        <p className={styles.note}>{t("people.invite.newAccount")}</p>
      </form>
    </Modal>
  );
}
