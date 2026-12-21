import { Globe, LogOut, TriangleAlert } from "lucide-react";
import { useRef, useState } from "react";
import type { components } from "../api/schema";
import { DateTimeField } from "../forms/DateTimeField";
import { instantFrom, validZone, zoneText } from "../forms/datetime";
import { t } from "../i18n/t";
import { Button, Modal, Segmented } from "../ui";
import { quickPicks, scheduleLabel, timeErrorsOf } from "./schedule";
import styles from "./ScheduleSheet.module.css";

type Issue = components["schemas"]["IssueOut"];
type Languages = "this" | "all";

// One document that would not go out as it is: its title and what the publish checklist found.
export interface ScheduleProblem {
  id: string;
  title: string;
  issues: Issue[];
}

// What the sheet asks for; the caller sends it (the editor to entries-schedule, the list to the bulk call). A time
// left out stays as it is on the server; null clears it.
export interface ScheduleSubmit {
  publishAt?: string | null;
  unpublishAt?: string | null;
  languages: Languages;
}

export interface ScheduleSheetProps {
  // The document's title, or the list's count line.
  title: string;
  // The whole heading in place of Schedule “<title>” (the list's "Schedule 5 products").
  heading?: string;
  problems: ScheduleProblem[];
  // How many documents would go out; with none and problems listed, the primary waits for the fixes.
  ready: number;
  // False on a live page with nothing new: only the Unpublish at row is offered.
  showPublish: boolean;
  // The document has other languages: "<locale> only" / "All N languages".
  languagesChoice: boolean;
  locale: string;
  languageCount: number;
  // The site's time zone (manifest site.timeZone).
  zone: string;
  // "site.test/about", for "Live at …".
  address?: string;
  // What is scheduled now, when the sheet changes a schedule.
  current?: { publishAt?: string | null; unpublishAt?: string | null };
  // Resolves once the schedule is set; the caller closes the sheet then. It stays open on a failure; a 422 about
  // the times themselves (/publishAt, /unpublishAt) is shown on those fields, so the caller rethrows that one.
  onSubmit(req: ScheduleSubmit): Promise<void>;
  onClose(): void;
  // "Fix" beside a problem: jumps to its field; without it the problems are listed alone.
  onFix?: (id: string, pointer: string) => void;
}

// Bounds the server keeps (schedule.MinLead, schedule.MaxLead: at least a minute and at most 365 days ahead).
const MIN_AHEAD = 60_000;
const MAX_AHEAD = 365 * 24 * 3600_000;

// The time's problem, or undefined when it may be sent.
function timeError(at: string | null, now: number, after?: string | null): string | undefined {
  const instant = instantFrom(at);
  if (!instant) return undefined;
  if (instant.getTime() < now + MIN_AHEAD) return t("schedule.error.past");
  if (instant.getTime() > now + MAX_AHEAD) return t("schedule.error.far");
  const first = instantFrom(after);
  if (first && instant.getTime() <= first.getTime()) return t("schedule.error.order");
  return undefined;
}

// The Schedule sheet: the problems that hold it back, Publish at with quick picks in the site zone, Unpublish at
// (optional), the languages, and what goes out when. It calls nothing itself: onSubmit does.
export function ScheduleSheet(p: ScheduleSheetProps) {
  const zone = validZone(p.zone);
  const [picks] = useState(() => quickPicks(new Date(), zone));
  const [publishAt, setPublishAt] = useState<string | null>(() => (p.showPublish ? (p.current?.publishAt ?? picks[0]?.at ?? null) : null));
  const [unpublishAt, setUnpublishAt] = useState<string | null>(() => p.current?.unpublishAt ?? null);
  const [languages, setLanguages] = useState<Languages>("this");
  const [busy, setBusy] = useState(false);
  // The server's word on a time (a pick that slipped under a minute ahead while the sheet sat open); a new
  // value for that time drops it.
  const [server, setServer] = useState<{ publishAt?: string; unpublishAt?: string }>({});
  const field = useRef<HTMLDivElement>(null);

  const issues = p.problems.reduce((n, x) => n + x.issues.length, 0);
  const blocked = p.showPublish && p.ready === 0 && issues > 0;
  const now = Date.now();
  const publishError = p.showPublish ? (timeError(publishAt, now) ?? server.publishAt) : undefined;
  const unpublishError = timeError(unpublishAt, now, p.showPublish ? publishAt : null) ?? server.unpublishAt;
  const pickPublish = (at: string | null) => {
    setPublishAt(at);
    setServer((s) => ({ ...s, publishAt: undefined }));
  };
  const pickUnpublish = (at: string | null) => {
    setUnpublishAt(at);
    setServer((s) => ({ ...s, unpublishAt: undefined }));
  };
  const when = p.showPublish ? publishAt : unpublishAt;
  const canSend = !blocked && !busy && when !== null && publishError === undefined && unpublishError === undefined;
  const picked = (at: string) => publishAt !== null && instantFrom(publishAt)?.getTime() === instantFrom(at)?.getTime();
  const custom = publishAt !== null && !picks.some((x) => picked(x.at));

  async function submit() {
    const req: ScheduleSubmit = { languages };
    if (p.showPublish) req.publishAt = publishAt;
    if (unpublishAt !== null) req.unpublishAt = unpublishAt;
    else if (p.current?.unpublishAt) req.unpublishAt = null;
    setBusy(true);
    try {
      await p.onSubmit(req);
    } catch (err) {
      // A time the server refused shows on its field; anything else the caller tells. The times stay for another try.
      const times = timeErrorsOf(err);
      if (times) setServer(times);
    } finally {
      setBusy(false);
    }
  }

  // "Pick a date…": the field's own calendar.
  function pickDate() {
    field.current?.querySelector<HTMLButtonElement>(`button[aria-label="${t("forms.datetime.pick")}"]`)?.click();
  }

  const asText = (v: unknown) => (typeof v === "string" && v !== "" ? v : null);
  const zoneHint = (at: string | null) => (at ? t("forms.datetime.siteZone", { zone: zoneText(zone, instantFrom(at) ?? new Date()) }) : undefined);
  // One problem row per issue; in a list of documents each row names its document.
  const rows = p.problems.flatMap((x) => x.issues.map((issue) => ({ id: x.id, issue, text: p.problems.length > 1 ? `${x.title}: ${issue.message}` : issue.message })));

  return (
    <Modal
      open
      title={p.heading ?? t("schedule.title", { title: p.title })}
      onClose={p.onClose}
      footer={
        <>
          {blocked && <span className={styles.blocked}>{t(issues === 1 ? "schedule.fixFirstOne" : "schedule.fixFirst", { n: issues })}</span>}
          <Button variant="ghost" onClick={p.onClose}>
            {t("ui.cancel")}
          </Button>
          <Button variant="primary" loading={busy} disabled={!canSend} onClick={() => void submit()}>
            {when ? t("schedule.submit", { when: scheduleLabel(when, zone) }) : t("schedule.submitEmpty")}
          </Button>
        </>
      }
    >
      <p className={styles.sub}>{t("schedule.sub")}</p>
      {p.showPublish && rows.length > 0 && (
        <div className={styles.problems}>
          <span className={styles.count}>
            <TriangleAlert size={12} aria-hidden="true" />
            {t(issues === 1 ? "doc.checklist.one" : "doc.checklist.many", { n: issues })}
          </span>
          <ul className={styles.list} aria-label={t("doc.checklist")}>
            {rows.map((r, i) => (
              <li key={`${r.id}-${r.issue.pointer}-${i}`} className={styles.row}>
                <TriangleAlert size={16} aria-hidden="true" className={styles.warn} />
                <span className={styles.rowText}>{r.text}</span>
                {p.onFix && (
                  <Button size="sm" onClick={() => p.onFix?.(r.id, r.issue.pointer)}>
                    {t("schedule.fix")}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
      <div className={styles.fields}>
        {p.showPublish && (
          <div ref={field} className={styles.when}>
            <DateTimeField
              label={t("schedule.publishAt")}
              required={false}
              pointer="/publishAt"
              zone={zone}
              placeholder={t("schedule.notSet")}
              hint={zoneHint(publishAt)}
              error={publishError}
              value={publishAt ?? ""}
              onChange={(v) => pickPublish(asText(v))}
            />
            <div className={styles.picks}>
              {picks.map((x) => (
                <button key={x.at} type="button" aria-pressed={picked(x.at)} className={styles.chip} onClick={() => pickPublish(x.at)}>
                  {x.label}
                </button>
              ))}
              <button type="button" aria-pressed={custom} className={styles.chip} onClick={pickDate}>
                {t("schedule.pickDate")}
              </button>
            </div>
          </div>
        )}
        <DateTimeField
          label={t("schedule.unpublishAt")}
          required={false}
          pointer="/unpublishAt"
          zone={zone}
          placeholder={t("schedule.notSet")}
          hint={zoneHint(unpublishAt)}
          error={unpublishError}
          value={unpublishAt ?? ""}
          onChange={(v) => pickUnpublish(asText(v))}
        />
        {p.languagesChoice && (
          <Segmented
            label={t("schedule.languages")}
            value={languages}
            onChange={(v) => setLanguages(v as Languages)}
            options={[
              { value: "this", label: t("schedule.languages.this", { locale: p.locale }) },
              { value: "all", label: t("schedule.languages.all", { n: p.languageCount }) },
            ]}
          />
        )}
      </div>
      {(publishAt !== null || unpublishAt !== null) && (
        <div className={styles.out}>
          {p.showPublish && publishAt !== null && <span className={styles.outLine}>{t("schedule.goesOutOn", { when: scheduleLabel(publishAt, zone) })}</span>}
          {p.showPublish && publishAt !== null && p.address && (
            <div className={styles.outItem}>
              <Globe size={16} aria-hidden="true" />
              <span>
                {t("schedule.liveAt")} <span className={styles.mono}>{p.address}</span>
              </span>
            </div>
          )}
          {unpublishAt !== null && (
            <div className={styles.outItem}>
              <LogOut size={16} aria-hidden="true" />
              <span>{t("schedule.leavesOn", { when: scheduleLabel(unpublishAt, zone) })}</span>
            </div>
          )}
        </div>
      )}
    </Modal>
  );
}
