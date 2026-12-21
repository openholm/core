import type { KeyboardEvent } from "react";
import { useCallback, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { ChevronLeft, ChevronRight, X } from "lucide-react";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { IconButton, InlineAlert, Skeleton } from "../ui";
import type { MediaItem } from "./api";
import { useMediaItem } from "./api";
import { FileView } from "./FileView";
import { SaveTrackerContext } from "./saveTracker";
import styles from "./drawer.module.css";

// The library's files around the open one, for "2 of 248" and prev/next.
export interface DrawerList {
  items: MediaItem[];
  // How many files the list has in all; undefined while unknown.
  total?: number;
  // A filter narrows the list: a file that no longer matches has "Left the filter".
  filtered: boolean;
  hasMore: boolean;
  // Loads the next page; resolves with every file loaded then.
  loadMore: () => Promise<MediaItem[]>;
}

export interface FileDrawerProps {
  pid: string;
  list: DrawerList;
  // Another file in the drawer (prev/next, a poster's video).
  onOpen: (pid: string) => void;
  onClose: () => void;
}

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), iframe, video[controls], [tabindex]:not([tabindex="-1"])';

// Arrow keys there are the control's own, not prev/next.
const OWN_ARROWS = "input, textarea, select, video, [role=menu], [role=dialog] [role=dialog]";

// The file drawer over the library: a dialog that keeps focus inside, ← and → step through the library's files,
// Escape closes and focus goes back to where it was.
export function FileDrawer({ pid, list, onOpen, onClose }: FileDrawerProps) {
  const { site } = useShell();
  const query = useMediaItem(site.id, pid);
  const item = query.data ?? list.items.find((i) => i.pid === pid);
  const aside = useRef<HTMLElement>(null);
  // Saves of fields left on the way out (Escape, Close, the scrim).
  const saves = useRef(new Set<Promise<boolean>>());
  const track = useCallback((save: Promise<boolean>) => {
    saves.current.add(save);
    void save.finally(() => saves.current.delete(save));
  }, []);

  // Closing leaves the field being typed in, which saves it; the drawer closes once every save is in, and stays
  // open (focus on it) when one failed, so its note is seen.
  function requestClose() {
    const active = document.activeElement;
    if (active instanceof HTMLElement && aside.current?.contains(active)) active.blur();
    const pending = [...saves.current];
    if (pending.length === 0) {
      onClose();
      return;
    }
    void Promise.all(pending).then((done) => {
      if (done.every(Boolean)) onClose();
      else aside.current?.focus();
    });
  }

  // Where the file sits in the list; when it left the list, where it was.
  const index = list.items.findIndex((i) => i.pid === pid);
  const [was, setWas] = useState(index);
  if (index >= 0 && index !== was) setWas(index);
  const at = index >= 0 ? index : was;
  const prevPid = at > 0 ? list.items[at - 1]?.pid : undefined;
  const nextPid = list.items[index >= 0 ? index + 1 : was]?.pid;
  const canNext = nextPid !== undefined || (at >= 0 && list.hasMore);
  let pos = "";
  if (index >= 0) pos = t("media.file.pos", { n: index + 1, total: list.total ?? list.items.length });
  else if (list.filtered && was >= 0) pos = t("media.file.leftFilter");

  async function next() {
    if (nextPid) {
      onOpen(nextPid);
      return;
    }
    if (!canNext) return;
    const more = await list.loadMore();
    const n = more[index >= 0 ? index + 1 : was];
    if (n) onOpen(n.pid);
  }
  const prev = () => prevPid && onOpen(prevPid);

  // Focus moves in on open and back to the opener (the tile) on close.
  useEffect(() => {
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    aside.current?.focus();
    return () => {
      if (opener?.isConnected) opener.focus();
    };
  }, []);

  function onKeyDown(e: KeyboardEvent<HTMLElement>) {
    // Keys of a sheet over the drawer (a portal) are its own.
    if (!aside.current?.contains(e.target as Node)) return;
    if (e.key === "Escape") {
      e.preventDefault();
      requestClose();
      return;
    }
    if (e.key === "Tab") {
      // Items of an open Menu portaled into the drawer are not Tab stops.
      const nodes = Array.from(aside.current.querySelectorAll<HTMLElement>(FOCUSABLE)).filter((el) => !el.closest('[role="menu"]'));
      const first = nodes[0];
      const last = nodes[nodes.length - 1];
      if (!first || !last) return;
      if (e.shiftKey && (document.activeElement === first || document.activeElement === aside.current)) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
      return;
    }
    if ((e.key !== "ArrowLeft" && e.key !== "ArrowRight") || e.altKey || e.ctrlKey || e.metaKey) return;
    if ((e.target as HTMLElement).closest(OWN_ARROWS)) return;
    e.preventDefault();
    if (e.key === "ArrowLeft") prev();
    else void next();
  }

  const nav = { pos, canPrev: prevPid !== undefined, canNext, prev, next: () => void next() };

  return createPortal(
    <>
      <div className={styles.scrim} aria-hidden="true" onMouseDown={requestClose} />
      <aside
        ref={aside}
        role="dialog"
        aria-modal="true"
        aria-label={t("media.file.label", { name: item?.name ?? "" })}
        tabIndex={-1}
        className={styles.drawer}
        onKeyDown={onKeyDown}
      >
        {item ? (
          <SaveTrackerContext value={track}>
            <FileView key={pid} item={item} nav={nav} onOpen={onOpen} onClose={requestClose} onGone={onClose} />
          </SaveTrackerContext>
        ) : (
          <>
            <header className={styles.head}>
              <IconButton label={t("media.file.prev")} icon={<ChevronLeft size={16} />} disabled={!nav.canPrev} onClick={nav.prev} />
              <IconButton label={t("media.file.next")} icon={<ChevronRight size={16} />} disabled={!nav.canNext} onClick={nav.next} />
              <span className={styles.grow} />
              <IconButton label={t("ui.close")} icon={<X size={16} />} onClick={requestClose} />
            </header>
            <div className={styles.loading}>
              {query.isError ? <InlineAlert tone="error">{t("media.file.loadFailed")}</InlineAlert> : <Skeleton shape="block" height={240} />}
            </div>
          </>
        )}
      </aside>
    </>,
    document.body,
  );
}
