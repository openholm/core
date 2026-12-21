import { useState } from "react";
import { ApiError } from "../api/errors";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, Checkbox, CodeBlock, InlineAlert, Modal, Segmented, Select, TextField } from "../ui";
import { apiTime, mcpUrl, snippets, useTokenActions } from "./api";
import styles from "./tokens.module.css";

interface Props {
  open: boolean;
  onClose: () => void;
}

export function NewTokenDialog({ open, onClose }: Props) {
  // Mounted only while open: every opening starts with an empty form, and closing drops the secret with it.
  return open ? <Form onClose={onClose} /> : null;
}

type Expiry = "never" | "30" | "90" | "date";
type Errors = Partial<Record<"name" | "sites" | "date", string>>;

const DAY = 24 * 3600 * 1000;

// The end of the chosen day in the browser's zone, as the API's UTC time; undefined for an empty or invalid value.
function endOfDay(value: string): string | undefined {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value);
  if (!m) return undefined;
  const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]), 23, 59, 59);
  return Number.isNaN(d.getTime()) ? undefined : apiTime(d);
}

function Form({ onClose }: { onClose: () => void }) {
  const { me } = useShell();
  const actions = useTokenActions();
  const [name, setName] = useState("");
  const [mode, setMode] = useState<"all" | "chosen">("all");
  const [chosen, setChosen] = useState<ReadonlySet<number>>(new Set());
  const [mayPublish, setMayPublish] = useState(false);
  const [mayChangeSettings, setMayChangeSettings] = useState(false);
  const [expiry, setExpiry] = useState<Expiry>("never");
  const [date, setDate] = useState("");
  const [errors, setErrors] = useState<Errors>({});
  const [alert, setAlert] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [secret, setSecret] = useState<string>();

  const toggle = (id: number, on: boolean) =>
    setChosen((s) => {
      const next = new Set(s);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });

  async function submit() {
    if (busy) return;
    const found: Errors = {};
    const trimmed = name.trim();
    if (trimmed === "") found.name = t("tokens.dialog.nameRequired");
    if (mode === "chosen" && chosen.size === 0) found.sites = t("tokens.dialog.sitesRequired");
    let expiresAt: string | null = null;
    if (expiry === "30" || expiry === "90") expiresAt = apiTime(new Date(Date.now() + Number(expiry) * DAY));
    if (expiry === "date") {
      expiresAt = endOfDay(date) ?? null;
      if (expiresAt === null) found.date = t("tokens.dialog.dateRequired");
    }
    setErrors(found);
    setAlert(undefined);
    if (Object.keys(found).length > 0) return;

    setBusy(true);
    try {
      const sites = mode === "chosen" ? me.sites.filter((s) => chosen.has(s.id)).map((s) => s.id) : [];
      const res = await actions.create({ name: trimmed, allSites: mode === "all", sites, mayPublish, mayChangeSettings, expiresAt });
      setSecret(res.secret);
    } catch (err) {
      setBusy(false);
      if (err instanceof ApiError && err.code === "name_taken") {
        setErrors({ name: t("tokens.dialog.nameTaken") });
      } else if (err instanceof ApiError && err.status === 422) {
        // Refusals are said at their field; a pointer elsewhere goes to the alert.
        const at: Errors = {};
        const other: string[] = [];
        for (const e of err.problem?.errors ?? []) {
          const loc = e.location ?? "";
          if (loc === "/name") at.name ??= e.message;
          else if (loc === "/sites" || loc.startsWith("/sites/")) at.sites ??= e.message;
          else if (loc === "/expiresAt") at.date ??= e.message;
          else if (e.message) other.push(e.message);
        }
        setErrors(at);
        if (other.length > 0 || Object.keys(at).length === 0) setAlert(other.join(" ") || t("tokens.dialog.failed"));
      } else {
        setAlert(t("tokens.dialog.failed"));
      }
    }
  }

  if (secret !== undefined) return <Created secret={secret} onClose={onClose} />;

  return (
    <Modal
      open
      title={t("tokens.dialog.title")}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>{t("tokens.dialog.cancel")}</Button>
          <Button variant="primary" loading={busy} loadingLabel={t("tokens.dialog.submitting")} onClick={() => void submit()}>
            {t("tokens.dialog.submit")}
          </Button>
        </>
      }
    >
      <form
        className={styles.form}
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        <p className={styles.note}>{t("tokens.dialog.intro")}</p>
        {alert && <InlineAlert tone="error">{alert}</InlineAlert>}
        <TextField
          label={t("tokens.dialog.name")}
          hint={t("tokens.dialog.nameHint")}
          autoComplete="off"
          required
          maxLength={80}
          value={name}
          error={errors.name}
          onChange={(e) => setName(e.target.value)}
        />
        <div className={styles.group}>
          <span className={styles.groupLabel}>{t("tokens.dialog.sites")}</span>
          <Segmented
            label={t("tokens.dialog.sites")}
            options={[
              { value: "all", label: t("tokens.dialog.sitesAll") },
              { value: "chosen", label: t("tokens.dialog.sitesChosen") },
            ]}
            value={mode}
            onChange={(v) => setMode(v === "chosen" ? "chosen" : "all")}
          />
          {mode === "chosen" && (
            <div className={styles.sites} role="group" aria-label={t("tokens.dialog.sitesList")}>
              {me.sites.map((s) => (
                <Checkbox key={s.id} label={s.name} checked={chosen.has(s.id)} onChange={(on) => toggle(s.id, on)} />
              ))}
            </div>
          )}
          {errors.sites && <p className={styles.error}>{errors.sites}</p>}
        </div>
        <div className={styles.group}>
          <Checkbox label={t("tokens.dialog.mayPublish")} checked={mayPublish} onChange={setMayPublish} />
          <p className={styles.hint}>{t("tokens.dialog.mayPublishHelp")}</p>
        </div>
        <div className={styles.group}>
          <Checkbox label={t("tokens.dialog.maySettings")} checked={mayChangeSettings} onChange={setMayChangeSettings} />
          <p className={styles.hint}>{t("tokens.dialog.maySettingsHelp")}</p>
        </div>
        <Select
          label={t("tokens.dialog.expires")}
          options={[
            { value: "never", label: t("tokens.dialog.expires.never") },
            { value: "30", label: t("tokens.dialog.expires.30") },
            { value: "90", label: t("tokens.dialog.expires.90") },
            { value: "date", label: t("tokens.dialog.expires.date") },
          ]}
          value={expiry}
          onChange={(v) => setExpiry((v || "never") as Expiry)}
        />
        {expiry === "date" && (
          <TextField
            label={t("tokens.dialog.expiresDate")}
            type="date"
            required
            value={date}
            error={errors.date}
            onChange={(e) => setDate(e.target.value)}
          />
        )}
      </form>
    </Modal>
  );
}

// The secret is shown here and nowhere else; closing the dialog unmounts it.
function Created({ secret, onClose }: { secret: string; onClose: () => void }) {
  const text = snippets(mcpUrl());
  return (
    <Modal
      open
      size="wide"
      title={t("tokens.created.title")}
      onClose={onClose}
      dismissible={false} // the secret is shown once: only Done or the close button may end this view
      footer={
        <Button variant="primary" onClick={onClose}>
          {t("tokens.created.done")}
        </Button>
      }
    >
      <div className={styles.form}>
        <div className={styles.group}>
          <span className={styles.groupLabel}>{t("tokens.created.secret")}</span>
          <CodeBlock code={`export OPENHOLM_TOKEN=${secret}`} />
          <InlineAlert tone="warning">{t("tokens.created.warning")}</InlineAlert>
        </div>
        <div className={styles.group}>
          <span className={styles.groupLabel}>{t("tokens.created.setup")}</span>
          <p className={styles.note}>{t("tokens.created.setupNote")}</p>
        </div>
        <Snippet title={t("tokens.created.claude")} file={t("tokens.created.claudeFile")} code={text.claude} />
        <Snippet title={t("tokens.created.codex")} file={t("tokens.created.codexFile")} code={text.codex} />
        <Snippet title={t("tokens.created.opencode")} file={t("tokens.created.opencodeFile")} code={text.opencode} />
      </div>
    </Modal>
  );
}

function Snippet({ title, file, code }: { title: string; file: string; code: string }) {
  return (
    <div className={styles.group}>
      <div className={styles.snippetHead}>
        <h3 className={styles.snippetTitle}>{title}</h3>
        <span className={styles.note}>{file}</span>
      </div>
      <CodeBlock code={code} />
    </div>
  );
}
