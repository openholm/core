import { useCallback, useMemo, useRef, useState } from "react";

export interface Selection {
  pids: string[];
  has: (pid: string) => boolean;
  toggle: (pid: string) => void;
  // ⇧-click: everything between the last toggled file and pid, in the order shown.
  range: (pid: string, order: string[]) => void;
  set: (pids: string[]) => void;
  clear: () => void;
}

// The library's selected files, in the order they were picked.
export function useSelection(): Selection {
  const [pids, setPids] = useState<string[]>([]);
  const anchor = useRef<string | null>(null);
  const picked = useMemo(() => new Set(pids), [pids]);

  const toggle = useCallback((pid: string) => {
    anchor.current = pid;
    setPids((cur) => (cur.includes(pid) ? cur.filter((p) => p !== pid) : [...cur, pid]));
  }, []);

  const range = useCallback((pid: string, order: string[]) => {
    const from = anchor.current === null ? -1 : order.indexOf(anchor.current);
    const to = order.indexOf(pid);
    if (to < 0) return;
    const span = from < 0 ? [pid] : order.slice(Math.min(from, to), Math.max(from, to) + 1);
    anchor.current = pid;
    setPids((cur) => [...cur, ...span.filter((p) => !cur.includes(p))]);
  }, []);

  const set = useCallback((next: string[]) => setPids(next), []);
  const clear = useCallback(() => {
    anchor.current = null;
    setPids([]);
  }, []);

  return { pids, has: (pid) => picked.has(pid), toggle, range, set, clear };
}
