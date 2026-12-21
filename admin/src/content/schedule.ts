import { ApiError } from "../api/errors";
import type { components } from "../api/schema";
import { addDays, formatWall, instantFrom, instantOf, isoOf, wallOf, zoneText } from "../forms/datetime";
import { t } from "../i18n/t";

// What is scheduled on an entry. The API types the field as always there, but an entry with nothing scheduled
// (and every answer from before the scheduler) carries null or nothing.
export type Schedule = components["schemas"]["ScheduleOut"];
export type ScheduleFailure = NonNullable<Schedule["failed"]>;
export type ScheduleRequest = components["schemas"]["ScheduleInBody"];
export type ScheduleSkip = components["schemas"]["ScheduleSkipOut"];

// The entry's schedule, null when nothing is pending or failed.
export function scheduleOf(e: { schedule?: Schedule | null }): Schedule | null {
  const s = e.schedule;
  if (!s || (!s.publishAt && !s.unpublishAt && !s.failed)) return null;
  return s;
}

// The hour every quick pick goes out at: 09:00 in the site zone.
const PICK_HOUR = 9;

// "2026-11-03 09:00 · Kyiv · UTC+2": the time in the site zone with the zone's offset on that day, so a time
// across a clock change names the offset it really runs at.
export function scheduleLabel(at: string, zone: string): string {
  const instant = instantFrom(at) ?? new Date(at);
  return `${formatWall(wallOf(instant, zone))} · ${zoneText(zone, instant)}`;
}

// The quick picks of the Publish at row: tomorrow at 09:00, and the next Monday at 09:00 after today (a week on
// when tomorrow is that Monday, so the two never name the same time). Days are counted in the site zone.
export function quickPicks(now: Date, zone: string): { label: string; at: string }[] {
  const today = wallOf(now, zone);
  const at = (day: { y: number; m: number; d: number }) => isoOf(instantOf({ ...day, h: PICK_HOUR, min: 0 }, zone));
  const wall = (day: { y: number; m: number; d: number }) => formatWall({ ...day, h: PICK_HOUR, min: 0 });
  const tomorrow = addDays(today, 1);
  // Monday 0 … Sunday 6.
  const weekday = (new Date(Date.UTC(today.y, today.m - 1, today.d)).getUTCDay() + 6) % 7;
  let monday = addDays(today, 7 - weekday);
  if (monday.d === tomorrow.d && monday.m === tomorrow.m && monday.y === tomorrow.y) monday = addDays(monday, 7);
  return [
    { label: t("schedule.tomorrow", { time: wall(tomorrow) }), at: at(tomorrow) },
    { label: t("schedule.monday", { time: wall(monday) }), at: at(monday) },
  ];
}

// The server's answer about the sheet's own times (422 at /publishAt or /unpublishAt: too soon, too far, out of
// order), or null when the error is about something else (the draft's issues, the network).
export function timeErrorsOf(err: unknown): { publishAt?: string; unpublishAt?: string } | null {
  if (!(err instanceof ApiError) || err.status !== 422) return null;
  const out: { publishAt?: string; unpublishAt?: string } = {};
  for (const e of err.problem?.errors ?? []) {
    if (e.location === "/publishAt") out.publishAt ??= e.message ?? t("forms.error.invalid");
    if (e.location === "/unpublishAt") out.unpublishAt ??= e.message ?? t("forms.error.invalid");
  }
  return out.publishAt !== undefined || out.unpublishAt !== undefined ? out : null;
}

const reasons: Record<ScheduleSkip["reason"], string> = {
  nothing_to_publish: "schedule.skip.nothing",
  issues: "schedule.skip.issues",
  not_live: "schedule.skip.notLive",
  order: "schedule.skip.order",
};

// "uk (nothing to publish), de (has problems)": the languages a schedule of all languages left alone, and why.
export function skippedText(skipped: ScheduleSkip[]): string {
  return skipped.map((s) => `${s.locale} (${t(reasons[s.reason])})`).join(", ");
}
