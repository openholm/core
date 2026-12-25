import { useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, CalendarDays, Globe, TriangleAlert } from "lucide-react";
import type { KeyboardEvent, SyntheticEvent } from "react";
import { useRef, useState } from "react";
import { useNavigate } from "react-router";
import { scheduleLabel } from "../content/schedule";
import { formatWall, instantFrom, validZone, wallOf, zoneText } from "../forms/datetime";
import { t, tOr } from "../i18n/t";
import { useShell } from "../shell/context";
import { useSites } from "../sites/api";
import { Avatar, Button, EmptyState, InlineAlert, Menu, Skeleton, useToast } from "../ui";
import { refreshSchedules, unscheduleRows, useSchedules } from "./api";
import type { GroupedRow } from "./group";
import { groupRows, relativeDay } from "./group";
import lib from "../media/library.module.css";
import styles from "./scheduled.module.css";

// Clicks and keys in a row's buttons and menu (its popover is a portal, but React events still bubble here) are
// theirs: they never open the row.
const keep = (e: SyntheticEvent) => e.stopPropagation();

// "today 09:00 · Kyiv · UTC+2" for a time near now, else the full "2026-11-01 09:00 · Kyiv · UTC+2".
function whenText(at: string, zone: string, now: Date): string {
  const instant = instantFrom(at) ?? now;
  const rel = relativeDay(instant, zone, now);
  if (!rel) return scheduleLabel(at, zone);
  return t(`scheduled.when.${rel}`, { time: `${formatWall(wallOf(instant, zone)).slice(11)} · ${zoneText(zone, instant)}` });
}

// The Scheduled screen: every scheduled publish and unpublish of the site the person may publish, by day in the
// site's zone, failed runs on top with a banner. A row opens its document; a failed one is reviewed from there, or
// dismissed here.
export function Scheduled() {
  const { site, manifest } = useShell();
  const zone = validZone(manifest.site.timeZone);
  const navigate = useNavigate();
  const client = useQueryClient();
  const toast = useToast();
  const schedules = useSchedules(site.id);
  const sites = useSites();
  const [busy, setBusy] = useState(false);
  const body = useRef<HTMLDivElement>(null);
  const rows = schedules.data ?? [];
  const now = new Date();
  const siteLocales = sites.data?.find((s) => s.id === site.id)?.locales.map((l) => l.code) ?? [];
  const days = groupRows(rows, zone, now, siteLocales);
  const lines = days.flatMap((d) => d.rows);
  const failed = lines.filter((l) => l.failed);

  const open = (line: GroupedRow) => void navigate(`/c/${line.type}/${line.entryId}`);

  // Drops the line's schedules (every language of it); a failed line is dismissed the same way.
  async function drop(line: GroupedRow) {
    setBusy(true);
    try {
      const bad = await unscheduleRows(site.id, line.rows);
      if (bad > 0) toast.push({ message: t("scheduled.changeFailed"), tone: "error" });
      else toast.push({ message: line.failed ? t("scheduled.dismissed", { title: line.title }) : t("schedule.cancelled"), tone: "success" });
      await refreshSchedules(client, site.id);
    } finally {
      setBusy(false);
    }
  }

  // ↑↓ move between the rows, ↵ opens the document.
  function onRowKeyDown(e: KeyboardEvent<HTMLElement>, index: number, line: GroupedRow) {
    if (e.target !== e.currentTarget) return;
    if (e.key === "Enter") {
      e.preventDefault();
      open(line);
      return;
    }
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
    e.preventDefault();
    const to = index + (e.key === "ArrowDown" ? 1 : -1);
    body.current?.querySelector<HTMLElement>(`[data-row="${to}"]`)?.focus();
  }

  // A failed unpublish left the page live, a failed publish sent nothing out: the banner says which (keys end in
  // "", "Unpublish" or, for both kinds, "Mixed").
  const kinds = new Set(failed.map((f) => f.action));
  const kind = kinds.size > 1 ? "Mixed" : kinds.has("unpublish") ? "Unpublish" : "";
  let banner = null;
  if (failed.length === 1) {
    const f = failed[0]!;
    const error = f.error.trim().replace(/\.$/, "");
    banner = (
      <InlineAlert
        tone="error"
        action={
          <Button size="sm" onClick={() => open(f)}>
            {t("scheduled.banner.review")}
          </Button>
        }
      >
        <b>{t(`scheduled.banner.one${kind}`)}</b>{" "}
        {t(`${error ? "scheduled.banner.detail" : "scheduled.banner.detailBare"}${kind}`, { title: f.title, locales: f.locales.join(", "), when: whenText(f.at, zone, now), error })}
      </InlineAlert>
    );
  } else if (failed.length > 1) {
    banner = (
      <InlineAlert tone="error">
        <b>{t(`scheduled.banner.many${kind}`, { n: failed.length })}</b> {t(`scheduled.banner.nothing${kind}`)}
      </InlineAlert>
    );
  }

  let content;
  if (rows.length === 0 && schedules.isError && !schedules.isFetching) {
    content = (
      <InlineAlert
        tone="error"
        action={
          <Button size="sm" onClick={() => void schedules.refetch()}>
            {t("media.lib.error.retry")}
          </Button>
        }
      >
        {t("scheduled.error")}
      </InlineAlert>
    );
  } else if (rows.length === 0 && (schedules.isPending || schedules.isFetching)) {
    content = (
      <div role="status" aria-busy="true" aria-label={t("scheduled.loading")} className={styles.loading}>
        {Array.from({ length: 6 }, (_, i) => (
          <Skeleton key={i} height={40} />
        ))}
      </div>
    );
  } else if (rows.length === 0) {
    content = (
      <EmptyState
        icon={<CalendarDays size={24} />}
        title={t("scheduled.empty.title")}
        description={t("scheduled.empty.body")}
        action={<p className={styles.more}>{t("scheduled.empty.server")}</p>}
      />
    );
  } else {
    let index = 0;
    content = (
      <>
        <div role="table" aria-label={t("scheduled.table")} className={styles.table}>
          <div role="row" className={`${styles.row} ${styles.head}`}>
            <span role="columnheader">{t("scheduled.col.when")}</span>
            <span role="columnheader">{t("scheduled.col.action")}</span>
            <span role="columnheader">{t("scheduled.col.document")}</span>
            <span role="columnheader">{t("scheduled.col.languages")}</span>
            <span role="columnheader">{t("scheduled.col.by")}</span>
            <span role="columnheader" />
          </div>
          {days.map((d) => (
            <div role="rowgroup" key={d.day} aria-label={d.day}>
              <div role="row" className={styles.day}>
                <span role="cell">{d.day}</span>
              </div>
              {d.rows.map((line) => {
                const i = index++;
                const actionKey = `scheduled.action.${line.action}${line.failed ? "Failed" : ""}`;
                const icon = line.failed ? <TriangleAlert size={14} /> : line.action === "publish" ? <ArrowUp size={14} /> : <ArrowDown size={14} />;
                const tone = line.failed ? styles.fail : line.action === "unpublish" ? styles.unpublish : "";
                return (
                  <div
                    role="row"
                    key={line.key}
                    tabIndex={0}
                    data-row={i}
                    className={`${styles.row} ${styles.line} ${line.failed ? styles.failed : ""}`}
                    onClick={() => open(line)}
                    onKeyDown={(e) => onRowKeyDown(e, i, line)}
                  >
                    <span role="cell" className={styles.when}>
                      {formatWall(wallOf(instantFrom(line.at) ?? now, zone))}
                    </span>
                    <span role="cell">
                      <span className={`${styles.act} ${tone}`}>
                        <span aria-hidden="true">{icon}</span>
                        {t(actionKey)}
                      </span>
                    </span>
                    <span role="cell" className={styles.doc}>
                      <span className={styles.title} title={line.title}>
                        {line.title || t("list.untitled")}
                      </span>
                      <span className={styles.type}>{tOr(line.typeLabel, line.typeLabel)}</span>
                    </span>
                    <span role="cell" className={styles.locs} title={line.locales.join(" · ")}>
                      {line.languages}
                    </span>
                    <span role="cell" className={styles.who}>
                      {line.byName && <Avatar name={line.byName} size="xs" />}
                      <span>{line.byName || "—"}</span>
                    </span>
                    <span role="cell" className={styles.tools} onClick={keep} onKeyDown={keep}>
                      {line.failed && (
                        <Button size="sm" onClick={() => open(line)}>
                          {t("scheduled.review")}
                        </Button>
                      )}
                      <Menu
                        label={t("scheduled.options", { title: line.title })}
                        items={[
                          line.failed
                            ? { id: "dismiss", label: t("scheduled.dismiss"), disabled: busy, onSelect: () => void drop(line) }
                            : { id: "cancel", label: t("editor.cancelSchedule"), disabled: busy, onSelect: () => void drop(line) },
                        ]}
                      />
                    </span>
                  </div>
                );
              })}
            </div>
          ))}
        </div>
        <p className={styles.keys}>
          {t("scheduled.keys")} <kbd>↑</kbd>
          <kbd>↓</kbd> {t("scheduled.keys.move")} · <kbd>↵</kbd> {t("scheduled.keys.open")}
        </p>
      </>
    );
  }

  return (
    <section className={lib.library} aria-label={t("scheduled.title")}>
      <header className={lib.head}>
        <div className={lib.trashHead}>
          <h1 className={lib.title}>{t("scheduled.title")}</h1>
          <span className={styles.tz}>
            <Globe size={14} aria-hidden="true" />
            {t("scheduled.sub", { zone: zoneText(zone, now) })}
          </span>
        </div>
      </header>
      <div ref={body} className={lib.body}>
        {banner}
        {content}
      </div>
    </section>
  );
}
