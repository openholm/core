import { useQueryClient } from "@tanstack/react-query";
import { MailOpen } from "lucide-react";
import { useCallback, useLayoutEffect, useRef } from "react";
import { useLocation, useNavigate, useSearchParams } from "react-router";
import { ApiError } from "../api/errors";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { EmptyState, useConfirm, useToast } from "../ui";
import type { Channel, CsvSep, Folder, Message as MessageData } from "./api";
import { exportUrl, inboxCalls, messageKey, refreshInbox, useFolders, useMessageList } from "./api";
import { PanelContent } from "../shell/panelSlot";
import { useHidePhoneFrame, usePhoneFrame } from "../shell/phoneFrame";
import { Folders } from "./Folders";
import type { Selection } from "./Folders";
import styles from "./inbox.module.css";
import { Message } from "./Message";
import { MessageList } from "./MessageList";

// The folder an address names; the Inbox when it names none.
const folderOf = (v: string | null): Folder => (v === "spam" || v === "archive" ? v : "inbox");

// /inbox: the messages of the site's forms, triaged like mail. The folder, the form and
// the open message live in the address, so a reload or a shared link lands in the same place.
export function Inbox() {
  const { site } = useShell();
  const client = useQueryClient();
  const toast = useToast();
  const { confirm, dialog } = useConfirm();
  const [params, setParams] = useSearchParams();
  const selection: Selection = { folder: folderOf(params.get("folder")), form: Number(params.get("form")) || 0 };
  const open = Number(params.get("m")) || 0;
  // The message open now, for callbacks that outlive the render that made them (Undo).
  const openRef = useRef(open);
  openRef.current = open;
  const calls = inboxCalls(site.id);

  // A phone shows the list or the message. Opening a message there adds a history step, so the phone's Back returns to
  // the list as the arrow does.
  const { phone } = usePhoneFrame();
  const alone = phone && open !== 0;
  useHidePhoneFrame(alone);
  const location = useLocation();
  const navigate = useNavigate();
  const listScroll = useRef(0);
  const wasAlone = useRef(alone);
  useLayoutEffect(() => {
    if (alone === wasAlone.current) return;
    wasAlone.current = alone;
    window.scrollTo(0, alone ? 0 : listScroll.current);
  }, [alone]);

  const folders = useFolders(site.id);
  const list = useMessageList(site.id, selection.folder, selection.form);
  const rows = list.data?.pages.flatMap((p) => p.messages) ?? [];

  const counts = selection.form === 0 ? folders.data?.all : folders.data?.forms.find((f) => f.id === selection.form);
  const total = counts === undefined ? undefined : counts[selection.folder];

  const setOpen = useCallback(
    (id: number) =>
      setParams(
        (p) => {
          const next = new URLSearchParams(p);
          if (id === 0) next.delete("m");
          else next.set("m", String(id));
          return next;
        },
        { replace: true },
      ),
    [setParams],
  );

  // Closes the open message: a step back where opening it made one, else the address without it. Once per step: a second
  // call before the first took effect would leave the Inbox.
  const closed = useRef("");
  function close() {
    if ((location.state as { fromList?: unknown } | null)?.fromList !== true) {
      setOpen(0);
      return;
    }
    if (closed.current === location.key) return;
    closed.current = location.key;
    void navigate(-1);
  }
  const closeRef = useRef(close);
  closeRef.current = close;

  function select(next: Selection) {
    const p = new URLSearchParams();
    if (next.folder !== "inbox") p.set("folder", next.folder);
    if (next.form !== 0) p.set("form", String(next.form));
    setParams(p);
  }

  function openMessage(id: number) {
    // Opening reads it on the server again (it may have been marked unread meanwhile).
    void client.invalidateQueries({ queryKey: messageKey(site.id, id) });
    if (phone) {
      listScroll.current = window.scrollY;
      const next = new URLSearchParams(params);
      next.set("m", String(id));
      setParams(next, { state: { fromList: true } });
      return;
    }
    setOpen(id);
  }

  const failed = () => toast.push({ message: t("list.failed"), tone: "error" });

  async function setRead(id: number, read: boolean) {
    try {
      client.setQueryData(messageKey(site.id, id), await calls.patch(id, { read }));
      refreshInbox(client, site.id);
    } catch {
      failed();
    }
  }

  // Archive, Spam and the ways back to the Inbox: the message leaves the list, and the toast offers to return it to the
  // folder it was in (from).
  async function move(id: number, sender: string, folder: Folder, from?: Folder) {
    try {
      client.setQueryData(messageKey(site.id, id), await calls.patch(id, { folder }));
    } catch {
      failed();
      return;
    }
    refreshInbox(client, site.id);
    if (openRef.current === id) closeRef.current();
    if (from) {
      const toastId = toast.push({
        message: t(`inbox.toast.${folder}`, { sender }),
        tone: "info",
        action: { label: t("inbox.toast.undo"), onClick: () => {
            toast.dismiss(toastId);
            void move(id, sender, from);
          },
        },
      });
    }
  }

  async function remove(m: MessageData) {
    const ok = await confirm({
      title: t("inbox.delete.title"),
      message: <p className={styles.dialogText}>{t("inbox.delete.body", { sender: m.sender, form: m.formName })}</p>,
      confirmLabel: t("inbox.delete.button"),
      destructive: true,
    });
    if (!ok) return;
    try {
      await calls.remove(m.id);
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 404)) {
        failed();
        return;
      }
    }
    if (openRef.current === m.id) closeRef.current();
    client.removeQueries({ queryKey: messageKey(site.id, m.id) });
    refreshInbox(client, site.id);
  }

  async function retry(m: MessageData, channel: Channel) {
    try {
      const { status } = await calls.retry(m.id, channel);
      client.setQueryData<MessageData>(messageKey(site.id, m.id), (old) =>
        old && { ...old, deliveries: old.deliveries.map((d) => (d.channel === channel ? { ...d, status, lastError: "", updatedAt: new Date().toISOString(), retryable: false } : d)) },
      );
      // The line follows what the job does next.
      void client.invalidateQueries({ queryKey: messageKey(site.id, m.id) });
    } catch (err) {
      // A 409 not_failed: the delivery was sent or is on its way by itself — not a connection problem.
      if (err instanceof ApiError && err.code === "not_failed") toast.push({ message: t("inbox.delivery.notFailed") });
      else failed();
      // The delivery may have moved on meanwhile (a 409): read the message again so a stale Retry goes away.
      void client.invalidateQueries({ queryKey: messageKey(site.id, m.id) });
    }
  }

  // Empty spam: the count and the form in the question are the folder's as shown; the toast says what the server did.
  async function emptySpam() {
    const n = counts?.spam ?? 0;
    const form = folders.data?.forms.find((f) => f.id === selection.form)?.name;
    const key =
      form === undefined ? (n === 1 ? "inbox.spam.emptyAllOne" : "inbox.spam.emptyAll") : n === 1 ? "inbox.spam.emptyFormOne" : "inbox.spam.emptyForm";
    const ok = await confirm({
      title: t("inbox.spam.emptyTitle"),
      message: <p className={styles.dialogText}>{t(key, { n, form: form ?? "" })}</p>,
      confirmLabel: t("inbox.spam.emptyButton"),
      destructive: true,
    });
    if (!ok) return;
    let deleted: number;
    try {
      ({ deleted } = await calls.emptySpam(selection.form));
    } catch {
      failed();
      return;
    }
    // The message open now is in this Spam folder: it is gone.
    if (openRef.current !== 0) closeRef.current();
    client.removeQueries({ queryKey: ["inbox-message", site.id] });
    refreshInbox(client, site.id);
    toast.push({ message: deleted === 1 ? t("inbox.toast.emptiedOne") : t("inbox.toast.emptied", { n: deleted }), tone: "info" });
  }

  function exportCsv(sep: CsvSep) {
    const a = document.createElement("a");
    a.href = exportUrl(site.id, selection.folder, selection.form, sep);
    a.download = "";
    a.click();
  }

  const spamTotal = counts?.spam ?? 0;
  const empty = !list.isPending && !list.isError && rows.length === 0;

  return (
    <div className={styles.inbox}>
      <h1 className={styles.srOnly}>{t("inbox.title")}</h1>
      <PanelContent>
        <Folders data={folders.data} selection={selection} onSelect={select} host={site.host} />
      </PanelContent>
      <div hidden={alone} className={alone ? undefined : styles.pane}>
        <MessageList
          folder={selection.folder}
          rows={rows}
          total={total}
          unread={counts?.unread ?? 0}
          blocked={folders.data?.blocked ?? 0}
          selected={open}
          hasMore={list.hasNextPage}
          loadingMore={list.isFetchingNextPage}
          onLoadMore={() => void list.fetchNextPage()}
          onOpen={openMessage}
          onMarkUnread={(row) => void setRead(row.id, false)}
          showForm={selection.form === 0}
          empty={empty}
          emptyAction={
            selection.folder === "inbox" && spamTotal > 0
              ? { label: t("inbox.empty.openSpam", { n: spamTotal }), onClick: () => select({ folder: "spam", form: selection.form }) }
              : undefined
          }
          loading={list.isPending}
          error={list.isError}
          onRetry={() => void list.refetch()}
          host={site.host}
          onEmptySpam={selection.folder === "spam" && spamTotal > 0 ? () => void emptySpam() : undefined}
          onExport={exportCsv}
        />
      </div>
      {open !== 0 ? (
        <Message
          site={site}
          id={open}
          onSetRead={(m, read) => void setRead(m.id, read)}
          onMove={(m, folder) => void move(m.id, m.sender, folder, m.folder)}
          onDelete={(m) => void remove(m)}
          onRetryDelivery={(m, channel) => void retry(m, channel)}
          onGone={() => closeRef.current()}
          onBack={phone ? () => closeRef.current() : undefined}
        />
      ) : phone ? null : (
        <section className={styles.detail} aria-label={t("inbox.msg.label")}>
          <div className={styles.pick}>
            <EmptyState
              icon={<MailOpen size={24} />}
              title={t("inbox.pick.title")}
              description={t("inbox.pick.body")}
              action={
                <p className={styles.keys}>
                  <kbd>↑</kbd> <kbd>↓</kbd> {t("inbox.pick.keys")} · <kbd>↵</kbd> {t("inbox.pick.keyOpen")} · <kbd>U</kbd> {t("inbox.pick.keyUnread")}
                </p>
              }
            />
          </div>
        </section>
      )}
      {dialog}
    </div>
  );
}
