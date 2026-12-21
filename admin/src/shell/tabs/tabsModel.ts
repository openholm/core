// The document tabs above the editor: one tab per open document plus the screen tab. Every rule lives here, free of
// React, so the bar and its hook only feed it the address.

// Which screen of a document a tab shows; the tab reopens there.
export type Sub = "editor" | "history" | "translate";

export interface DocRoute {
  type: string;
  // An entry id, or "new" for a document not created yet.
  id: string;
  sub: Sub;
  // pathname + search, as the tab reopens it.
  path: string;
}

export interface DocTab {
  key: string;
  type: string;
  id: string;
  // Shared by the languages of one document; "" until the entry is read.
  docId: string;
  path: string;
  title: string;
  locale: string;
  // The type's panel icon name, "" for the generic one.
  icon: string;
  // When the tab was last focused (ms); the oldest goes first past MAX_TABS.
  at: number;
}

export interface TabsState {
  // The last list or screen of the site (the first, unclosable tab).
  screen: string | null;
  tabs: DocTab[];
  active: string | null;
}

export const MAX_TABS = 20;
export const EMPTY_TABS: TabsState = { screen: null, tabs: [], active: null };

export const tabKey = (type: string, id: string) => `${type}:${id}`;

export function tabsStorageKey(user: number | string, site: number): string {
  return `openholm.tabs.${user}.${site}`;
}

const DOC = /^\/c\/([^/]+)\/([^/]+)(?:\/(history|translate))?$/;

export function docRouteOf(pathname: string, search: string): DocRoute | null {
  const m = DOC.exec(pathname);
  if (!m) return null;
  return { type: m[1]!, id: m[2]!, sub: (m[3] as Sub | undefined) ?? "editor", path: pathname + search };
}

const routeKey = (r: DocRoute) => tabKey(r.type, r.id);

// Opens the document of an address: focus its tab, or (coming from the active tab's new page, or from another
// language of the active tab's document) turn that tab into it, or add a tab after the active one.
export function openRoute(s: TabsState, route: DocRoute, from: DocRoute | null, sameDoc: boolean, seed: { title: string; icon: string }, now: number): TabsState {
  const key = routeKey(route);
  const open = s.tabs.findIndex((t) => t.key === key);
  if (open >= 0) {
    const tabs = s.tabs.slice();
    tabs[open] = { ...tabs[open]!, path: route.path, at: now };
    return { ...s, tabs, active: key };
  }
  const fresh: DocTab = { key, type: route.type, id: route.id, docId: "", path: route.path, title: seed.title, locale: "", icon: seed.icon, at: now };
  const activeAt = s.active === null ? -1 : s.tabs.findIndex((t) => t.key === s.active);
  const fromActive = from !== null && activeAt >= 0 && routeKey(from) === s.active;
  const created = fromActive && from.id === "new" && from.type === route.type;
  if (fromActive && (created || sameDoc)) {
    const old = s.tabs[activeAt]!;
    const tabs = s.tabs.slice();
    tabs[activeAt] = { ...fresh, docId: sameDoc ? old.docId : "", icon: old.icon || seed.icon };
    return { ...s, tabs, active: key };
  }
  const tabs = s.tabs.slice();
  tabs.splice(activeAt >= 0 ? activeAt + 1 : tabs.length, 0, fresh);
  if (tabs.length > MAX_TABS) {
    // Neither the new tab nor the one just left (it was in use until now, whatever its `at` says) goes.
    let oldest = -1;
    tabs.forEach((t, i) => {
      if (t.key !== key && t.key !== s.active && (oldest < 0 || t.at < tabs[oldest]!.at)) oldest = i;
    });
    tabs.splice(oldest, 1);
  }
  return { ...s, tabs, active: key };
}

export function closeTabs(s: TabsState, keys: string[]): TabsState {
  const tabs = s.tabs.filter((t) => !keys.includes(t.key));
  if (tabs.length === s.tabs.length) return s;
  return { ...s, tabs, active: s.active !== null && keys.includes(s.active) ? null : s.active };
}

// The tab that takes over when one closes: the right one, else the left one.
export function neighbourOf(s: TabsState, key: string): DocTab | null {
  const at = s.tabs.findIndex((t) => t.key === key);
  if (at < 0) return null;
  return s.tabs[at + 1] ?? s.tabs[at - 1] ?? null;
}

export function updateTab(s: TabsState, key: string, patch: Partial<Pick<DocTab, "title" | "locale" | "docId">>): TabsState {
  const at = s.tabs.findIndex((t) => t.key === key);
  if (at < 0) return s;
  const old = s.tabs[at]!;
  const next = { ...old, ...patch };
  if (next.title === old.title && next.locale === old.locale && next.docId === old.docId) return s;
  const tabs = s.tabs.slice();
  tabs[at] = next;
  return { ...s, tabs };
}

export function setScreen(s: TabsState, path: string): TabsState {
  return s.screen === path ? s : { ...s, screen: path };
}

// Which tabs fit the bar: the first `capacity`, with the active one always among them.
export function visibleTabs(keys: string[], active: string | null, capacity: number): { shown: string[]; hidden: string[] } {
  const room = Math.max(0, capacity);
  if (keys.length <= room) return { shown: keys, hidden: [] };
  let shown = keys.slice(0, room);
  if (active !== null && keys.includes(active) && !shown.includes(active)) shown = [...keys.slice(0, Math.max(0, room - 1)), active];
  return { shown, hidden: keys.filter((k) => !shown.includes(k)) };
}

// Only an in-app path: one leading slash, not "//host" or "/\host".
const isLocalPath = (path: unknown): path is string => typeof path === "string" && /^\/(?![\/\\])/.test(path);

function tabOf(raw: unknown): DocTab | null {
  if (typeof raw !== "object" || raw === null) return null;
  const t = raw as Record<string, unknown>;
  const strings = ["type", "id", "docId", "path", "title", "locale", "icon"] as const;
  if (strings.some((k) => typeof t[k] !== "string") || typeof t.at !== "number") return null;
  if (!isLocalPath(t.path)) return null;
  const [pathname, search = ""] = (t.path as string).split(/(?=\?)/);
  const route = docRouteOf(pathname!, search);
  if (!route || route.type !== t.type || route.id !== t.id) return null;
  return {
    key: tabKey(route.type, route.id),
    type: route.type,
    id: route.id,
    docId: t.docId as string,
    path: t.path as string,
    title: t.title as string,
    locale: t.locale as string,
    icon: t.icon as string,
    at: t.at,
  };
}

// Reads what the browser kept; anything broken, foreign or from another shape is dropped quietly.
export function loadTabs(raw: string | null): TabsState {
  if (raw === null) return EMPTY_TABS;
  let data: unknown;
  try {
    data = JSON.parse(raw);
  } catch {
    return EMPTY_TABS;
  }
  if (typeof data !== "object" || data === null || Array.isArray(data)) return EMPTY_TABS;
  const d = data as Record<string, unknown>;
  if (!Array.isArray(d.tabs)) return EMPTY_TABS;
  const tabs: DocTab[] = [];
  for (const item of d.tabs) {
    const t = tabOf(item);
    if (t && !tabs.some((x) => x.key === t.key)) tabs.push(t);
    if (tabs.length === MAX_TABS) break;
  }
  const active = typeof d.active === "string" && tabs.some((t) => t.key === d.active) ? d.active : null;
  return { screen: isLocalPath(d.screen) ? d.screen : null, tabs, active };
}
