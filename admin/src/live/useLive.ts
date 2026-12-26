import { useQueryClient } from "@tanstack/react-query";
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import type { Signal } from "./connection";
import { connect, RESYNC } from "./connection";
import { refreshFor } from "./refresh";

// Signals this close together are handled once: a publish says several things.
const GROUP = 300;
// Without a stream everything on screen is read this often.
const EVERY = 60_000;

export interface FollowedEntry {
  id: string;
  docId: string;
}

export interface Live {
  // The stream is open: changes come by themselves.
  connected: boolean;
  // Tells `on` what may concern the entry (its document in any language, its schedule, a resync) and leaves the reading
  // of it to the caller. Returns the way to stop.
  follow: (entry: FollowedEntry, on: (s: Signal) => void) => () => void;
}

export const LiveContext = createContext<Live>({ connected: false, follow: () => () => undefined });

export const useLive = () => useContext(LiveContext);

// The live refresh of the admin on a site (the shell runs it once): signals of the stream, or a resync a minute while
// there is none, read again what is on screen.
export function useLiveRefresh(site: number | undefined): Live {
  const client = useQueryClient();
  const [connected, setConnected] = useState(false);
  const followers = useRef(new Set<{ entry: FollowedEntry; on: (s: Signal) => void }>());

  const live = useRef({ handle: (_: Signal[]) => {} });
  live.current.handle = (signals) => {
    if (site === undefined) return;
    refreshFor(client, site, signals, new Set([...followers.current].map((f) => f.entry.id)));
    for (const f of [...followers.current]) {
      for (const s of signals) if (concerns(s, f.entry)) f.on(s);
    }
  };

  useEffect(() => {
    if (site === undefined) return;
    let waiting: Signal[] = [];
    let timer: ReturnType<typeof setTimeout> | null = null;
    const stop = connect(site, {
      state: setConnected,
      signal: (s) => {
        waiting.push(s);
        timer ??= setTimeout(() => {
          timer = null;
          const signals = waiting;
          waiting = [];
          live.current.handle(signals);
        }, GROUP);
      },
    });
    return () => {
      stop();
      if (timer !== null) clearTimeout(timer);
    };
  }, [site]);

  useEffect(() => {
    if (site === undefined || connected) return;
    const timer = setInterval(() => {
      if (document.visibilityState !== "hidden") live.current.handle([{ name: RESYNC }]);
    }, EVERY);
    return () => clearInterval(timer);
  }, [site, connected]);

  // The same function for good: a break of the stream does not make the followers start over.
  const follow = useCallback<Live["follow"]>((entry, on) => {
    const follower = { entry, on };
    followers.current.add(follower);
    return () => void followers.current.delete(follower);
  }, []);
  return useMemo(() => ({ connected, follow }), [connected, follow]);
}

function concerns(s: Signal, entry: FollowedEntry): boolean {
  if (s.name === RESYNC) return true;
  if (!s.name.startsWith("content.") && s.name !== "schedules.changed") return false;
  return s.entry === entry.id || (s.doc !== undefined && s.doc === entry.docId);
}
