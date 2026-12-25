import { useQueryClient } from "@tanstack/react-query";
import { ClipboardList, Plus } from "lucide-react";
import { useId, useState } from "react";
import { Link, useNavigate } from "react-router";
import { ApiError } from "../api/errors";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, EmptyState, InlineAlert, Modal, Segmented, Table, TextField } from "../ui";
import type { TableColumn } from "../ui";
import { PageHead } from "../settings/PageHead";
import area from "../settings/area.module.css";
import type { FormRow, Preset } from "./api";
import { formCalls, formsKey, pageLabels, useForms } from "./api";
import styles from "./forms-builder.module.css";

const PRESETS: Preset[] = ["contact", "order", "blank"];

// /forms: the site's forms with their messages, who is notified and where they are used.
export function FormsList() {
  const { site } = useShell();
  const list = useForms(site.id);
  const [adding, setAdding] = useState(false);
  const mail = list.data?.mail ?? true;
  const telegram = list.data?.telegram ?? true;

  const columns: TableColumn<FormRow>[] = [
    {
      key: "name",
      header: t("formList.name"),
      render: (f) => (
        <Link to={`/forms/${f.id}`} className={styles.link}>
          <b>{f.name}</b>
        </Link>
      ),
    },
    { key: "fields", header: t("formList.fields"), render: (f) => <span className={styles.muted}>{f.fieldLabels.length > 0 ? f.fieldLabels.join(", ") : "—"}</span> },
    {
      key: "messages",
      header: t("formList.messages"),
      render: (f) =>
        f.messages === 0 ? (
          <span className={styles.muted}>0</span>
        ) : (
          <span className={area.nowrap}>
            {f.messages}
            {f.unread > 0 && <span className={styles.muted}> · {t("formList.unread", { n: f.unread })}</span>}
          </span>
        ),
    },
    {
      key: "notify",
      header: t("formList.notify"),
      render: (f) => {
        const chips = [];
        if (f.notifyEmails.length > 0)
          chips.push(
            mail ? (
              <span key="e" className={styles.chip}>
                {t("formBuilder.channel.email")}
              </span>
            ) : (
              <span key="e" className={`${styles.chip} ${styles.chipWarn}`}>
                {t("formList.noSmtp")}
              </span>
            ),
          );
        if (f.telegramChatId !== "")
          chips.push(
            telegram ? (
              <span key="t" className={styles.chip}>
                {t("formBuilder.channel.telegram")}
              </span>
            ) : (
              <span key="t" className={`${styles.chip} ${styles.chipWarn}`}>
                {t("formList.noBot")}
              </span>
            ),
          );
        return chips.length > 0 ? <span className={styles.chips}>{chips}</span> : <span className={styles.muted}>—</span>;
      },
    },
    {
      key: "usedOn",
      header: t("formList.usedOn"),
      render: (f) =>
        f.usedOn.length === 0 ? (
          <span className={`${styles.chip} ${styles.chipWarn}`}>{t("formBuilder.notOnPage")}</span>
        ) : (
          <span className={styles.chips}>
            {pageLabels(f.usedOn).map(({ page, label }) => (
              <span key={`${page.id}-${page.locale}`} className={styles.pagePath}>
                {label}
              </span>
            ))}
          </span>
        ),
    },
  ];

  return (
    <div className={area.page}>
      <PageHead
        crumb={t("area.crumbContent", { site: site.name })}
        title={t("formList.title")}
        actions={
          <Button variant="primary" icon={<Plus size={16} />} onClick={() => setAdding(true)}>
            {t("formList.new")}
          </Button>
        }
      />
      {list.isError ? (
        <InlineAlert tone="error" action={<Button size="sm" onClick={() => void list.refetch()}>{t("common.retry")}</Button>}>
          {t("formList.loadFailed")}
        </InlineAlert>
      ) : (
        <Table
          label={t("formList.title")}
          columns={columns}
          rows={list.data?.forms ?? []}
          getKey={(f) => f.id}
          loading={list.isPending}
          phoneRow={(f) => ({
            title: f.name,
            status: f.unread > 0 && <span className={styles.muted}>{t("formList.unread", { n: f.unread })}</span>,
            line: f.usedOn.length === 0 ? t("formBuilder.notOnPage") : pageLabels(f.usedOn).map((p) => p.label).join(", "),
            to: `/forms/${f.id}`,
          })}
          empty={<EmptyState icon={<ClipboardList size={24} />} title={t("formList.empty.title")} description={t("formList.empty.body")} />}
        />
      )}
      {adding && <NewFormDialog onClose={() => setAdding(false)} />}
    </div>
  );
}

// "New form…": a name and what the form starts with.
function NewFormDialog({ onClose }: { onClose: () => void }) {
  const { site } = useShell();
  const client = useQueryClient();
  const navigate = useNavigate();
  const [name, setName] = useState("");
  const [preset, setPreset] = useState<Preset>("contact");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const formId = useId();

  async function create() {
    setBusy(true);
    setError(undefined);
    try {
      const made = await formCalls(site.id).create({ name: name.trim(), preset });
      void client.invalidateQueries({ queryKey: formsKey(site.id) });
      void navigate(`/forms/${made.id}`);
    } catch (err) {
      const found = err instanceof ApiError && err.status === 422 ? err.problem?.errors?.find((e) => e.location === "/name")?.message : undefined;
      setError(found ?? (err instanceof ApiError && err.status === 422 ? (err.problem?.errors?.[0]?.message ?? t("list.failed")) : t("list.failed")));
      setBusy(false);
    }
  }

  return (
    <Modal
      open
      title={t("formList.new")}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>{t("ui.cancel")}</Button>
          <Button type="submit" form={formId} variant="primary" loading={busy} disabled={name.trim() === ""}>
            {t("formList.create")}
          </Button>
        </>
      }
    >
      <form
        id={formId}
        className={area.dialogBody}
        onSubmit={(e) => {
          e.preventDefault();
          if (name.trim() !== "") void create();
        }}
      >
        <TextField label={t("formList.nameLabel")} value={name} maxLength={80} error={error} onChange={(e) => setName(e.target.value)} />
        <div className={styles.fieldBlock}>
          <span className={styles.subLabel}>{t("formList.preset")}</span>
          <Segmented label={t("formList.preset")} value={preset} onChange={(v) => setPreset(v as Preset)} options={PRESETS.map((p) => ({ value: p, label: t(`formList.preset.${p}`) }))} />
          <p className={styles.help}>{t(`formList.preset.${preset}.fields`)}</p>
        </div>
      </form>
    </Modal>
  );
}
