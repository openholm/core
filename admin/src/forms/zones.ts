// The IANA time zones this browser knows, UTC first; `current` is kept when the list lacks it (an alias such as
// Europe/Kiev). Empty when the browser cannot list them: the field is then a plain text box.
export function timeZones(current: string): string[] {
  let list: string[] = [];
  try {
    list = Intl.supportedValuesOf("timeZone");
  } catch {
    return [];
  }
  if (list.length === 0) return [];
  return [...new Set(["UTC", ...list, ...(current ? [current] : [])])];
}
