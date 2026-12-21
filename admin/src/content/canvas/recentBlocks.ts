// The block types last inserted from the "/" menu on a site, newest first (the "Recent" group); kept in this browser.
const MAX = 3;
const key = (site: number) => `openholm.slash.recent.${site}`;

export function recentBlocks(site: number): string[] {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(key(site)) ?? "[]");
    return Array.isArray(v) ? v.filter((k): k is string => typeof k === "string").slice(0, MAX) : [];
  } catch {
    return [];
  }
}

export function rememberBlock(site: number, k: string): void {
  try {
    localStorage.setItem(key(site), JSON.stringify([k, ...recentBlocks(site).filter((x) => x !== k)].slice(0, MAX)));
  } catch {
    // Storage blocked or full: nothing remembered.
  }
}
