const pad = (n: number) => String(n).padStart(2, "0");

// "HH:mm" in the browser's time zone.
export function formatTime(d: Date): string {
  return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

// API timestamps are UTC ISO text; the UI shows "YYYY-MM-DD HH:mm" in the browser's zone.
export function formatDateTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${formatTime(d)}`;
}

// "YYYY-MM-DD" of an API timestamp, in the browser's zone.
export function formatDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}
