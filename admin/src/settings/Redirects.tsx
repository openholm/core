import { useQueryClient } from "@tanstack/react-query";
import { ArrowRight, Plus, Shuffle } from "lucide-react";
import { useId, useState } from "react";
import { ApiError } from "../api/errors";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, EmptyState, InlineAlert, Modal, Table, TextField, useConfirm, useToast } from "../ui";
import type { MenuItem, TableColumn } from "../ui";
import styles from "./area.module.css";
import { PageHead } from "./PageHead";
import type { Redirect, RedirectBody } from "./redirectsApi";
import { redirectCalls, redirectsKey, useRedirects } from "./redirectsApi";

// /settings/redirects: the site's manual redirects. Automatic ones (a changed page address) live in the page's slug
// history and are not listed.
export function Redirects() {
  const { site } = useShell();
  const client = useQueryClient();
  const toast = useToast();
  const { confirm, dialog } = useConfirm();
  const list = useRedirects(site.id);
  const [query, setQuery] = useState("");
  // null: closed; a redirect: editing it; "new": adding one.
  const [editing, setEditing] = useState<Redirect | "new" | null>(null);
  const calls = redirectCalls(site.id);

  const q = query.trim().toLowerCase();
  const rows = (list.data ?? []).filter((r) => q === "" || r.from.toLowerCase().includes(q) || r.to.toLowerCase().includes(q));

  async function remove(r: Redirect) {
    const ok = await confirm({
      title: t("redirects.deleteTitle", { from: r.from }),
      message: <p className={styles.dialogText}>{t("redirects.deleteBody", { from: r.from })}</p>,
      confirmLabel: t("redirects.deleteButton"),
      destructive: true,
    });
    if (!ok) return;
    try {
      await calls.remove(r.id);
      toast.push({ message: t("redirects.deleted"), tone: "success" });
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 404)) toast.push({ message: t("list.failed"), tone: "error" });
    }
    void client.invalidateQueries({ queryKey: redirectsKey(site.id) });
  }

  const columns: TableColumn<Redirect>[] = [
    { key: "from", header: t("redirects.from"), render: (r) => <span className={styles.mono}>{r.from}</span> },
    { key: "arrow", header: "", width: "24px", render: () => <ArrowRight size={14} className={styles.muted} aria-hidden="true" /> },
    { key: "to", header: t("redirects.to"), render: (r) => <span className={styles.mono}>{r.to}</span> },
    {
      key: "added",
      header: "",
      width: "280px",
      render: (r) => (
        <span className={`${styles.muted} ${styles.nowrap}`}>
          {r.createdByName
            ? t("redirects.added", { date: formatDateTime(r.createdAt), name: r.createdByName })
            : t("redirects.addedAnon", { date: formatDateTime(r.createdAt) })}
        </span>
      ),
    },
  ];
  const actions = (r: Redirect): MenuItem[] => [
    { id: "edit", label: t("redirects.edit"), onSelect: () => setEditing(r) },
    { id: "delete", label: t("redirects.delete"), danger: true, onSelect: () => void remove(r) },
  ];
  const isEmpty = list.data?.length === 0;
  const add = (
    <Button variant="primary" icon={<Plus size={16} />} onClick={() => setEditing("new")}>
      {t("redirects.new")}
    </Button>
  );

  return (
    <div className={styles.page}>
      <PageHead crumb={t("area.crumb", { site: site.name })} title={t("redirects.title")} sub={t("redirects.sub")} actions={add} />
      <p className={styles.intro}>{t("redirects.auto")}</p>
      {list.isError ? (
        <InlineAlert tone="error" action={<Button size="sm" onClick={() => void list.refetch()}>{t("common.retry")}</Button>}>
          {t("redirects.loadFailed")}
        </InlineAlert>
      ) : (
        <>
          {!isEmpty && (
            <div className={styles.toolbar}>
              <div className={styles.search}>
                <TextField label={t("redirects.search")} type="search" value={query} onChange={(e) => setQuery(e.target.value)} />
              </div>
            </div>
          )}
          <Table
            label={t("redirects.title")}
            columns={columns}
            rows={rows}
            getKey={(r) => r.id}
            rowActions={actions}
            rowLabel={(r) => r.from}
            loading={list.isPending}
            empty={
              isEmpty ? (
                <EmptyState icon={<Shuffle size={24} />} title={t("redirects.empty.title")} description={t("redirects.empty.body")} />
              ) : (
                <p className={styles.muted}>{t("redirects.noMatch", { query })}</p>
              )
            }
          />
        </>
      )}
      {editing && (
        <RedirectDialog
          redirect={editing === "new" ? undefined : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            toast.push({ message: t("redirects.saved"), tone: "success" });
            void client.invalidateQueries({ queryKey: redirectsKey(site.id) });
          }}
        />
      )}
      {dialog}
    </div>
  );
}

function RedirectDialog({ redirect, onClose, onSaved }: { redirect?: Redirect; onClose: () => void; onSaved: () => void }) {
  const { site } = useShell();
  const [body, setBody] = useState<RedirectBody>({ from: redirect?.from ?? "", to: redirect?.to ?? "" });
  const [errors, setErrors] = useState<Record<string, string>>({});
  // A problem that is not at a field: a refusal elsewhere in the body, or no answer.
  const [problem, setProblem] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const calls = redirectCalls(site.id);
  const formId = useId();

  async function save() {
    setBusy(true);
    setProblem(null);
    try {
      if (redirect) await calls.update(redirect.id, body);
      else await calls.create(body);
      onSaved();
    } catch (err) {
      // Refusals (a loop, a chain, a live page at the old address, an unreachable one) are said at their field.
      const found: Record<string, string> = {};
      const other: string[] = [];
      if (err instanceof ApiError && err.status === 422) {
        for (const e of err.problem?.errors ?? []) {
          if (e.location === "/from" || e.location === "/to") found[e.location] ??= e.message ?? "";
          else if (e.message) other.push(e.message);
        }
      }
      setErrors(found);
      setProblem(other.length > 0 ? other.join(" ") : Object.keys(found).length === 0 ? t("list.failed") : null);
    } finally {
      setBusy(false);
    }
  }

  const set = (field: keyof RedirectBody, value: string) => {
    setBody((b) => ({ ...b, [field]: value }));
    setErrors((e) => {
      const { [`/${field}`]: _gone, ...rest } = e;
      return rest;
    });
  };
  return (
    <Modal
      open
      title={redirect ? t("redirects.editTitle") : t("redirects.new")}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>{t("ui.cancel")}</Button>
          <Button type="submit" form={formId} variant="primary" loading={busy} disabled={body.from.trim() === "" || body.to.trim() === ""}>
            {redirect ? t("redirects.save") : t("redirects.add")}
          </Button>
        </>
      }
    >
      {/* The footer's button submits it, so Enter in either field saves. */}
      <form
        id={formId}
        className={styles.dialogBody}
        onSubmit={(e) => {
          e.preventDefault();
          if (body.from.trim() !== "" && body.to.trim() !== "") void save();
        }}
      >
        {problem && <InlineAlert tone="error">{problem}</InlineAlert>}
        <TextField
          label={t("redirects.from")}
          hint={t("redirects.fromHint")}
          error={errors["/from"]}
          value={body.from}
          spellCheck={false}
          onChange={(e) => set("from", e.target.value)}
        />
        <TextField
          label={t("redirects.to")}
          hint={t("redirects.toHint")}
          error={errors["/to"]}
          value={body.to}
          spellCheck={false}
          onChange={(e) => set("to", e.target.value)}
        />
      </form>
    </Modal>
  );
}
