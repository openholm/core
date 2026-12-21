import { addDays, formatWall, instantFrom, wallOf } from "../forms/datetime";
import { t } from "../i18n/t";
import type { ScheduleRow } from "./api";

// One line of the Scheduled list: a document's publish or unpublish at one time, with every language it covers.
// The entry named and opened is the one in the first of those languages (the site's order).
export interface GroupedRow {
  key: string;
  type: string;
  typeLabel: string;
  entryId: string;
  docId: string;
  title: string;
  action: ScheduleRow["action"];
  at: string;
  failed: boolean;
  error: string;
  byName: string;
  locales: string[];
  // "uk-UA · en-US", or "All 4 languages" when the row covers every language of the site.
  languages: string;
  // The schedules behind the line: a cancel or a dismiss drops each of them.
  rows: ScheduleRow[];
}

export interface DayGroup {
  // "Today · Mon 2026-11-02", "Tomorrow · Tue 2026-11-03", "Thu 2026-11-05".
  day: string;
  rows: GroupedRow[];
}

const pad = (n: number) => String(n).padStart(2, "0");
type Day = { y: number; m: number; d: number };
const dayKey = (d: Day) => `${d.y}-${pad(d.m)}-${pad(d.d)}`;
const weekday = (d: Day) => new Intl.DateTimeFormat("en", { weekday: "short", timeZone: "UTC" }).format(new Date(Date.UTC(d.y, d.m - 1, d.d)));

// The day an instant falls on in the zone, as "YYYY-MM-DD".
export function dayOf(at: Date, zone: string): string {
  return dayKey(wallOf(at, zone));
}

// "today", "tomorrow", "yesterday" or null: where the day of `at` stands from today, both in the zone.
export function relativeDay(at: Date, zone: string, now: Date): "today" | "tomorrow" | "yesterday" | null {
  const today = wallOf(now, zone);
  const day = dayOf(at, zone);
  if (day === dayKey(today)) return "today";
  if (day === dayKey(addDays(today, 1))) return "tomorrow";
  if (day === dayKey(addDays(today, -1))) return "yesterday";
  return null;
}

// The heading of a day: today and tomorrow are named, every day shows its weekday and date.
function heading(at: Date, zone: string, now: Date): string {
  const w = wallOf(at, zone);
  const day = `${weekday(w)} ${formatWall(w).slice(0, 10)}`;
  const rel = relativeDay(at, zone, now);
  if (rel === "today") return t("scheduled.day.today", { day });
  if (rel === "tomorrow") return t("scheduled.day.tomorrow", { day });
  return day;
}

// The languages of a line in the site's order (siteLocales, the default first); a language the site no longer
// lists goes last.
function ordered(locales: string[], siteLocales: string[]): string[] {
  const rank = (l: string) => {
    const i = siteLocales.indexOf(l);
    return i < 0 ? siteLocales.length : i;
  };
  return [...locales].sort((a, b) => rank(a) - rank(b));
}

export function languagesText(locales: string[], siteLocales: string[]): string {
  const all = siteLocales.length > 1 && siteLocales.every((l) => locales.includes(l));
  return all ? t("scheduled.allLanguages", { n: siteLocales.length }) : locales.join(" · ");
}

// The list's days and lines. rows come by time (the server's order); a document's languages scheduled for the same
// action at the same time make one line, a failed run stays apart from a pending one. Days are counted in the zone
// of the site, from now.
export function groupRows(rows: ScheduleRow[], zone: string, now: Date, siteLocales: string[] = []): DayGroup[] {
  const lines = new Map<string, ScheduleRow[]>();
  for (const r of rows) {
    const key = `${r.docId}|${r.at}|${r.action}|${r.failed ? "failed" : ""}`;
    const list = lines.get(key);
    if (list) list.push(r);
    else lines.set(key, [r]);
  }
  const days: DayGroup[] = [];
  const byDay = new Map<string, DayGroup>();
  for (const [key, list] of lines) {
    const locales = ordered(
      list.map((r) => r.locale),
      siteLocales,
    );
    const lead = list.find((r) => r.locale === locales[0]) ?? list[0]!;
    const at = instantFrom(lead.at) ?? now;
    const line: GroupedRow = {
      key,
      type: lead.type,
      typeLabel: lead.typeLabel,
      entryId: lead.entryId,
      docId: lead.docId,
      title: lead.title,
      action: lead.action,
      at: lead.at,
      failed: lead.failed,
      error: list.find((r) => r.error)?.error ?? "",
      byName: lead.byName,
      locales,
      languages: languagesText(locales, siteLocales),
      rows: list,
    };
    const day = dayOf(at, zone);
    let group = byDay.get(day);
    if (!group) {
      group = { day: heading(at, zone, now), rows: [] };
      byDay.set(day, group);
      days.push(group);
    }
    group.rows.push(line);
  }
  return days;
}
