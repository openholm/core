import { useQueryClient } from "@tanstack/react-query";
import { Archive, ArrowLeft, Ban, Inbox, Mail, MailOpen, Phone, Reply, Trash2, Undo2 } from "lucide-react";
import type { ReactNode } from "react";
import { useEffect, useState } from "react";
import { ApiError } from "../api/errors";
import { formatDateTime, formatTime } from "../content/format";
import { t } from "../i18n/t";
import { Avatar, Button, IconButton, InlineAlert, Menu, Skeleton, TextArea } from "../ui";
import type { Channel, Delivery, Folder, Message as MessageData } from "./api";
import { NOTE_MAX, useMessage } from "./api";
import { mailHref, phoneOf, telHref } from "./contact";
import styles from "./inbox.module.css";
import { tooLong, useNote } from "./useNote";

interface MessageProps {
  site: { id: number; name: string };
  id: number;
  // Marks the message read or unread.
  onSetRead: (m: MessageData, read: boolean) => void;
  onMove: (m: MessageData, folder: Folder) => void;
  onDelete: (m: MessageData) => void;
  onRetryDelivery: (m: MessageData, channel: Channel) => void;
  // The message is gone (deleted elsewhere): the pane clears.
  onGone: () => void;
  // Set on a phone, where the message is a screen of its own: returns to the list.
  onBack?: () => void;
}

// The top of the message on a phone: back, and the menu once the message is there.
function PhoneHead({ onBack, menu }: { onBack: () => void; menu?: ReactNode }) {
  return (
    <header className={styles.phoneHead}>
      <IconButton label={t("nav.back")} icon={<ArrowLeft size={20} />} onClick={onBack} />
      <span className={styles.spacer} />
      {menu}
    </header>
  );
}

// A phone number and an e-mail address are links; everything else is the text as sent.
function FieldValue({ type, value }: { type: string; value: string }) {
  const href = type === "phone" ? telHref(value) : type === "email" ? mailHref(value) : null;
  return href ? <a href={href}>{value}</a> : value;
}

// The detail pane: toolbar, who and when, the fields as sent, the notification lines, the private note.
export function Message({ site, id, ...actions }: MessageProps) {
  const client = useQueryClient();
  const q = useMessage(client, site.id, id);
  const gone = q.error instanceof ApiError && q.error.status === 404;
  const { onGone, onBack } = actions;
  useEffect(() => {
    if (gone) onGone();
  }, [gone, onGone]);

  if (q.data) return <Loaded key={q.data.id} site={site} m={q.data} {...actions} />;
  return (
    <section className={styles.detail} aria-label={t("inbox.msg.label")}>
      {onBack && <PhoneHead onBack={onBack} />}
      {q.isError && !gone ? (
        <div className={styles.detailBody}>
          <InlineAlert tone="error" action={<Button size="sm" onClick={() => void q.refetch()}>{t("common.retry")}</Button>}>
            {t("inbox.msg.loadFailed")}
          </InlineAlert>
        </div>
      ) : (
        <div className={styles.detailBody} aria-busy="true">
          <Skeleton height={28} width="50%" />
          <Skeleton height={16} />
          <Skeleton height={16} width="80%" />
        </div>
      )}
    </section>
  );
}

// Retry is offered where the server says it would send again (failed, or queued with no job behind it); a delivery
// waiting for its next try gets none.
const retryable = (d: Delivery) => d.retryable;

// The quoted text is cut at this many characters, and the whole address at MAX_LINK: long addresses fail in many mail
// handlers without a word.
const MAX_QUOTE = 1500;
const MAX_LINK = 2000;

// "Re: <form>" with the message quoted; a long message is cut with "…" so the address stays short enough.
export function replyLink(m: MessageData): string {
  const quoted = m.fields
    .map((f) => `${f.label}: ${f.value}`)
    .join("\n")
    .split("\n")
    .map((l) => `> ${l}`)
    .join("\n");
  const intro = `\n\n${t("inbox.msg.wrote", { sender: m.sender, date: formatDateTime(m.createdAt) })}\n`;
  const to = encodeURIComponent(m.email).replace(/%40/g, "@");
  const head = `mailto:${to}?subject=${encodeURIComponent(t("inbox.msg.replySubject", { form: m.formName }))}&body=`;
  const full = Array.from(`${intro}${quoted}\n`);
  const text = (n: number) => (n >= full.length ? full.join("") : `${full.slice(0, n).join("")}…`);
  // The longest cut whose address fits.
  let lo = 0;
  let hi = Math.min(full.length, Array.from(intro).length + MAX_QUOTE);
  while (lo < hi) {
    const mid = Math.ceil((lo + hi) / 2);
    if (head.length + encodeURIComponent(text(mid)).length <= MAX_LINK) lo = mid;
    else hi = mid - 1;
  }
  return head + encodeURIComponent(text(lo));
}

function Loaded({ site, m, onSetRead, onMove, onDelete, onRetryDelivery, onBack }: Omit<MessageProps, "id" | "onGone"> & { m: MessageData }) {
  const client = useQueryClient();
  const note = useNote(client, site.id, m);
  // True once Reply opened the mail app; the pane then waits for the window to come back.
  const [mailOpened, setMailOpened] = useState(false);
  const [back, setBack] = useState(false);
  const spam = m.folder === "spam";
  // The other of the Inbox and the Archive, for a message in one of them.
  const shelf: { to: Folder; label: string; Icon: typeof Inbox } =
    m.folder === "archive" ? { to: "inbox", label: t("inbox.msg.toInbox"), Icon: Inbox } : { to: "archive", label: t("inbox.msg.archive"), Icon: Archive };

  useEffect(() => {
    if (!mailOpened) return;
    const returned = () => {
      if (document.visibilityState === "hidden") return;
      setMailOpened(false);
      setBack(true);
    };
    window.addEventListener("focus", returned);
    document.addEventListener("visibilitychange", returned);
    return () => {
      window.removeEventListener("focus", returned);
      document.removeEventListener("visibilitychange", returned);
    };
  }, [mailOpened]);

  function reply() {
    setBack(false);
    setMailOpened(true);
    window.open(replyLink(m), "_self");
  }

  function addRepliedLine() {
    const line = t("inbox.back.line");
    note.change(note.text === "" ? line : `${note.text}\n${line}`);
    note.flush();
    setBack(false);
  }

  const page = /^https?:\/\//.test(m.pageUrl) ? m.pageUrl : "";
  const call = phoneOf(m);
  const bottom = spam ? (
    <Button size="lg" icon={<Undo2 size={18} />} onClick={() => onMove(m, "inbox")}>
      {t("inbox.msg.notSpam")}
    </Button>
  ) : (
    (m.email !== "" || call) && (
      <>
        {m.email !== "" && (
          <Button size="lg" variant="primary" icon={<Reply size={18} />} onClick={reply}>
            {t("inbox.msg.reply")}
          </Button>
        )}
        {call && (
          <a href={call} className={styles.call}>
            <Phone size={18} aria-hidden="true" />
            {t("inbox.msg.call")}
          </a>
        )}
      </>
    )
  );
  const length = Array.from(note.text).length;

  return (
    <section className={styles.detail} aria-label={t("inbox.msg.label")}>
      {onBack ? (
        <PhoneHead
          onBack={onBack}
          menu={
            <Menu
              items={[
                ...(spam
                  ? []
                  : [
                      m.read
                        ? { id: "unread", label: t("inbox.msg.markUnread"), icon: <Mail size={18} />, onSelect: () => onSetRead(m, false) }
                        : { id: "read", label: t("inbox.msg.markRead"), icon: <MailOpen size={18} />, onSelect: () => onSetRead(m, true) },
                      { id: "shelf", label: shelf.label, icon: <shelf.Icon size={18} />, onSelect: () => onMove(m, shelf.to) },
                      { id: "spam", label: t("inbox.msg.spam"), icon: <Ban size={18} />, onSelect: () => onMove(m, "spam") },
                    ]),
                { id: "delete", label: t("inbox.msg.delete"), icon: <Trash2 size={18} />, danger: true, onSelect: () => onDelete(m) },
              ]}
            />
          }
        />
      ) : (
        <div className={styles.toolbar} role="toolbar" aria-label={t("inbox.msg.label")}>
          {!spam && (
            <Button
              variant="primary"
              icon={<Reply size={16} />}
              title={m.email === "" ? t("inbox.msg.replyNoEmail") : t("inbox.msg.replyHint")}
              disabled={m.email === ""}
              onClick={reply}
            >
              {t("inbox.msg.reply")}
            </Button>
          )}
          {/* An open envelope while the message is read, a closed one once it is marked unread; a click turns it back. */}
          {!spam &&
            (m.read ? (
              <IconButton label={t("inbox.msg.markUnread")} title={t("inbox.msg.markUnreadTitle")} icon={<MailOpen size={16} />} onClick={() => onSetRead(m, false)} />
            ) : (
              <IconButton label={t("inbox.msg.markRead")} title={t("inbox.msg.markRead")} icon={<Mail size={16} />} onClick={() => onSetRead(m, true)} />
            ))}
          {!spam && (
            <Button variant="ghost" icon={<shelf.Icon size={16} />} onClick={() => onMove(m, shelf.to)}>
              {shelf.label}
            </Button>
          )}
          {spam ? (
            <Button variant="ghost" icon={<Undo2 size={16} />} onClick={() => onMove(m, "inbox")}>
              {t("inbox.msg.notSpam")}
            </Button>
          ) : (
            <Button variant="ghost" icon={<Ban size={16} />} onClick={() => onMove(m, "spam")}>
              {t("inbox.msg.spam")}
            </Button>
          )}
          <span className={styles.spacer} />
          <Button variant="ghost" icon={<Trash2 size={16} />} onClick={() => onDelete(m)}>
            {t("inbox.msg.delete")}
          </Button>
        </div>
      )}
      <div className={styles.detailBody}>
        <h2 className={styles.subject}>{m.formName}</h2>
        <div className={styles.who}>
          <Avatar name={m.sender} size="lg" />
          <div className={styles.whoText}>
            <span className={styles.whoName}>
              {m.sender} {m.email !== "" && <span className={styles.mono}>{m.email}</span>}
            </span>
            <span className={styles.meta}>
              {formatDateTime(m.createdAt)} · {t("inbox.msg.meta", { form: m.formName })}
              {page !== "" && (
                <>
                  {" · "}
                  <a href={page} target="_blank" rel="noreferrer" className={styles.mono}>
                    {page.replace(/^https?:\/\//, "")}
                  </a>
                </>
              )}
            </span>
          </div>
        </div>
        {spam && (
          <InlineAlert tone="info">{m.spamReason !== "" ? t("inbox.spam.auto", { reason: m.spamReason }) : t("inbox.spam.manual")}</InlineAlert>
        )}
        {back && (
          <InlineAlert
            tone="info"
            action={
              <>
                <Button size="sm" onClick={addRepliedLine}>
                  {t("inbox.back.add")}
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setBack(false)}>
                  {t("inbox.back.later")}
                </Button>
              </>
            }
          >
            <b>{t("inbox.back.title")}</b> {t("inbox.back.body", { sender: m.sender })}
          </InlineAlert>
        )}
        <dl className={styles.fields}>
          {m.fields.map((f) => (
            <div key={f.key} className={styles.fieldRow}>
              <dt className={styles.fieldLabel}>{f.label}</dt>
              <dd className={styles.fieldValue}>
                <FieldValue type={f.type} value={f.value} />
              </dd>
            </div>
          ))}
        </dl>
        {m.deliveries.length > 0 && (
          <ul className={styles.deliveries} aria-label={t("inbox.delivery.label")}>
            {m.deliveries.map((d) => (
              <li key={d.channel} className={styles.delivery}>
                <span className={d.status === "failed" ? styles.deliveryFailed : undefined}>{deliveryText(d)}</span>
                {retryable(d) && (
                  <>
                    <span aria-hidden="true">·</span>
                    <Button size="sm" variant="ghost" onClick={() => onRetryDelivery(m, d.channel)}>
                      {t("inbox.delivery.retry")}
                    </Button>
                  </>
                )}
              </li>
            ))}
          </ul>
        )}
        <div className={styles.note}>
          <TextArea
            label={t("inbox.note.label")}
            hint={t("inbox.note.hint", { site: site.name })}
            placeholder={t("inbox.note.placeholder", { sender: m.sender })}
            maxLength={NOTE_MAX}
            value={note.text}
            error={tooLong(note.text) ? t("inbox.note.tooLong", { max: NOTE_MAX }) : undefined}
            onChange={(e) => note.change(e.target.value)}
            onBlur={note.flush}
          />
          <p role="status" className={styles.noteStatus} title={m.noteUpdatedBy ? t("inbox.note.savedBy", { name: m.noteUpdatedBy, date: formatDateTime(m.noteUpdatedAt) }) : undefined}>
            {note.status.kind === "saving" && t("inbox.note.saving")}
            {note.status.kind === "saved" && t("inbox.note.saved", { time: note.status.time })}
            {note.status.kind === "failed" && t("inbox.note.failed")}
          </p>
        </div>
      </div>
      {onBack && bottom && <div className={styles.act}>{bottom}</div>}
    </section>
  );
}

function deliveryText(d: Delivery): string {
  const channel = t(`inbox.delivery.${d.channel}`);
  switch (d.status) {
    case "sent":
      return t("inbox.delivery.sent", { channel, time: formatTime(new Date(d.updatedAt)) });
    case "failed":
      return d.lastError !== "" ? t("inbox.delivery.failed", { channel, error: d.lastError }) : t("inbox.delivery.failedNoError", { channel });
    case "skipped":
      return t("inbox.delivery.skipped", { channel, reason: d.lastError });
    default:
      // Waiting for its next try after a failed one.
      return d.lastError !== "" ? t("inbox.delivery.queuedError", { channel, error: d.lastError }) : t("inbox.delivery.queued", { channel });
  }
}
