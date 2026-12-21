import { Bell as BellIcon } from "lucide-react";
import { useCallback, useState } from "react";
import { Link } from "react-router";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import { useUnreadMessages } from "../inbox/api";
import { useSchedules } from "../scheduled/api";
import { Popover } from "./Popover";
import styles from "./TopBar.module.css";

interface Props {
  site: number;
  inboxUnread: number;
  scheduledFailed: number;
}

interface Row {
  key: string;
  to: string;
  title: string;
  line: string;
  at: string;
}

const SHOWN = 10;

// The bell (a notifications centre): new submissions and failed scheduled publishes, both derived from what
// Openholm keeps; a row leaves once the thing is done (message read, run fixed). No read state.
export function Bell({ site, inboxUnread, scheduledFailed }: Props) {
  const [open, setOpen] = useState(false);
  const close = useCallback(() => setOpen(false), []);
  const messages = useUnreadMessages(site, open && inboxUnread > 0, SHOWN);
  const schedules = useSchedules(site, open && scheduledFailed > 0);
  const n = inboxUnread + scheduledFailed;

  const rows: Row[] = [
    ...(inboxUnread > 0 ? (messages.data?.messages ?? []) : []).map((m) => ({
      key: `m${m.id}`,
      to: `/inbox?m=${m.id}`,
      title: t("bell.submission", { form: m.formName }),
      line: `${m.sender} · ${formatDateTime(m.createdAt)}`,
      at: m.createdAt,
    })),
    ...(scheduledFailed > 0 ? (schedules.data ?? []) : [])
      .filter((s) => s.failed)
      .map((s) => ({
        key: `s${s.id}`,
        to: "/scheduled",
        title: t("bell.failed", { title: s.title || t("list.untitled") }),
        line: [s.error.trim(), s.failedAt ? formatDateTime(s.failedAt) : ""].filter(Boolean).join(" · "),
        at: s.failedAt ?? s.at,
      })),
  ]
    .sort((a, b) => Date.parse(b.at) - Date.parse(a.at))
    .slice(0, SHOWN);
  const shownMessages = rows.filter((r) => r.key.startsWith("m")).length;

  return (
    <Popover
      open={open}
      onClose={close}
      align="end"
      width={360}
      trigger={
        <button type="button" className={styles.iconButton} aria-label={n > 0 ? t("bell.labelNew", { n }) : t("bell.label")} aria-expanded={open} onClick={() => setOpen((o) => !o)}>
          <BellIcon size={16} aria-hidden="true" />
          {n > 0 && <span className={styles.dot} aria-hidden="true" />}
        </button>
      }
    >
      <div className={styles.bellHead}>{t("bell.title")}</div>
      {n === 0 || (rows.length === 0 && !messages.isFetching && !schedules.isFetching) ? (
        <p className={styles.none}>{t("bell.empty")}</p>
      ) : (
        <ul className={styles.options}>
          {rows.map((r) => (
            <li key={r.key}>
              <Link to={r.to} className={styles.bellRow} onClick={close}>
                <span className={styles.bellTitle}>{r.title}</span>
                <span className={styles.bellLine}>{r.line}</span>
              </Link>
            </li>
          ))}
        </ul>
      )}
      {inboxUnread > shownMessages && shownMessages > 0 && (
        <Link to="/inbox" className={styles.bellMore} onClick={close}>
          {t("bell.openInbox")}
        </Link>
      )}
    </Popover>
  );
}
