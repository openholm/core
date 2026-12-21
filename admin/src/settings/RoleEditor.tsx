import { useState } from "react";
import { api } from "../api/client";
import { ApiError, unwrap } from "../api/errors";
import { t } from "../i18n/t";
import { Button, InlineAlert, Modal, TextField, useToast } from "../ui";
import type { Role } from "./api";
import { problemText, useRefresh } from "./api";
import styles from "./settings.module.css";

interface Props {
  // Undefined: a new role; otherwise this role is renamed and keeps `keep` as its permissions.
  role?: Role;
  keep?: string[];
  onClose: () => void;
}

// Name dialog for "New role" and "Rename". What a role can do is ticked in the matrix.
export function RoleEditor({ role, keep = [], onClose }: Props) {
  const toast = useToast();
  const refresh = useRefresh();
  const [name, setName] = useState(role?.name ?? "");
  const [nameError, setNameError] = useState<string>();
  const [alert, setAlert] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function submit() {
    if (busy) return;
    const trimmed = name.trim();
    setAlert(undefined);
    setNameError(trimmed === "" ? t("roles.editor.empty") : undefined);
    if (trimmed === "") return;
    setBusy(true);
    try {
      if (role) {
        unwrap(await api.PUT("/roles/{role}", { params: { path: { role: role.id } }, body: { name: trimmed, permissions: keep } }));
      } else {
        unwrap(await api.POST("/roles", { body: { name: trimmed, permissions: [] } }));
      }
      toast.push({ tone: "success", message: t(role ? "roles.editor.renamed" : "roles.editor.created") });
      await Promise.all([refresh.roles(), refresh.people()]);
      onClose();
    } catch (err) {
      if (err instanceof ApiError && err.code === "role_name_taken") setNameError(t("roles.editor.taken"));
      else if (err instanceof ApiError && err.code === "invalid_name") setNameError(t("roles.editor.empty"));
      else setAlert(problemText(err));
      setBusy(false);
    }
  }

  return (
    <Modal
      open
      title={role ? t("roles.editor.rename") : t("roles.editor.new")}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>{t("ui.cancel")}</Button>
          <Button variant="primary" loading={busy} loadingLabel={t("roles.saving")} onClick={() => void submit()}>
            {role ? t("roles.editor.renameSubmit") : t("roles.editor.create")}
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
        {alert && <InlineAlert tone="error">{alert}</InlineAlert>}
        <TextField
          label={t("roles.editor.name")}
          required
          maxLength={100}
          autoComplete="off"
          value={name}
          error={nameError}
          onChange={(e) => setName(e.target.value)}
        />
      </form>
    </Modal>
  );
}
