import { ChevronDown, Clock } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { t } from "../i18n/t";
import { Button, Menu, TextArea } from "../ui";
import type { MenuItem } from "../ui";
import styles from "./PublishMenu.module.css";

export const NOTE_MAX = 200;

export interface PublishMenuProps {
  // "Publish" for a page never published, "Publish changes" otherwise.
  label: string;
  // Nothing to publish, schema problems, or another call is running.
  disabled: boolean;
  loading: boolean;
  onPublish: (note: string | undefined) => void;
  // Undefined while the page is not live.
  onUnpublish?: () => void;
  // The pending publish's time ("2026-11-03 09:00 · Kyiv · UTC+2"): the main part then reads "Scheduled …" and opens
  // the Schedule sheet, and Publish now moves to the menu.
  scheduled?: string;
  // Opens the Schedule sheet; undefined: no Schedule… (a role that may not publish).
  onSchedule?: () => void;
  // Drops what is scheduled; undefined while nothing is.
  onCancelSchedule?: () => void;
  // The note popover, opened from outside too (the failed banner's Review and publish…); uncontrolled when undefined.
  noting?: boolean;
  onNotingChange?: (open: boolean) => void;
}

// The menu beside Publish; onNote asks for the note.
export function publishItems({ disabled, loading, onPublish, onUnpublish, scheduled, onSchedule, onCancelSchedule }: PublishMenuProps, onNote: () => void): MenuItem[] {
  const items: MenuItem[] = [];
  if (scheduled !== undefined) items.push({ id: "now", label: t("editor.publishNow"), disabled: disabled || loading, onSelect: () => onPublish(undefined) });
  items.push({ id: "note", label: t("editor.publishWithNote"), disabled: disabled || loading, onSelect: onNote });
  // The main part opens the sheet while a publish is scheduled.
  if (onSchedule && scheduled === undefined) items.push({ id: "schedule", label: t("editor.schedule"), disabled: loading, onSelect: onSchedule });
  if (onCancelSchedule) items.push({ id: "unschedule", label: t("editor.cancelSchedule"), disabled: loading, onSelect: onCancelSchedule });
  if (onUnpublish) items.push({ id: "unpublish", label: t("editor.unpublish"), disabled: loading, onSelect: onUnpublish });
  return items;
}

// The note and its Publish now button.
export function PublishNote({ onPublish }: { onPublish: (note: string | undefined) => void }) {
  const [note, setNote] = useState("");
  return (
    <>
      <TextArea label={t("editor.publishNote")} hint={t("editor.publishNoteHint")} value={note} maxLength={NOTE_MAX} autoFocus onChange={(e) => setNote(e.target.value)} />
      <div className={styles.footer}>
        <Button variant="primary" disabled={Array.from(note).length > NOTE_MAX} onClick={() => onPublish(note.trim() === "" ? undefined : note.trim())}>
          {t("editor.publishNow")}
        </Button>
      </div>
    </>
  );
}

// The Publish split button: the main part publishes, the chevron offers a note, Schedule… and Unpublish. With nothing
// to publish both halves look disabled alike; the chevron still opens (Schedule…, Unpublish). While a publish is
// scheduled the main part names its time and opens the sheet, in the secondary look.
export function PublishMenu({ label, disabled, loading, onPublish, onUnpublish, scheduled, onSchedule, onCancelSchedule, noting: shown, onNotingChange }: PublishMenuProps) {
  const [inner, setInner] = useState(false);
  const noting = shown ?? inner;
  const setNoting = (open: boolean) => {
    if (shown === undefined) setInner(open);
    onNotingChange?.(open);
  };
  const wrap = useRef<HTMLDivElement>(null);
  const main = useRef<HTMLButtonElement>(null);
  const popoverId = useId();

  useEffect(() => {
    if (!noting) return;
    function onPointerDown(e: MouseEvent) {
      if (!wrap.current?.contains(e.target as Node)) setNoting(false);
    }
    document.addEventListener("mousedown", onPointerDown);
    return () => document.removeEventListener("mousedown", onPointerDown);
  }, [noting]);

  function submit(note: string | undefined) {
    setNoting(false);
    onPublish(note);
  }

  const items = publishItems({ label, disabled, loading, onPublish, onUnpublish, scheduled, onSchedule, onCancelSchedule }, () => setNoting(true));
  const chevron = [styles.chevron, scheduled !== undefined ? styles.quiet : disabled ? styles.idle : ""].filter(Boolean).join(" ");

  return (
    <div ref={wrap} className={styles.wrap}>
      {scheduled !== undefined ? (
        <Button ref={main} variant="secondary" className={styles.main} icon={<Clock size={16} aria-hidden="true" />} loading={loading} disabled={!onSchedule} onClick={onSchedule}>
          {t("editor.scheduled", { when: scheduled })}
        </Button>
      ) : (
        <Button ref={main} variant="primary" className={styles.main} loading={loading} disabled={disabled} onClick={() => onPublish(undefined)}>
          {label}
        </Button>
      )}
      <Menu label={t("editor.publishOptions")} items={items} trigger={<ChevronDown size={16} aria-hidden="true" />} triggerProps={{ className: chevron }} />
      {noting && (
        <div
          id={popoverId}
          role="dialog"
          aria-label={t("editor.publishPopover")}
          className={styles.popover}
          onKeyDown={(e) => {
            if (e.key !== "Escape") return;
            e.stopPropagation();
            setNoting(false);
            main.current?.focus();
          }}
        >
          <PublishNote onPublish={submit} />
        </div>
      )}
    </div>
  );
}
