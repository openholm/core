import { useRef, useState } from "react";
import { t } from "../i18n/t";
import { InlineAlert } from "../ui";
import { ConflictBanner } from "./ConflictBanner";
import type { ConflictInfo } from "./editorState";
import type { Autosave } from "./useAutosave";
import type { useConflict } from "./useConflict";
import type { Entry } from "./useEntry";
import { useFollowEntry } from "./useFollowEntry";

interface Outside {
  entry: Entry | undefined;
  read: (id: string) => Promise<Entry>;
  version: () => string;
  // Whether the server's draft is the one the screen started from.
  same: (fresh: Entry) => boolean;
  // Takes the version and the state of the entry read.
  take: (fresh: Entry) => void;
  // Something is typed that is not saved.
  edited: () => boolean;
  autosave: Autosave;
  conflicts: ReturnType<typeof useConflict>;
  reload: (() => Promise<void>) | undefined;
}

// What happens to an open entry elsewhere, for the editor and the side-by-side screen. The same draft: its state is
// taken in silence. Another draft: a notice with Reload, or the conflict banner when something is typed. Gone: a notice,
// and nothing is saved any more. Render `banner` under the header and wrap what writes in `during`.
export function useOutside({ entry, read, version, same, take, edited, autosave, conflicts, reload }: Outside) {
  const [notice, setNoticeState] = useState<ConflictInfo | null>(null);
  const noticeRef = useRef(notice);
  const setNotice = (next: ConflictInfo | null) => {
    noticeRef.current = next;
    setNoticeState(next);
  };
  const [gone, setGone] = useState(false);
  const goneRef = useRef(gone);
  const work = useRef({ running: 0, started: 0 });
  const [reloading, setReloading] = useState(false);

  // Someone else's draft against what is typed: the banner with both ways out takes the notice's place.
  function conflict(info: ConflictInfo) {
    setNotice(null);
    conflicts.set(info);
    autosave.stop();
  }

  // The entry as the server has it now, from a read or from the answer of a call that did not check the version.
  function fresh(e: Entry) {
    const back = goneRef.current;
    if (back) {
      goneRef.current = false;
      setGone(false);
    }
    // The banner is up and the saves are stopped: its two buttons decide.
    if (conflicts.conflict) return;
    if (!same(e)) {
      const info = { name: e.updatedByName || undefined, at: e.updatedAt };
      if (edited()) return conflict(info);
      setNotice(info);
    } else {
      setNotice(null);
      take(e);
    }
    if (back) {
      // Out of the trash: the saves go on, with what was typed meanwhile.
      autosave.resume();
      void autosave.flush();
    }
  }

  useFollowEntry({
    entry,
    read,
    version,
    busy: () => work.current.running > 0,
    operations: () => work.current.started,
    fresh,
    gone: () => {
      goneRef.current = true;
      setGone(true);
      setNotice(null);
      autosave.stop();
    },
  });

  async function onReload() {
    setReloading(true);
    try {
      await reload?.();
    } finally {
      setReloading(false);
    }
  }

  return {
    gone,
    // The same, right now: a save that starts before the next render must not go by the last one.
    isGone: () => goneRef.current,
    conflict,
    fresh,
    // The draft on the server is not the one on screen: nothing may be sent.
    changed: notice !== null,
    // An edit under the notice: from here on it is a conflict. True when it was one.
    editedOver: (): boolean => {
      const info = noticeRef.current;
      if (info) conflict(info);
      return info !== null;
    },
    // Runs a call that changes the entry; what is read meanwhile is dropped.
    async during<T>(call: () => Promise<T>): Promise<T> {
      work.current.running++;
      work.current.started++;
      try {
        return await call();
      } finally {
        work.current.running--;
      }
    },
    banner: gone ? (
      <InlineAlert tone="warning">{t("editor.outside.trashed")}</InlineAlert>
    ) : (
      notice && <ConflictBanner name={notice.name} at={notice.at} busy={reloading} onReload={() => void onReload()} />
    ),
  };
}
