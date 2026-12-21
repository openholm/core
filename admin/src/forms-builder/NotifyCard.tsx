import { X } from "lucide-react";
import { useId, useState } from "react";
import { t } from "../i18n/t";
import { Button, InlineAlert, TextField } from "../ui";
import type { TestResult } from "./api";
import { MAX_NOTIFY } from "./api";
import styles from "./forms-builder.module.css";

export interface NotifyCardProps {
  emails: string[];
  chat: string;
  // The installation can send e-mail / Telegram messages.
  mail: boolean;
  telegram: boolean;
  onEmails: (emails: string[]) => void;
  onChat: (chat: string) => void;
  // The address being typed, not yet a chip: the editor counts it as a change and Save takes it.
  typed: string;
  onTyped: (typed: string) => void;
  // Server refusals: "/notifyEmails", "/notifyEmails/2", "/telegramChatId".
  errors: Record<string, string>;
  // The test goes to what is saved: not offered while the recipients have unsaved changes.
  testable: boolean;
  testing: boolean;
  result: TestResult | null;
  onTest: () => void;
}

export const looksLikeMail = (s: string) => /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(s);

// The typed address without the separator that ends it.
export const cleanTyped = (s: string) => s.trim().replace(/[,;]$/, "").trim();

// One line of the test result: "sent", "skipped: <reason>" or "error: <short error>" of the server, in words.
function line(channel: "email" | "telegram", answer: string): string {
  const name = t(`formBuilder.channel.${channel}`);
  if (answer.startsWith("skipped: ")) return t("formBuilder.test.skipped", { channel: name, reason: answer.slice("skipped: ".length) });
  if (answer.startsWith("error: ")) return t("formBuilder.test.error", { channel: name, error: answer.slice("error: ".length) });
  return t("formBuilder.test.sent", { channel: name });
}

// The Notify card: who gets an e-mail (up to 5 chips), the Telegram chat, and a test of both.
export function NotifyCard(p: NotifyCardProps) {
  const [problem, setProblem] = useState<string>();
  const hintId = useId();
  const full = p.emails.length >= MAX_NOTIFY;

  // Takes the address typed so far; false when it was refused.
  function commit(): boolean {
    const value = cleanTyped(p.typed);
    if (value === "") {
      setProblem(undefined);
      return true;
    }
    if (!looksLikeMail(value)) {
      setProblem(t("formBuilder.notify.invalid"));
      return false;
    }
    setProblem(undefined);
    p.onTyped("");
    if (!p.emails.some((e) => e.toLowerCase() === value.toLowerCase())) p.onEmails([...p.emails, value]);
    return true;
  }

  const mailError = problem ?? p.errors["/notifyEmails"] ?? p.emails.map((_, i) => p.errors[`/notifyEmails/${i}`]).find(Boolean);
  return (
    <section className={styles.card} aria-labelledby="notify-title">
      <h2 id="notify-title" className={styles.cardTitle}>
        {t("formBuilder.notify")}
      </h2>
      <div className={styles.fieldBlock}>
        <span className={styles.subLabel} id={hintId}>
          {t("formBuilder.notify.emails")}
        </span>
        {p.emails.length > 0 && (
          <ul className={styles.chipList} aria-labelledby={hintId}>
            {p.emails.map((e, i) => (
              <li key={e} className={`${styles.chip} ${p.errors[`/notifyEmails/${i}`] ? styles.chipError : ""}`}>
                {e}
                <button type="button" className={styles.chipRemove} aria-label={t("formBuilder.notify.remove", { email: e })} onClick={() => p.onEmails(p.emails.filter((x) => x !== e))}>
                  <X size={12} aria-hidden="true" />
                </button>
              </li>
            ))}
          </ul>
        )}
        <TextField
          label={t("formBuilder.notify.add")}
          type="email"
          value={p.typed}
          disabled={full}
          error={mailError}
          hint={full ? t("formBuilder.notify.max", { max: MAX_NOTIFY }) : undefined}
          placeholder={t("formBuilder.notify.placeholder")}
          onChange={(e) => {
            p.onTyped(e.target.value);
            setProblem(undefined);
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter" || e.key === ",") {
              e.preventDefault();
              commit();
            }
          }}
          onBlur={commit}
        />
        {!p.mail && <p className={styles.warn}>{t("formBuilder.notify.noSmtp")}</p>}
      </div>
      <TextField
        label={t("formBuilder.notify.chat")}
        value={p.chat}
        spellCheck={false}
        error={p.errors["/telegramChatId"]}
        hint={p.telegram ? t("formBuilder.notify.chatHint") : undefined}
        onChange={(e) => p.onChat(e.target.value)}
      />
      {!p.telegram && <p className={styles.warn}>{t("formBuilder.notify.noBot")}</p>}
      <div className={styles.testRow}>
        <Button loading={p.testing} disabled={!p.testable} onClick={p.onTest}>
          {t("formBuilder.test")}
        </Button>
        {!p.testable && <span className={styles.help}>{t("formBuilder.test.saveFirst")}</span>}
      </div>
      {p.result && (
        <InlineAlert tone={/^(error|skipped)/.test(p.result.email) || /^(error|skipped)/.test(p.result.telegram) ? "warning" : "success"}>
          <p className={styles.resultLine}>{line("email", p.result.email)}</p>
          <p className={styles.resultLine}>{line("telegram", p.result.telegram)}</p>
        </InlineAlert>
      )}
    </section>
  );
}
