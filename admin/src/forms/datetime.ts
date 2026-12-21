// Wall-clock dates in a named time zone (the site's, an IANA name) and their UTC instants, with Intl only.

// A wall-clock time: month 1–12.
export interface Wall {
  y: number;
  m: number;
  d: number;
  h: number;
  min: number;
}

const pad = (n: number) => String(n).padStart(2, "0");

// The zone when Intl knows it, else UTC (a site setting from an older runtime).
export function validZone(zone: string | undefined): string {
  if (!zone) return "UTC";
  try {
    new Intl.DateTimeFormat("en", { timeZone: zone });
    return zone;
  } catch {
    return "UTC";
  }
}

// "Europe/Kyiv" -> "Kyiv", "America/New_York" -> "New York"; "UTC" stays.
export function zoneCity(zone: string): string {
  const last = zone.split("/").pop() ?? zone;
  return last.replace(/_/g, " ");
}

// "UTC+2", "UTC-3:30", "UTC" for the zone's offset at that instant.
export function zoneOffset(zone: string, at: Date): string {
  const part = new Intl.DateTimeFormat("en-US", { timeZone: zone, timeZoneName: "shortOffset" }).formatToParts(at).find((p) => p.type === "timeZoneName");
  const name = part?.value ?? "GMT";
  return name.replace(/^GMT/, "UTC");
}

// "Kyiv · UTC+2"; the UTC zone is just "UTC".
export function zoneText(zone: string, at: Date): string {
  const city = zoneCity(zone);
  const offset = zoneOffset(zone, at);
  return city === offset ? city : `${city} · ${offset}`;
}

// The wall-clock time of an instant in the zone.
export function wallOf(at: Date, zone: string): Wall {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone: zone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).formatToParts(at);
  const n = (type: string) => Number(parts.find((p) => p.type === type)?.value ?? 0);
  return { y: n("year"), m: n("month"), d: n("day"), h: n("hour"), min: n("minute") };
}

const asUTC = (w: Wall) => Date.UTC(w.y, w.m - 1, w.d, w.h, w.min);

// The instant a wall-clock time in the zone names. Twice: the offset at the first guess may differ from the offset
// at the answer (around a clock change); a time the clock skips lands just after the change.
export function instantOf(w: Wall, zone: string): Date {
  const target = asUTC(w);
  const offsetAt = (ms: number) => asUTC(wallOf(new Date(ms), zone)) - ms;
  const guess = target - offsetAt(target);
  return new Date(target - offsetAt(guess));
}

// "YYYY-MM-DD HH:mm".
export function formatWall(w: Wall): string {
  return `${w.y}-${pad(w.m)}-${pad(w.d)} ${pad(w.h)}:${pad(w.min)}`;
}

const DAYS_IN = (y: number, m: number) => new Date(Date.UTC(y, m, 0)).getUTCDate();

// A typed "YYYY-MM-DD HH:mm" (a real date, 00:00–23:59), or null.
export function parseWall(text: string): Wall | null {
  const m = /^(\d{4})-(\d{2})-(\d{2}) (\d{2}):(\d{2})$/.exec(text.trim());
  if (!m) return null;
  const [y, mo, d, h, min] = m.slice(1).map(Number) as [number, number, number, number, number];
  if (mo < 1 || mo > 12 || d < 1 || d > DAYS_IN(y, mo) || h > 23 || min > 59) return null;
  return { y, m: mo, d, h, min };
}

// RFC 3339 in UTC without fractions: "2026-11-03T07:00:00Z".
export function isoOf(at: Date): string {
  return at.toISOString().replace(/\.\d{3}Z$/, "Z");
}

// The stored value as an instant, or null when empty or not a date.
export function instantFrom(value: unknown): Date | null {
  if (typeof value !== "string" || value === "") return null;
  const at = new Date(value);
  return Number.isNaN(at.getTime()) ? null : at;
}

// The day `by` days after y-m-d.
export function addDays(w: Pick<Wall, "y" | "m" | "d">, by: number): { y: number; m: number; d: number } {
  const at = new Date(Date.UTC(w.y, w.m - 1, w.d + by));
  return { y: at.getUTCFullYear(), m: at.getUTCMonth() + 1, d: at.getUTCDate() };
}

// The same day `by` months later; a day the month lacks becomes its last ("Jan 31" + 1 -> "Feb 28").
export function addMonths(w: Pick<Wall, "y" | "m" | "d">, by: number): { y: number; m: number; d: number } {
  const first = new Date(Date.UTC(w.y, w.m - 1 + by, 1));
  const y = first.getUTCFullYear();
  const m = first.getUTCMonth() + 1;
  return { y, m, d: Math.min(w.d, DAYS_IN(y, m)) };
}

// The 42 days of a month's grid, Monday first: the month's days with the end of the last month and the start of
// the next one around them.
export function monthGrid(y: number, m: number): { y: number; m: number; d: number }[] {
  const weekday = (new Date(Date.UTC(y, m - 1, 1)).getUTCDay() + 6) % 7; // Monday 0
  return Array.from({ length: 42 }, (_, i) => addDays({ y, m, d: 1 }, i - weekday));
}

// "November 2026".
export function monthTitle(y: number, m: number): string {
  return new Intl.DateTimeFormat("en", { month: "long", year: "numeric", timeZone: "UTC" }).format(new Date(Date.UTC(y, m - 1, 1)));
}
