import { ChevronDown, FileText, X } from "lucide-react";
import type { KeyboardEvent, MouseEvent, ReactNode } from "react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { t } from "../../i18n/t";
import { ContextMenu, copyText, Menu, useToast } from "../../ui";
import type { MenuItem } from "../../ui";
import { itemIcon } from "../itemIcons";
import styles from "./DocTabs.module.css";
import type { DocTab } from "./tabsModel";
import { visibleTabs } from "./tabsModel";

export interface DocTabsProps {
  tabs: DocTab[];
  active: string | null;
  // Copied links name the site, so they open on it in any browser.
  siteId: number;
  screen: { label: string; icon: ReactNode };
  // Language codes only mean something on a site with more than one.
  multiLang: boolean;
  unsaved: boolean;
  onSelect: (key: string) => void;
  onSelectScreen: () => void;
  onClose: (key: string) => void;
  onCloseOthers: (key: string) => void;
}

// Tabs shrink to this width before the rest fold into «+N»; room is kept for that button.
const MIN_TAB = 120;
const MORE = 64;

export const tabTitle = (tab: DocTab) => tab.title || t("list.untitled");

// The admin address of a tab with its site (?site=, read on entry), as the admin's other shareable links carry it.
function linkOf(path: string, siteId: number): string {
  const url = new URL(path, window.location.origin);
  url.searchParams.set("site", String(siteId));
  return url.href;
}

// How many document tabs fit the list's width; everything fits until the width is known (no ResizeObserver).
function useCapacity(list: React.RefObject<HTMLDivElement | null>, first: React.RefObject<HTMLDivElement | null>): number {
  const [width, setWidth] = useState<number | null>(null);
  useEffect(() => {
    const el = list.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver((entries) => {
      const w = entries[0]?.contentRect.width;
      if (w !== undefined) setWidth(w);
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, [list]);
  if (width === null) return Number.POSITIVE_INFINITY;
  return Math.max(1, Math.floor((width - (first.current?.offsetWidth ?? 0) - MORE) / MIN_TAB));
}

// The document tabs bar above the editor: the screen tab, then one tab per open document; tabs that do not fit fold
// into «+N ▾». The tab list is one Tab stop: arrows move, Enter opens, Delete closes, Shift+F10 or the context key
// opens the tab's menu (as a right click does).
export function DocTabs({ tabs, active, siteId, screen, multiLang, unsaved, onSelect, onSelectScreen, onClose, onCloseOthers }: DocTabsProps) {
  const toast = useToast();
  const list = useRef<HTMLDivElement>(null);
  const first = useRef<HTMLDivElement>(null);
  const capacity = useCapacity(list, first);
  const { shown, hidden } = visibleTabs(
    tabs.map((x) => x.key),
    active,
    capacity,
  );
  const shownTabs = shown.map((k) => tabs.find((x) => x.key === k)!);
  const hiddenTabs = hidden.map((k) => tabs.find((x) => x.key === k)!);

  const [menu, setMenu] = useState<{ key: string; x: number; y: number } | null>(null);
  // After a keyboard close, focus goes to the tab that took the closed one's place (the screen tab when none), once
  // the closed one is really gone: closing the active tab first navigates, and the guard may keep it.
  const refocus = useRef<{ gone: string; to: string | null } | null>(null);

  const tabEls = () => Array.from(list.current?.querySelectorAll<HTMLElement>('[role="tab"]') ?? []);
  const tabEl = (key: string) => list.current?.querySelector<HTMLElement>(`[data-key="${CSS.escape(key)}"]`) ?? null;

  useLayoutEffect(() => {
    const want = refocus.current;
    if (want === null || tabEl(want.gone)) return;
    refocus.current = null;
    const target = (want.to !== null ? tabEl(want.to) : null) ?? first.current;
    target?.focus();
  });

  const menuTab = menu ? tabs.find((x) => x.key === menu.key) : undefined;
  const closeMenu = () => {
    const key = menu?.key;
    setMenu(null);
    if (key) tabEl(key)?.focus();
  };
  const menuItems: MenuItem[] = menuTab
    ? [
        { id: "close", label: t("tabs.closeOne"), onSelect: () => onClose(menuTab.key) },
        { id: "others", label: t("tabs.closeOthers"), disabled: tabs.length < 2, onSelect: () => onCloseOthers(menuTab.key) },
        {
          id: "copy",
          label: t("link.copy"),
          onSelect: () =>
            void copyText(linkOf(menuTab.path, siteId)).then((ok) => {
              if (ok) toast.push({ message: t("link.copied") });
            }),
        },
      ]
    : [];

  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    const els = tabEls();
    const at = els.indexOf(document.activeElement as HTMLElement);
    if (at < 0) return;
    const key = els[at]!.dataset.key;
    if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
      e.preventDefault();
      const step = e.key === "ArrowRight" ? 1 : -1;
      els[(at + step + els.length) % els.length]?.focus();
    } else if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      els[at]!.click();
    } else if ((e.key === "Delete" || e.key === "Backspace") && key) {
      // Backspace too: a Mac keyboard's delete key.
      e.preventDefault();
      const i = tabs.findIndex((x) => x.key === key);
      const to = tabs[i + 1] ?? tabs[i - 1];
      refocus.current = { gone: key, to: to?.key ?? null };
      onClose(key);
    } else if (key && (e.key === "ContextMenu" || (e.key === "F10" && e.shiftKey))) {
      e.preventDefault();
      const r = els[at]!.getBoundingClientRect();
      setMenu({ key, x: r.left, y: r.bottom });
    }
  }

  const activeShown = active !== null && shown.includes(active);

  return (
    <div className={styles.bar}>
      <div ref={list} role="tablist" aria-label={t("tabs.label")} className={styles.list} onKeyDown={onKeyDown}>
        <div ref={first} role="tab" aria-selected={false} tabIndex={activeShown ? -1 : 0} className={styles.tab} onClick={onSelectScreen}>
          {screen.icon}
          <span className={styles.title}>{screen.label}</span>
        </div>
        {shownTabs.map((tab) => {
          const on = tab.key === active;
          const title = tabTitle(tab);
          return (
            <div
              key={tab.key}
              data-key={tab.key}
              role="tab"
              aria-selected={on}
              tabIndex={on ? 0 : -1}
              className={`${styles.tab} ${on ? styles.on : ""}`}
              onClick={() => onSelect(tab.key)}
              onMouseDown={(e: MouseEvent) => {
                // No autoscroll on a middle press: the click closes the tab.
                if (e.button === 1) e.preventDefault();
              }}
              onAuxClick={(e) => {
                if (e.button !== 1) return;
                e.preventDefault();
                onClose(tab.key);
              }}
              onContextMenu={(e) => {
                e.preventDefault();
                setMenu({ key: tab.key, x: e.clientX, y: e.clientY });
              }}
            >
              {itemIcon(tab.icon) ?? <FileText size={16} aria-hidden="true" />}
              <span className={styles.title} title={title}>
                {title}
              </span>
              {multiLang && tab.locale && <span className={styles.locale}>{tab.locale}</span>}
              {on && unsaved && <span className={styles.dot} role="img" aria-label={t("tabs.unsaved")} />}
              <button
                type="button"
                tabIndex={-1}
                className={styles.close}
                aria-label={t("tabs.close", { title })}
                onClick={(e) => {
                  e.stopPropagation();
                  onClose(tab.key);
                }}
              >
                <X size={13} aria-hidden="true" />
              </button>
            </div>
          );
        })}
      </div>
      {hiddenTabs.length > 0 && (
        <Menu
          label={t("tabs.more", { n: hiddenTabs.length })}
          align="end"
          triggerProps={{ className: styles.more }}
          trigger={
            <>
              +{hiddenTabs.length}
              <ChevronDown size={13} aria-hidden="true" />
            </>
          }
          items={hiddenTabs.map((tab) => ({
            id: tab.key,
            label: tabTitle(tab),
            ...(multiLang && tab.locale ? { hint: tab.locale } : {}),
            onSelect: () => onSelect(tab.key),
          }))}
        />
      )}
      <ContextMenu at={menu && { x: menu.x, y: menu.y }} label={t("tabs.menu")} items={menuItems} onClose={closeMenu} />
    </div>
  );
}
