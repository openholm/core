import { useState } from "react";
import { api } from "../api/client";
import { expectOk, unwrap } from "../api/errors";
import { useAuthState } from "../auth/useSession";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, InlineAlert, Modal, Select, useConfirm, useToast } from "../ui";
import type { SelectOption } from "../ui";
import { CopyLink } from "./CopyLink";
import { LocalePicker, sameLocales } from "./LocalePicker";
import type { Person } from "./api";
import { problemText, useRefresh } from "./api";
import styles from "./settings.module.css";
import { useLocales } from "./useLocales";

interface Props {
  person: Person;
  roles: SelectOption[];
  onClose: () => void;
}

// One person on the current site: role, access, and (owners only) the account itself.
export function PersonDrawer({ person, roles, onClose }: Props) {
  const { me, site } = useShell();
  const toast = useToast();
  const refresh = useRefresh();
  const { confirm, dialog } = useConfirm();
  const [roleId, setRoleId] = useState(person.roleId === 0 ? "" : String(person.roleId));
  const current = person.locales ?? [];
  const [locales, setLocales] = useState<string[]>(current);
  const siteLocales = useLocales(site.id).data;
  const [alert, setAlert] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [reset, setReset] = useState<{ url: string; mailed: boolean }>();
  const mailOn = useAuthState().data?.mail === true;
  const self = person.id === me.id;
  const sitePath = { site: site.id, user: person.id };
  const name = person.name || person.email;

  // Runs one call: shows what failed inline, refreshes the lists after a success.
  async function run(call: () => Promise<void>, after?: () => void) {
    setAlert(undefined);
    setBusy(true);
    try {
      await call();
      await Promise.all([refresh.people(), refresh.roles()]);
      after?.();
    } catch (err) {
      setAlert(problemText(err));
    } finally {
      setBusy(false);
    }
  }

  const localesChanged = !sameLocales(locales, current);
  // The languages go with the role only when they changed (absent keeps the current limit); [] lifts it.
  const saveRole = () =>
    run(async () => {
      expectOk(
        await api.PUT("/sites/{site}/people/{user}", {
          params: { path: sitePath },
          body: { roleId: Number(roleId), ...(localesChanged ? { locales } : {}) },
        }),
      );
      toast.push({ tone: "success", message: t("people.drawer.roleSaved") });
    });

  async function remove() {
    const ok = await confirm({
      title: t("people.remove.title"),
      message: t("people.remove.body", { name }),
      confirmLabel: t("people.remove"),
      destructive: true,
    });
    if (!ok) return;
    await run(
      async () => expectOk(await api.DELETE("/sites/{site}/people/{user}", { params: { path: sitePath } })),
      () => {
        toast.push({ tone: "success", message: t("people.removed") });
        onClose();
      },
    );
  }

  async function toggleDisabled() {
    const disabling = !person.disabled;
    const key = disabling ? "disable" : "enable";
    const ok = await confirm({
      title: t(`people.${key}.title`),
      message: t(`people.${key}.body`, { name }),
      confirmLabel: t(`people.${key}`),
      destructive: disabling,
    });
    if (!ok) return;
    await run(async () => {
      expectOk(await api.PUT("/users/{user}/disabled", { params: { path: { user: person.id } }, body: { disabled: disabling } }));
      toast.push({ tone: "success", message: t(disabling ? "people.disabled" : "people.enabled") });
    });
  }

  const resetLink = () =>
    run(async () => {
      const res = unwrap(await api.POST("/users/{user}/reset-link", { params: { path: { user: person.id } } }));
      setReset({ url: res.url, mailed: res.mailed === true });
    });

  return (
    <>
      <Modal
        open
        title={name}
        onClose={onClose}
        footer={<Button onClick={onClose}>{t("people.drawer.close")}</Button>}
      >
        <div className={styles.stack}>
          <p className={styles.note}>{person.email}</p>
          {alert && <InlineAlert tone="error">{alert}</InlineAlert>}
          {person.isOwner && <InlineAlert tone="info">{t("people.drawer.ownerNote")}</InlineAlert>}

          <section className={styles.section}>
            <Select
              label={t("people.drawer.role")}
              options={roles}
              value={roleId}
              placeholder={t("people.role.none")}
              disabled={self}
              hint={self ? t("people.drawer.selfNote") : person.roleId === 0 ? t("people.drawer.noRole") : undefined}
              onChange={setRoleId}
            />
            {siteLocales && <LocalePicker locales={siteLocales} value={locales} onChange={setLocales} name={name} />}
            <div>
              <Button
                variant="primary"
                disabled={busy || self || roleId === "" || (roleId === String(person.roleId) && !localesChanged)}
                onClick={() => void saveRole()}
              >
                {t("people.drawer.saveRole")}
              </Button>
            </div>
          </section>

          {me.isOwner && (
            <section className={styles.section}>
              <h3 className={styles.sectionTitle}>{t("people.account")}</h3>
              <div className={styles.buttons}>
                {!self && (
                  <Button disabled={busy} onClick={() => void toggleDisabled()}>
                    {person.disabled ? t("people.enable") : t("people.disable")}
                  </Button>
                )}
                <Button disabled={busy} onClick={() => void resetLink()}>
                  {t("people.reset")}
                </Button>
              </div>
              {reset && (
                <>
                  {reset.mailed && <InlineAlert tone="success">{t("people.mailed", { email: person.email })}</InlineAlert>}
                  {!reset.mailed && mailOn && <InlineAlert tone="warning">{t("people.mailFailed")}</InlineAlert>}
                  <CopyLink label={t("people.reset.link")} url={reset.url} />
                  <p className={styles.note}>{t(mailOn ? "people.reset.noteMail" : "people.reset.note")}</p>
                </>
              )}
            </section>
          )}

          {!self && person.roleId !== 0 && (
            <section className={styles.section}>
              <div>
                <Button variant="danger" disabled={busy} onClick={() => void remove()}>
                  {t("people.remove")}
                </Button>
              </div>
            </section>
          )}
        </div>
      </Modal>
      {dialog}
    </>
  );
}
