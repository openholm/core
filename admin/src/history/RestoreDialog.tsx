import { useState } from "react";
import { useNavigate } from "react-router";
import { ApiError } from "../api/errors";
import { formatDateTime, formatTime } from "../content/format";
import { useEntry, useEntryCalls } from "../content/useEntry";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, InlineAlert, Modal, useToast } from "../ui";
import { authorName, hasDraft, liveVersion, nextVersion } from "./api";
import type { Revision } from "./api";
import styles from "./history.module.css";

export interface RestoreDialogProps {
  type: string;
  entryId: string;
  // The version or checkpoint to restore.
  target: Revision;
  // Every revision of the entry, for the number the next publish gets.
  revisions: Revision[];
  onClose: () => void;
  // After a 409: the screen fetches the history and the entry again.
  onReload: () => void;
}

// Restore as draft: the draft becomes a copy of the revision, nothing goes live.
export function RestoreDialog({ type, entryId, target, revisions, onClose, onReload }: RestoreDialogProps) {
  const { site } = useShell();
  const calls = useEntryCalls(site.id, type);
  const query = useEntry(site.id, type, entryId);
  const navigate = useNavigate();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<{ kind: "conflict"; name?: string; at?: string } | { kind: "failed" } | null>(null);

  const entry = query.data;
  const isVersion = target.kind === "version";
  const live = entry ? liveVersion(entry) : 0;
  const author = authorName(target);
  const by = author ? t("history.view.by", { name: author }) : "";
  const what = isVersion ? t("history.restore.copyOfVersion", { n: target.n }) : t("history.restore.copyOfCheckpoint");
  const next = nextVersion(revisions);

  async function restore() {
    if (busy) return;
    setBusy(true);
    setProblem(null);
    try {
      // The version token comes from the server now: edits made in the editor before opening the history are saved by then.
      const fresh = await query.refetch();
      if (!fresh.data) throw fresh.error ?? new Error("entry not loaded");
      await calls.restore(entryId, target.id, fresh.data.version);
      toast.push({ message: t("history.restore.done"), tone: "success" });
      void navigate(`/c/${type}/${entryId}`);
    } catch (err) {
      if (err instanceof ApiError && err.status === 409 && err.code === "conflict") {
        setProblem({ kind: "conflict", name: err.problem?.updatedByName, at: err.problem?.updatedAt });
      } else if (err instanceof ApiError && err.status === 403) {
        toast.push({ message: t("editor.forbidden"), tone: "error" });
      } else {
        setProblem({ kind: "failed" });
      }
      setBusy(false);
    }
  }

  // The 409 says who changed the entry and when, as the editor's banner does.
  const at = problem?.kind === "conflict" && problem.at ? new Date(problem.at) : null;
  const time = at && !Number.isNaN(at.getTime()) ? formatTime(at) : "";
  const name = problem?.kind === "conflict" ? problem.name : undefined;
  const conflictText = !time ? t("editor.conflict.unknown") : name ? t("editor.conflict.by", { name, time }) : t("editor.conflict.byAnon", { time });

  return (
    <Modal
      open
      title={isVersion ? t("history.restore.title", { n: target.n }) : t("history.restore.titleCheckpoint")}
      onClose={onClose}
      dismissible={!busy}
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            {t("ui.cancel")}
          </Button>
          <Button variant="primary" loading={busy} disabled={!entry} onClick={() => void restore()}>
            {t("history.restore.confirm")}
          </Button>
        </>
      }
    >
      <div className={styles.dialogBody}>
        <p className={styles.dialogLine}>
          {isVersion
            ? t("history.restore.whatVersion", { n: target.n, date: formatDateTime(target.createdAt), by })
            : t("history.restore.whatCheckpoint", { date: formatDateTime(target.createdAt), by })}
        </p>
        <p className={styles.dialogLine}>{live > 0 ? t("history.restore.live", { what, live, next }) : t("history.restore.notLive", { what, next })}</p>
        {entry && hasDraft(entry) && <p className={styles.dialogLine}>{t("history.restore.replaced", { time: formatTime(new Date(entry.updatedAt)) })}</p>}
        {problem?.kind === "conflict" && (
          <InlineAlert
            tone="warning"
            action={
              <Button size="sm" onClick={onReload}>
                {t("history.restore.reload")}
              </Button>
            }
          >
            {conflictText}
          </InlineAlert>
        )}
        {problem?.kind === "failed" && <InlineAlert tone="error">{t("history.restore.failed")}</InlineAlert>}
      </div>
    </Modal>
  );
}
