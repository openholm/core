import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router";
import { ApiError } from "../../api/errors";
import { labelText, listPathOf } from "../../content/labels";
import type { Entry } from "../../content/useEntry";
import { entryQuery } from "../../content/useEntry";
import type { Manifest } from "../context";
import { readStored, writeStored } from "../storage";
import { screenOf } from "./screenTab";
import type { DocRoute, TabsState } from "./tabsModel";
import { closeTabs, docRouteOf, EMPTY_TABS, loadTabs, neighbourOf, openRoute, setScreen, tabKey, tabsStorageKey, updateTab } from "./tabsModel";

export interface DocTabsApi {
  state: TabsState;
  // The document screen the address shows, or null.
  route: DocRoute | null;
  // The first tab: where it leads, its label and icon; null off document screens.
  screen: { path: string; label: string; icon: ReactNode } | null;
  select(key: string): void;
  selectScreen(): void;
  close(key: string): void;
  closeOthers(key: string): void;
  // The active document has an unsaved or failed save (the editor reports it).
  unsaved: boolean;
  setUnsaved(on: boolean): void;
}

interface Options {
  userId: number;
  siteId: number | undefined;
  manifest: Manifest | undefined;
}

// What a navigation that closes tabs carries: the keys go once that navigation went through (the editor's leave
// guard may stop it, and then the tab stays).
interface CloseState {
  closeTabs?: unknown;
}

// The panel icon name the type's list item declares, "" for none.
function iconOf(manifest: Manifest, listPath: string): string {
  for (const s of manifest.sections) for (const i of s.items) if (i.route === listPath) return i.icon ?? "";
  return "";
}

// The document tabs of this account on this site: fed by the address, kept in the browser, refreshed from the entry
// the screen reads (same query, no extra request).
export function useDocTabs({ userId, siteId, manifest }: Options): DocTabsApi {
  const location = useLocation();
  const navigate = useNavigate();
  const client = useQueryClient();

  const storageKey = siteId === undefined ? null : tabsStorageKey(userId, siteId);
  const [store, setStore] = useState(() => ({ key: storageKey, state: storageKey ? loadTabs(readStored(storageKey)) : EMPTY_TABS }));
  // Another site (or account): its own set, read at once.
  let current = store;
  if (store.key !== storageKey) {
    current = { key: storageKey, state: storageKey ? loadTabs(readStored(storageKey)) : EMPTY_TABS };
    setStore(current);
  }
  const state = current.state;
  // A rule that changes nothing keeps the store as it is: no render of the frame, no write to the browser.
  const update = useCallback(
    (f: (s: TabsState) => TabsState) =>
      setStore((prev) => {
        const next = f(prev.state);
        return next === prev.state ? prev : { ...prev, state: next };
      }),
    [],
  );

  useEffect(() => {
    if (store.key !== null) writeStored(store.key, JSON.stringify(store.state));
  }, [store]);

  const routeNow = docRouteOf(location.pathname, location.search);
  const route = routeNow && manifest?.collections[routeNow.type] ? routeNow : null;

  // The address decides: a document screen opens or focuses its tab, a screen an item claims becomes the screen tab.
  // Once per navigation (a manifest read again later must not reopen a tab removed meanwhile).
  const prev = useRef<DocRoute | null>(null);
  const seen = useRef("");
  // History entries whose closing was applied: Back/Forward onto one again must not close a tab reopened meanwhile.
  const closed = useRef(new Set<string>());
  useEffect(() => {
    if (!manifest || siteId === undefined) return;
    const mark = `${siteId}:${location.key}`;
    if (seen.current === mark) return;
    seen.current = mark;
    const path = location.pathname + location.search;
    const r = docRouteOf(location.pathname, location.search);
    const collection = r ? manifest.collections[r.type] : undefined;
    if (r && collection) {
      const from = prev.current;
      const cached = (type: string, id: string) => (id === "new" ? undefined : client.getQueryData<Entry>(entryQuery(siteId, type, id).queryKey));
      const target = cached(r.type, r.id);
      const source = from ? cached(from.type, from.id) : undefined;
      // Another language of the document the previous screen showed (language chip, side by side → editor).
      const sameDoc =
        from !== null &&
        from.type === r.type &&
        from.id !== r.id &&
        (!!source?.languages?.some((l) => l.id === r.id) || !!target?.languages?.some((l) => l.id === from.id) || (!!source && !!target && source.docId === target.docId));
      const title = target?.title ?? (r.id === "new" ? labelText(collection, "new", "editor.newTitle") : "");
      const icon = iconOf(manifest, listPathOf(r.type, collection));
      update((s) => openRoute(s, r, from, sameDoc, { title, icon }, Date.now()));
      prev.current = r;
    } else {
      if (screenOf(path, manifest)) update((s) => setScreen(s, path));
      prev.current = null;
    }
    const closing = (location.state as CloseState | null)?.closeTabs;
    if (Array.isArray(closing) && !closed.current.has(location.key)) {
      closed.current.add(location.key);
      update((s) => closeTabs(s, closing.filter((k): k is string => typeof k === "string")));
    }
  }, [location.key, location.pathname, location.search, location.state, manifest, siteId, client, update]);

  // The open document's title, language and docId follow its entry; one that is gone or forbidden loses its tab.
  const existing = route && route.id !== "new" && siteId !== undefined ? route : null;
  const info = useQuery({ ...entryQuery(siteId ?? 0, existing?.type ?? "", existing?.id ?? ""), enabled: existing !== null });
  const infoKey = existing ? tabKey(existing.type, existing.id) : null;
  const data = existing ? info.data : undefined;
  const error = existing ? info.error : null;
  useEffect(() => {
    if (infoKey === null) return;
    if (data) update((s) => updateTab(s, infoKey, { title: data.title, locale: data.locale, docId: data.docId }));
    else if (error instanceof ApiError && (error.status === 404 || error.status === 403)) update((s) => closeTabs(s, [infoKey]));
  }, [infoKey, data, error, update]);

  const [unsaved, setUnsavedState] = useState(false);
  const setUnsaved = useCallback((on: boolean) => setUnsavedState(on), []);

  const activeKey = route ? tabKey(route.type, route.id) : null;
  const collection = route && manifest ? manifest.collections[route.type] : undefined;
  const fallback = route && collection ? listPathOf(route.type, collection) : "/";
  let screen: DocTabsApi["screen"] = null;
  if (route && manifest) {
    const stored = state.screen !== null ? screenOf(state.screen, manifest) : null;
    const path = stored ? state.screen! : fallback;
    const shown = stored ?? screenOf(fallback, manifest);
    screen = { path, label: shown?.label ?? "", icon: shown?.icon ?? null };
  }

  const go = (path: string, closing?: string[]) => void navigate(path, closing ? { state: { closeTabs: closing } } : undefined);

  return {
    state,
    route,
    screen,
    select: (key) => {
      const tab = state.tabs.find((x) => x.key === key);
      if (tab && key !== activeKey) go(tab.path);
    },
    selectScreen: () => {
      if (screen) go(screen.path);
    },
    close: (key) => {
      if (key !== activeKey) {
        update((s) => closeTabs(s, [key]));
        return;
      }
      go(neighbourOf(state, key)?.path ?? screen?.path ?? fallback, [key]);
    },
    closeOthers: (key) => {
      const others = state.tabs.filter((x) => x.key !== key).map((x) => x.key);
      const tab = state.tabs.find((x) => x.key === key);
      if (key === activeKey || !tab) update((s) => closeTabs(s, others));
      else go(tab.path, others);
    },
    unsaved,
    setUnsaved,
  };
}
