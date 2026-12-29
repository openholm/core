import { useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useState } from "react";
import { api } from "../api/client";
import { ApiError, unwrap } from "../api/errors";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, InlineAlert, Modal, Table, TextField, useConfirm } from "../ui";
import type { MenuItem, TableColumn } from "../ui";
import type { UrlMode } from "../content/address";
import styles from "./area.module.css";
import { PageHead } from "./PageHead";
import { UrlModeSelect } from "./UrlModeSelect";
import type { Locale } from "./useLocales";
import { localesKey, useLocales } from "./useLocales";

// A language's own name ("uk" → "Українська"); the code when the browser has none.
export function languageName(code: string): string {
  try {
    const name = new Intl.DisplayNames([code], { type: "language" }).of(code);
    return name && name !== code ? name.charAt(0).toLocaleUpperCase(code) + name.slice(1) : code;
  } catch {
    return code;
  }
}

// /settings/languages: list, add, hide and show. No rename, merge, delete or "Make default".
export function Languages() {
  const { site, manifest } = useShell();
  const client = useQueryClient();
  const locales = useLocales(site.id);
  const { confirm, dialog } = useConfirm();
  const [adding, setAdding] = useState(false);
  const [failed, setFailed] = useState<{ code: string; hidden: boolean } | null>(null);
  // The mode as last saved here; the manifest's until then.
  const [savedMode, setSavedMode] = useState<UrlMode | null>(null);
  const [modeFailed, setModeFailed] = useState(false);
  const mode: UrlMode = savedMode ?? manifest.site.urlMode;
  const list = locales.data ?? [];
  const def = list.find((l) => l.default);

  // Languages show in the editor's chips, the Sites list and the settings rows.
  const refresh = (next: Locale[]) => {
    client.setQueryData(localesKey(site.id), next);
    void client.invalidateQueries({ queryKey: ["sites"] });
    void client.invalidateQueries({ queryKey: ["entries"] });
    void client.invalidateQueries({ queryKey: ["entry"] });
  };

  async function setHidden(code: string, hidden: boolean) {
    setFailed(null);
    try {
      refresh(unwrap(await api.PUT("/sites/{site}/locales/{code}", { params: { path: { site: site.id, code } }, body: { hidden } })) ?? []);
    } catch {
      setFailed({ code, hidden });
    }
  }

  async function hide(code: string) {
    const ok = await confirm({
      title: t("languages.hideTitle", { code }),
      message: <p className={styles.dialogText}>{t("languages.hideBody")}</p>,
      confirmLabel: t("languages.hideButton", { code }),
    });
    if (ok) await setHidden(code, true);
  }

  // Every address of the site changes with the mode, so the lists, the editor and the manifest are read again.
  async function changeMode(next: UrlMode) {
    if (next === mode) return;
    setModeFailed(false);
    const ok = await confirm({
      title: t("urlMode.confirmTitle"),
      message: <p className={styles.dialogText}>{t("urlMode.confirmBody")}</p>,
      confirmLabel: t("urlMode.confirmButton"),
      safeFocus: true,
    });
    if (!ok) return;
    try {
      const out = unwrap(await api.PUT("/sites/{site}/url-mode", { params: { path: { site: site.id } }, body: { urlMode: next } }));
      setSavedMode(out.urlMode);
      for (const key of ["manifest", "sites", "entries", "entry", "trash"]) void client.invalidateQueries({ queryKey: [key] });
    } catch {
      setModeFailed(true);
    }
  }

  const columns: TableColumn<Locale>[] = [
    { key: "code", header: t("languages.col.code"), width: "96px", render: (l) => <span className={styles.mono}>{l.code}</span> },
    { key: "name", header: t("languages.col.name"), render: (l) => languageName(l.code) },
    { key: "role", header: t("languages.col.role"), render: (l) => <span className={styles.nowrap}>{l.default ? t("languages.default") : <span className={styles.muted}>—</span>}</span> },
    { key: "documents", header: t("languages.col.documents"), render: (l) => <span className={styles.nowrap}>{l.documents}</span> },
    {
      key: "admin",
      header: t("languages.col.admin"),
      render: (l) => <span className={styles.nowrap}>{l.hidden ? <span className={styles.muted}>{t("languages.hidden")}</span> : t("languages.shown")}</span>,
    },
  ];
  const actions = (l: Locale): MenuItem[] => {
    if (l.default) return [];
    return l.hidden
      ? [{ id: "show", label: t("languages.show"), onSelect: () => void setHidden(l.code, false) }]
      : [{ id: "hide", label: t("languages.hide"), onSelect: () => void hide(l.code) }];
  };

  const sub = list.length === 1 ? t("languages.sub.one") : list.length > 1 ? t("languages.sub.other", { n: list.length, code: def?.code ?? "" }) : undefined;
  return (
    <div className={styles.page}>
      <PageHead
        crumb={t("area.crumb", { site: site.name })}
        title={t("languages.title")}
        sub={sub}
        actions={
          <Button variant="primary" icon={<Plus size={16} />} onClick={() => setAdding(true)}>
            {t("languages.add")}
          </Button>
        }
      />
      {failed && (
        <InlineAlert
          tone="error"
          action={
            <Button size="sm" onClick={() => void setHidden(failed.code, failed.hidden)}>
              {t("common.retry")}
            </Button>
          }
        >
          <b>{t(failed.hidden ? "languages.hideFailed" : "languages.showFailed", { code: failed.code })}</b>{" "}
          {t(failed.hidden ? "languages.hideFailedBody" : "languages.showFailedBody", { code: failed.code })}
        </InlineAlert>
      )}
      {list.length === 1 && (
        <InlineAlert>
          <b>{t("languages.one.title")}</b> {t("languages.one.body")}
        </InlineAlert>
      )}
      {locales.isError ? (
        <InlineAlert tone="error" action={<Button size="sm" onClick={() => void locales.refetch()}>{t("common.retry")}</Button>}>
          {t("languages.loadFailed")}
        </InlineAlert>
      ) : (
        <Table
          label={t("languages.title")}
          columns={columns}
          rows={list}
          getKey={(l) => l.code}
          rowActions={actions}
          rowLabel={(l) => l.code}
          loading={locales.isPending}
          phoneRow={(l) => ({
            title: languageName(l.code),
            line: t("languages.phoneLine", {
              code: l.code,
              state: l.default ? t("languages.default") : l.hidden ? t("languages.hidden") : t("languages.shown"),
              documents: l.documents === 1 ? t("languages.documents.one") : t("languages.documents.other", { n: l.documents }),
            }),
          })}
        />
      )}
      {modeFailed && (
        <InlineAlert tone="error">
          <b>{t("urlMode.failed")}</b> {t("urlMode.failedBody")}
        </InlineAlert>
      )}
      <UrlModeSelect value={mode} onChange={(next) => void changeMode(next)} />
      <p className={styles.note}>{t("languages.note")}</p>
      {adding && <AddLanguage onClose={() => setAdding(false)} onAdded={refresh} />}
      {dialog}
    </div>
  );
}

function AddLanguage({ onClose, onAdded }: { onClose: () => void; onAdded: (next: Locale[]) => void }) {
  const { site } = useShell();
  const [code, setCode] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const trimmed = code.trim();

  async function add() {
    setBusy(true);
    setError(undefined);
    try {
      onAdded(unwrap(await api.POST("/sites/{site}/locales", { params: { path: { site: site.id } }, body: { code: trimmed } })) ?? []);
      onClose();
    } catch (err) {
      // A refusal (taken, not a code, a page already at /<code>) is said at the field.
      const at = err instanceof ApiError ? err.problem?.errors?.find((e) => e.location === "/code") : undefined;
      setError(at?.message ?? t("problem.generic"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open
      title={t("languages.addTitle", { site: site.name })}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>{t("ui.cancel")}</Button>
          <Button variant="primary" disabled={trimmed === ""} loading={busy} onClick={() => void add()}>
            {trimmed === "" ? t("languages.addEmpty") : t("languages.addButton", { code: trimmed })}
          </Button>
        </>
      }
    >
      <form
        className={styles.dialogBody}
        onSubmit={(e) => {
          e.preventDefault();
          if (trimmed !== "") void add();
        }}
      >
        <p className={styles.dialogText}>{t("languages.addText")}</p>
        <TextField
          label={t("languages.field")}
          value={code}
          maxLength={16}
          autoComplete="off"
          spellCheck={false}
          error={error}
          hint={trimmed !== "" && languageName(trimmed) !== trimmed ? t("languages.fieldName", { code: trimmed, name: languageName(trimmed) }) : t("languages.fieldHint")}
          onChange={(e) => {
            setCode(e.target.value);
            setError(undefined);
          }}
        />
        <p className={styles.dialogText}>{t("languages.addNote")}</p>
      </form>
    </Modal>
  );
}
