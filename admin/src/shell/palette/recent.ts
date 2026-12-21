import { readStored, writeStored } from "../storage";

// Something opened lately: a document or a screen, shown by the palette on an empty query.
export interface RecentItem {
  kind: "doc" | "screen";
  label: string;
  route: string;
  // A second line: the type of a document, the section of a screen.
  sub?: string;
}

const MAX = 8;
// Per person and site: someone else signing in on this browser never sees what was opened before.
const keyOf = (user: number, site: number) => `openholm.recent.${user}.${site}`;

export function recentItems(user: number, site: number): RecentItem[] {
  try {
    const list: unknown = JSON.parse(readStored(keyOf(user, site)) ?? "[]");
    // Only an in-app path: one leading slash, not "//host" or "/\\host" (those would leave the admin).
    const local = (route: unknown) => typeof route === "string" && /^\/(?![\/\\])/.test(route);
    return Array.isArray(list) ? (list as RecentItem[]).filter((i) => local(i?.route) && typeof i?.label === "string") : [];
  } catch {
    return [];
  }
}

// Puts item first on the person's list for the site (newest first, at most 8, one per route).
export function rememberRecent(user: number, site: number, item: RecentItem): void {
  const rest = recentItems(user, site).filter((i) => i.route !== item.route);
  writeStored(keyOf(user, site), JSON.stringify([item, ...rest].slice(0, MAX)));
}
