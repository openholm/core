import { useEffect, useRef } from "react";
import { ApiError } from "../api/errors";
import type { Signal } from "../live/connection";
import { useLive } from "../live/useLive";
import type { Entry } from "./useEntry";

// How soon to look again whether a running save or publish has ended.
const BUSY = 200;
// A read that failed on the way (the network, a 5xx) is tried again after 1, 2 and 4 s.
const RETRY = 1000;
const RETRIES = 3;

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
// A refusal (403) is an answer: asking again changes nothing.
const isRefusal = (err: unknown) => err instanceof ApiError && err.status < 500;

// The changes that carry the version the entry has after them. A move to the trash leaves the version as it was.
const VERSIONED = new Set(["content.saved", "content.published", "content.unpublished"]);

interface Follow {
  // Undefined for a page not created yet: there is nothing to follow.
  entry: Entry | undefined;
  // A read past the cache, so nothing on screen moves by itself.
  read: (id: string) => Promise<Entry>;
  // The version the screen has.
  version: () => string;
  // A save, a publish or another operation is running.
  busy: () => boolean;
  // Grows with each one that starts.
  operations: () => number;
  // The entry as the server has it now; the screen decides what to do with it.
  fresh: (e: Entry) => void;
  // The entry is not there any more.
  gone: () => void;
}

// Reads the open entry again when something elsewhere may have changed it. An answer that one of the screen's own
// operations overtook is dropped and asked for again; the screen's own changes are not read back.
export function useFollowEntry(o: Follow) {
  const { follow } = useLive();
  const latest = useRef(o);
  latest.current = o;
  const id = o.entry?.id;
  const docId = o.entry?.docId ?? "";

  useEffect(() => {
    if (id === undefined) return;
    let alive = true;
    let running = false;
    let waiting: Signal[] = [];
    const own = (s: Signal) => VERSIONED.has(s.name) && s.entry === id && s.version !== undefined && s.version === latest.current.version();

    async function run() {
      if (running) return;
      running = true;
      let failed = 0;
      while (alive && waiting.length > 0) {
        if (latest.current.busy()) {
          await sleep(BUSY);
          continue;
        }
        // Looked at only now: a running save learns its version from its answer, which may come after the signal.
        const todo = waiting.filter((s) => !own(s));
        waiting = [];
        if (todo.length === 0) break;
        const started = latest.current.operations();
        const answer = await latest.current.read(id!).catch((err: unknown) => (!isRefusal(err) ? "failed" : (err as ApiError).status === 404 ? "gone" : null));
        if (!alive) return;
        if (answer === "failed") {
          if (failed === RETRIES) break;
          waiting.push(...todo);
          await sleep(RETRY * 2 ** failed++);
          continue;
        }
        failed = 0;
        if (latest.current.busy() || latest.current.operations() !== started) waiting.push(...todo);
        else if (answer === "gone") latest.current.gone();
        else if (answer) latest.current.fresh(answer);
      }
      running = false;
    }

    const stop = follow({ id, docId }, (s) => {
      waiting.push(s);
      void run();
    });
    return () => {
      alive = false;
      stop();
    };
  }, [follow, id, docId]);
}
